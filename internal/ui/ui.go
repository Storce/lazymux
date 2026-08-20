// Package ui implements the lazymux terminal interface.
package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/storce/myterminal/lazymux/internal/tmux"
)

const refreshInterval = 2 * time.Second

type mode int

const (
	modeNormal mode = iota
	modeCreate
	modeCreateWindow
	modeRename
	modeConfirmDelete
)

// rowKind distinguishes the two levels of the tree.
type rowKind int

const (
	rowSession rowKind = iota
	rowWindow
)

// row is one visible line of the tree: a session, or a window belonging to an
// expanded session. The tree is flattened into rows so the cursor, scrolling
// and preview can all work off a single list.
type row struct {
	kind    rowKind
	session tmux.Session
	window  tmux.Window
	last    bool // last window of its session, for the tree glyph
}

// key identifies a row across refreshes, so the selection survives the list
// being rebuilt underneath it.
func (r row) key() string {
	if r.kind == rowWindow {
		return "w:" + r.window.Session + ":" + strconv.Itoa(r.window.Index)
	}
	return "s:" + r.session.Name
}

// label is how the row is named in status messages and dialogs.
func (r row) label() string {
	if r.kind == rowWindow {
		return fmt.Sprintf("%s:%d %s", r.window.Session, r.window.Index, r.window.Name)
	}
	return r.session.Name
}

// Model is the bubbletea model for the whole app.
type Model struct {
	sessions []tmux.Session
	windows  map[string][]tmux.Window // by session name, for expanded sessions
	expanded map[string]bool
	rows     []row // sessions, with the windows of expanded ones spliced in

	cursor  int
	offset  int
	current string // session this client is attached to, if any
	opened  bool   // whether the initial auto-expand has happened

	preview    []string
	previewOf  string // row key the preview belongs to
	previewErr error

	width, height int

	mode  mode
	input string
	// dialog is the row a rename or delete dialog acts on, captured when the
	// dialog opens so a refresh cannot move the target out from under it.
	dialog     row
	renameFrom string

	status    string
	statusErr bool

	loadErr error
}

// New returns the initial model.
func New() Model {
	return Model{
		current:  tmux.Current(),
		windows:  map[string][]tmux.Window{},
		expanded: map[string]bool{},
	}
}

// --- messages ---------------------------------------------------------------

type sessionsMsg struct {
	sessions []tmux.Session
	err      error
}

// selectAfterMsg is a session reload that also carries a row to select.
type selectAfterMsg struct {
	sessionsMsg
	key string
}

type windowsMsg struct {
	session string
	windows []tmux.Window
	err     error
}

type previewMsg struct {
	key   string
	lines []string
	err   error
}

type actionMsg struct {
	status string
	err    error
	sel    string // row key to select once the tree reloads
	expand string // session to expand and reload before selecting
}

type attachDoneMsg struct {
	name string
	err  error
}

type tickMsg time.Time

// --- commands ---------------------------------------------------------------

func loadSessions() tea.Msg {
	s, err := tmux.List()
	return sessionsMsg{sessions: s, err: err}
}

func loadWindows(session string) tea.Cmd {
	return func() tea.Msg {
		w, err := tmux.ListWindows(session)
		return windowsMsg{session: session, windows: w, err: err}
	}
}

// loadWindowsAll refreshes every expanded session's windows.
func (m Model) loadWindowsAll() tea.Cmd {
	var cmds []tea.Cmd
	for _, s := range m.sessions {
		if m.expanded[s.Name] {
			cmds = append(cmds, loadWindows(s.Name))
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

// loadPreview captures the pane behind the selected row: the session's active
// pane for a session row, that window's active pane for a window row.
func (m Model) loadPreview() tea.Cmd {
	r, ok := m.selectedRow()
	if !ok {
		return nil
	}
	key := r.key()
	if r.kind == rowWindow {
		session, index := r.window.Session, r.window.Index
		return func() tea.Msg {
			lines, err := tmux.CaptureWindow(session, index)
			return previewMsg{key: key, lines: lines, err: err}
		}
	}
	name := r.session.Name
	return func() tea.Msg {
		lines, err := tmux.Capture(name)
		return previewMsg{key: key, lines: lines, err: err}
	}
}

func tick() tea.Cmd {
	return tea.Tick(refreshInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	return tea.Batch(loadSessions, tick())
}

// --- update -----------------------------------------------------------------

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.clampScroll()
		return m, nil

	case tickMsg:
		return m, tea.Batch(loadSessions, m.loadWindowsAll(), m.loadPreview(), tick())

	case sessionsMsg:
		prev := m.selectedKey()
		m.loadErr = msg.err
		if msg.err == nil {
			m.applySessions(msg.sessions)
			m.selectByKey(prev)
		}
		return m, m.previewIfStale()

	case selectAfterMsg:
		m.loadErr = msg.err
		if msg.err == nil {
			m.applySessions(msg.sessions)
			m.selectByKey(msg.key)
		}
		return m, m.loadPreview()

	case windowsMsg:
		if !m.expanded[msg.session] {
			return m, nil // collapsed while the listing was in flight
		}
		if msg.err != nil {
			m.setStatus(msg.err.Error(), true)
			return m, nil
		}
		prev := m.selectedKey()
		m.windows[msg.session] = msg.windows
		m.rebuild()
		m.selectByKey(prev)
		return m, m.previewIfStale()

	case previewMsg:
		if msg.key == m.selectedKey() {
			m.preview, m.previewErr, m.previewOf = msg.lines, msg.err, msg.key
		}
		return m, nil

	case actionMsg:
		if msg.err != nil {
			m.setStatus(msg.err.Error(), true)
		} else {
			m.setStatus(msg.status, false)
		}
		if msg.expand != "" {
			m.expanded[msg.expand] = true
			m.fetchWindows(msg.expand)
		}
		if msg.sel == "" {
			return m, loadSessions
		}
		want := msg.sel
		return m, func() tea.Msg {
			out := loadSessions().(sessionsMsg)
			return selectAfterMsg{sessionsMsg: out, key: want}
		}

	case attachDoneMsg:
		if msg.err != nil {
			m.setStatus(fmt.Sprintf("attach %s: %v", msg.name, msg.err), true)
		} else {
			m.setStatus("detached from "+msg.name, false)
		}
		return m, loadSessions

	case tea.KeyMsg:
		switch m.mode {
		case modeCreate, modeCreateWindow, modeRename:
			return m.updateInput(msg)
		case modeConfirmDelete:
			return m.updateConfirm(msg)
		default:
			return m.updateNormal(msg)
		}
	}
	return m, nil
}

func (m Model) updateNormal(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "q":
		return m, tea.Quit

	case "up", "k", "ctrl+p":
		m.move(-1)
		return m, m.loadPreview()

	case "down", "j", "ctrl+n":
		m.move(1)
		return m, m.loadPreview()

	case "home", "g":
		m.cursor = 0
		m.clampScroll()
		return m, m.loadPreview()

	case "end", "G":
		m.cursor = len(m.rows) - 1
		m.clampScroll()
		return m, m.loadPreview()

	case "right", "l", "tab":
		return m.expand()

	case "left", "h", "shift+tab":
		return m.collapse()

	case " ":
		r, ok := m.selectedRow()
		if ok && r.kind == rowSession && m.expanded[r.session.Name] {
			return m.collapse()
		}
		return m.expand()

	case "r":
		m.setStatus("refreshed", false)
		return m, tea.Batch(loadSessions, m.loadWindowsAll(), m.loadPreview())

	case "n":
		m.mode = modeCreate
		m.input = ""
		m.status = ""
		return m, nil

	case "w":
		r, ok := m.selectedRow()
		if !ok {
			m.setStatus("no session to add a window to", true)
			return m, nil
		}
		m.mode = modeCreateWindow
		m.dialog = r
		m.input = ""
		m.status = ""
		return m, nil

	case "R":
		r, ok := m.selectedRow()
		if !ok {
			m.setStatus("nothing to rename", true)
			return m, nil
		}
		m.mode = modeRename
		m.dialog = r
		if r.kind == rowWindow {
			m.renameFrom = r.window.Name
		} else {
			m.renameFrom = r.session.Name
		}
		m.input = m.renameFrom
		m.status = ""
		return m, nil

	case "d", "x", "delete":
		r, ok := m.selectedRow()
		if !ok {
			m.setStatus("nothing to delete", true)
			return m, nil
		}
		m.mode = modeConfirmDelete
		m.dialog = r
		m.status = ""
		return m, nil

	case "a", "enter":
		return m.attach()
	}
	return m, nil
}

// updateInput drives the text field shared by the new-session, new-window and
// rename dialogs.
func (m Model) updateInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.mode = modeNormal
		m.input = ""
		return m, nil

	case tea.KeyEnter:
		name := strings.TrimSpace(m.input)
		dialog, from, mode := m.dialog, m.renameFrom, m.mode
		m.mode = modeNormal
		m.input = ""
		m.renameFrom = ""

		switch mode {
		case modeCreate:
			return m, func() tea.Msg {
				created, err := tmux.New(name)
				if err != nil {
					return actionMsg{err: err}
				}
				return actionMsg{status: "created " + created, sel: "s:" + created}
			}

		case modeCreateWindow:
			session := dialog.sessionName()
			return m, func() tea.Msg {
				index, err := tmux.NewWindow(session, name)
				if err != nil {
					return actionMsg{err: err, expand: session}
				}
				return actionMsg{
					status: fmt.Sprintf("created window %s:%d", session, index),
					sel:    fmt.Sprintf("w:%s:%d", session, index),
					expand: session,
				}
			}

		default: // modeRename
			if name == from {
				m.setStatus("name unchanged", false)
				return m, nil
			}
			return m, renameCmd(dialog, from, name)
		}

	case tea.KeyBackspace:
		if r := []rune(m.input); len(r) > 0 {
			m.input = string(r[:len(r)-1])
		}
		return m, nil

	case tea.KeyCtrlU:
		m.input = ""
		return m, nil

	case tea.KeySpace:
		m.input += " "
		return m, nil

	case tea.KeyRunes:
		m.input += string(msg.Runes)
		return m, nil
	}
	return m, nil
}

func renameCmd(r row, from, to string) tea.Cmd {
	if r.kind == rowWindow {
		session, index := r.window.Session, r.window.Index
		sel := fmt.Sprintf("w:%s:%d", session, index)
		return func() tea.Msg {
			if err := tmux.RenameWindow(session, index, to); err != nil {
				return actionMsg{err: err, sel: sel, expand: session}
			}
			return actionMsg{
				status: fmt.Sprintf("renamed %s:%d → %s", session, index, to),
				sel:    sel,
				expand: session,
			}
		}
	}
	return func() tea.Msg {
		if err := tmux.Rename(from, to); err != nil {
			return actionMsg{err: err, sel: "s:" + from}
		}
		return actionMsg{status: "renamed " + from + " → " + to, sel: "s:" + to}
	}
}

func (m Model) updateConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	r := m.dialog
	switch msg.String() {
	case "y", "Y", "enter":
		m.mode = modeNormal
		if r.kind == rowWindow {
			session, index := r.window.Session, r.window.Index
			return m, func() tea.Msg {
				if err := tmux.KillWindow(session, index); err != nil {
					return actionMsg{err: err}
				}
				return actionMsg{
					status: fmt.Sprintf("killed window %s:%d", session, index),
					sel:    "s:" + session,
					expand: session,
				}
			}
		}
		name := r.session.Name
		return m, func() tea.Msg {
			if err := tmux.Kill(name); err != nil {
				return actionMsg{err: err}
			}
			return actionMsg{status: "killed " + name}
		}
	default:
		m.mode = modeNormal
		m.setStatus("cancelled", false)
		return m, nil
	}
}

// expand opens the selected session. On a window row there is nothing below to
// open, so it moves down instead, which keeps right-arrow harmless.
func (m Model) expand() (tea.Model, tea.Cmd) {
	r, ok := m.selectedRow()
	if !ok {
		return m, nil
	}
	if r.kind == rowWindow {
		m.move(1)
		return m, m.loadPreview()
	}
	name := r.session.Name
	if m.expanded[name] {
		m.move(1) // already open: step into it
		return m, m.loadPreview()
	}
	m.expanded[name] = true
	// Fetched synchronously so the children are on screen in the same frame as
	// the glyph that says they are there. It is one local tmux call.
	m.fetchWindows(name)
	m.rebuild()
	m.selectByKey(r.key())
	// The cursor stays on the session row, so the preview still stands.
	return m, nil
}

// collapse closes the selected session, or jumps from a window up to its
// session and closes that.
func (m Model) collapse() (tea.Model, tea.Cmd) {
	r, ok := m.selectedRow()
	if !ok {
		return m, nil
	}
	name := r.sessionName()
	if r.kind == rowSession && !m.expanded[name] {
		return m, nil
	}
	delete(m.expanded, name)
	m.rebuild()
	m.selectByKey("s:" + name)
	return m, m.loadPreview()
}

func (m Model) attach() (tea.Model, tea.Cmd) {
	r, ok := m.selectedRow()
	if !ok {
		m.setStatus("no session to attach to", true)
		return m, nil
	}
	name := r.sessionName()
	// Attaching to a window means making it current first, then attaching to
	// its session the usual way.
	if r.kind == rowWindow {
		if err := tmux.SelectWindow(name, r.window.Index); err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
	}
	if tmux.InsideTmux() {
		// Already inside tmux: move this client instead of nesting, then get
		// out of the way so the pane returns to a shell.
		if err := tmux.Switch(name); err != nil {
			m.setStatus(err.Error(), true)
			return m, nil
		}
		return m, tea.Quit
	}
	return m, tea.ExecProcess(tmux.AttachCommand(name), func(err error) tea.Msg {
		return attachDoneMsg{name: name, err: err}
	})
}

// --- tree -------------------------------------------------------------------

// applySessions installs a fresh session list and rebuilds the tree around it.
func (m *Model) applySessions(sessions []tmux.Session) {
	m.sessions = sessions
	m.current = tmux.Current()

	live := make(map[string]bool, len(sessions))
	for _, s := range sessions {
		live[s.Name] = true
	}
	for name := range m.expanded {
		if !live[name] {
			delete(m.expanded, name)
		}
	}
	for name := range m.windows {
		if !live[name] {
			delete(m.windows, name)
		}
	}

	// Open the session we are sitting in on the first load, so the tree starts
	// out showing something rather than a list of closed folders.
	if !m.opened {
		m.opened = true
		if m.current != "" && live[m.current] {
			m.expanded[m.current] = true
			m.fetchWindows(m.current)
		}
	}
	m.rebuild()
}

// rebuild flattens sessions plus the windows of expanded ones into rows.
func (m *Model) rebuild() {
	rows := make([]row, 0, len(m.sessions))
	for _, s := range m.sessions {
		rows = append(rows, row{kind: rowSession, session: s})
		if !m.expanded[s.Name] {
			continue
		}
		windows := m.windows[s.Name]
		for i, w := range windows {
			rows = append(rows, row{
				kind:    rowWindow,
				session: s,
				window:  w,
				last:    i == len(windows)-1,
			})
		}
	}
	m.rows = rows
	m.clampScroll()
}

// fetchWindows lists a session's windows now rather than through a command, for
// the cases where the tree has to be correct before the next frame is drawn.
func (m *Model) fetchWindows(session string) {
	windows, err := tmux.ListWindows(session)
	if err != nil {
		m.setStatus(err.Error(), true)
		return
	}
	m.windows[session] = windows
}

func (r row) sessionName() string {
	if r.kind == rowWindow {
		return r.window.Session
	}
	return r.session.Name
}

// --- model helpers ----------------------------------------------------------

func (m *Model) setStatus(s string, isErr bool) {
	m.status, m.statusErr = s, isErr
}

func (m Model) selectedRow() (row, bool) {
	if m.cursor < 0 || m.cursor >= len(m.rows) {
		return row{}, false
	}
	return m.rows[m.cursor], true
}

func (m Model) selectedKey() string {
	r, ok := m.selectedRow()
	if !ok {
		return ""
	}
	return r.key()
}

// previewIfStale reloads the preview only when the selected row has moved out
// from under it, so a refresh does not queue a redundant capture.
func (m Model) previewIfStale() tea.Cmd {
	if key := m.selectedKey(); key != "" && key != m.previewOf {
		return m.loadPreview()
	}
	return nil
}

// selectByKey restores a selection after a rebuild. A row that has gone away
// falls back to its session, and then to wherever the cursor already was.
func (m *Model) selectByKey(key string) {
	if key == "" {
		m.clampScroll()
		return
	}
	for i, r := range m.rows {
		if r.key() == key {
			m.cursor = i
			m.clampScroll()
			return
		}
	}
	// A window that is gone (killed, or its session collapsed) hands the
	// cursor back to its session. Session names cannot contain ':', so the
	// first one separates the name from the window index.
	if rest, ok := strings.CutPrefix(key, "w:"); ok {
		session, _, _ := strings.Cut(rest, ":")
		for i, r := range m.rows {
			if r.kind == rowSession && r.session.Name == session {
				m.cursor = i
				m.clampScroll()
				return
			}
		}
	}
	m.clampScroll()
}

func (m *Model) move(delta int) {
	if len(m.rows) == 0 {
		return
	}
	m.cursor = (m.cursor + delta + len(m.rows)) % len(m.rows)
	m.clampScroll()
}

func (m *Model) clampScroll() {
	if m.cursor >= len(m.rows) {
		m.cursor = len(m.rows) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
	rows := m.itemRows()
	if rows <= 0 {
		m.offset = 0
		return
	}
	if m.cursor < m.offset {
		m.offset = m.cursor
	}
	if m.cursor >= m.offset+rows {
		m.offset = m.cursor - rows + 1
	}
	if max := len(m.rows) - rows; m.offset > max {
		m.offset = max
	}
	if m.offset < 0 {
		m.offset = 0
	}
}

func (m Model) bodyHeight() int {
	h := m.height - 3 // header + status + keybar
	if h < 3 {
		h = 3
	}
	return h
}

// listRows is the number of text rows inside the sidebar's border.
func (m Model) listRows() int { return m.bodyHeight() - 2 }

// itemRows is how many tree rows fit in the sidebar. When the tree is longer
// than the panel, the bottom row is reserved for the scroll indicator so it
// never covers up the selected row.
func (m Model) itemRows() int {
	rows := m.listRows()
	if len(m.rows) > rows {
		rows--
	}
	if rows < 1 {
		rows = 1
	}
	return rows
}

func (m Model) sidebarWidth() int {
	w := m.width / 4
	switch {
	case w < 26:
		w = 26
	case w > 36:
		w = 36
	}
	if m.width-w < 24 {
		w = m.width / 2
	}
	return w
}
