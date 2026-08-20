package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	accent = lipgloss.AdaptiveColor{Light: "#7d56f4", Dark: "#b39ddb"}
	subtle = lipgloss.AdaptiveColor{Light: "#909090", Dark: "#6c6c6c"}
	danger = lipgloss.AdaptiveColor{Light: "#c62828", Dark: "#ef5350"}
	ok     = lipgloss.AdaptiveColor{Light: "#2e7d32", Dark: "#81c784"}

	logoStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#1a1a1a")).Background(accent).Padding(0, 1)
	dimStyle     = lipgloss.NewStyle().Foreground(subtle)
	errStyle     = lipgloss.NewStyle().Foreground(danger)
	okStyle      = lipgloss.NewStyle().Foreground(ok)
	titleStyle   = lipgloss.NewStyle().Bold(true).Foreground(accent)
	selectStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#1a1a1a")).Background(accent)
	attachedMark = lipgloss.NewStyle().Foreground(ok).Render("●")

	panelStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(subtle)
	focusStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accent)
)

// View implements tea.Model.
func (m Model) View() string {
	if m.width < 40 || m.height < 10 {
		return "lazymux: terminal too small (need at least 40x10)\n"
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, m.renderSidebar(), m.renderPreview())
	view := strings.Join([]string{
		m.renderHeader(),
		body,
		m.renderStatus(),
		m.renderKeys(),
	}, "\n")

	if box, ok := m.renderModal(); ok {
		x := (m.width - lipgloss.Width(box)) / 2
		y := (m.height - lipgloss.Height(box)) / 2
		view = overlay(view, box, x, y)
	}
	return view
}

func (m Model) renderHeader() string {
	left := logoStyle.Render("lazymux") + dimStyle.Render(fmt.Sprintf("  %s", plural(len(m.sessions), "session")))
	right := ""
	if m.current != "" {
		right = dimStyle.Render("attached: " + m.current)
	}
	gap := m.width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return truncPad(left, m.width)
	}
	return left + strings.Repeat(" ", gap) + right
}

func (m Model) renderSidebar() string {
	w := m.sidebarWidth() - 2
	h := m.listRows()
	items := m.itemRows()
	rows := make([]string, 0, h)

	if m.loadErr != nil {
		rows = append(rows, errStyle.Render(truncPad("tmux error", w)))
	} else if len(m.sessions) == 0 {
		rows = append(rows, dimStyle.Render(truncPad("no sessions", w)))
		rows = append(rows, dimStyle.Render(truncPad("press n to create", w)))
	}

	for i := m.offset; i < len(m.rows) && len(rows) < items; i++ {
		r := m.rows[i]
		left, right := m.rowText(r, i == m.cursor)
		line := fit(left, right, w)
		switch {
		case i == m.cursor:
			rows = append(rows, selectStyle.Render(line))
		case r.kind == rowWindow:
			rows = append(rows, dimStyle.Render(line))
		case r.session.Attached:
			rows = append(rows, okStyle.Render(line))
		default:
			rows = append(rows, line)
		}
	}

	if len(m.rows) > m.listRows() {
		above, below := m.offset, len(m.rows)-m.offset-items
		hint := []string{}
		if above > 0 {
			hint = append(hint, fmt.Sprintf("↑ %d", above))
		}
		if below > 0 {
			hint = append(hint, fmt.Sprintf("↓ %d", below))
		}
		for len(rows) < items {
			rows = append(rows, strings.Repeat(" ", w))
		}
		rows = append(rows, dimStyle.Render(truncPad("  "+strings.Join(hint, "   "), w)))
	}

	for len(rows) < h {
		rows = append(rows, strings.Repeat(" ", w))
	}
	return focusStyle.Width(w).Height(h).Render(strings.Join(rows, "\n"))
}

// rowText renders one tree row as an unstyled left and right half. The caller
// styles the line as a whole, so nothing here may carry escapes of its own.
func (m Model) rowText(r row, selected bool) (left, right string) {
	if r.kind == rowWindow {
		w := r.window
		left = fmt.Sprintf("%s  %s %d %s", cursorMark(selected), branchMark(r.last), w.Index, w.Name)
		right = fmt.Sprintf("%dp ", w.Panes)
		if w.Zoomed {
			right = "Z " + right
		}
		if w.Bell {
			right = "! " + right
		}
		if w.Active {
			right = "● " + right
		}
		return left, right
	}

	s := r.session
	fold := "▸"
	if m.expanded[s.Name] {
		fold = "▾"
	}
	self := ""
	if s.Name == m.current {
		self = "*"
	}
	left = fmt.Sprintf("%s%s %s%s", cursorMark(selected), fold, self, s.Name)
	right = fmt.Sprintf("%dw ", s.Windows)
	if s.Attached {
		right = "● " + right
	}
	return left, right
}

func (m Model) renderPreview() string {
	w := m.width - m.sidebarWidth() - 2
	h := m.bodyHeight() - 2
	if w < 1 {
		w = 1
	}

	r, ok := m.selectedRow()
	rows := make([]string, 0, h)

	if !ok {
		rows = append(rows, dimStyle.Render(truncPad("nothing to preview", w)))
	} else {
		title, meta := m.previewHeading(r)
		rows = append(rows, fit(title, dimStyle.Render(meta), w))
		rows = append(rows, dimStyle.Render(strings.Repeat("─", w)))

		switch {
		case m.previewErr != nil:
			rows = append(rows, errStyle.Render(truncPad(m.previewErr.Error(), w)))
		case m.previewOf != r.key():
			rows = append(rows, dimStyle.Render(truncPad("loading…", w)))
		case len(m.preview) == 0:
			rows = append(rows, dimStyle.Render(truncPad("(empty pane)", w)))
		default:
			lines := m.preview
			if room := h - len(rows); len(lines) > room {
				lines = lines[len(lines)-room:] // keep the most recent output
			}
			for _, l := range lines {
				rows = append(rows, truncPad(l, w))
			}
		}
	}

	for len(rows) < h {
		rows = append(rows, strings.Repeat(" ", w))
	}
	return panelStyle.Width(w).Height(h).Render(strings.Join(rows[:h], "\n"))
}

// previewHeading is the styled title and the dim right-hand detail above the
// captured pane.
func (m Model) previewHeading(r row) (title, meta string) {
	if r.kind == rowWindow {
		w := r.window
		title = titleStyle.Render(w.Name) + dimStyle.Render(fmt.Sprintf("  %s:%d", w.Session, w.Index))
		meta = plural(w.Panes, "pane")
		if w.Active {
			meta += " · current"
		}
		if w.Zoomed {
			meta += " · zoomed"
		}
		return title, meta
	}
	s := r.session
	return titleStyle.Render(s.Name), fmt.Sprintf("%s · up %s", plural(s.Windows, "window"), s.Age())
}

func (m Model) renderStatus() string {
	if m.loadErr != nil {
		return truncPad(errStyle.Render(" "+m.loadErr.Error()), m.width)
	}
	if m.status != "" {
		style := dimStyle
		if m.statusErr {
			style = errStyle
		}
		return truncPad(style.Render(" "+m.status), m.width)
	}
	return strings.Repeat(" ", m.width)
}

func (m Model) renderKeys() string {
	keys := []struct{ k, d string }{
		{"↑/↓", "move"},
		{"→/←", "open/close"},
		{"a", "attach"},
		{"n", "session"},
		{"w", "window"},
		{"d", "kill"},
		{"R", "rename"},
		{"q", "quit"},
	}
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, titleStyle.Render(k.k)+dimStyle.Render(" "+k.d))
	}
	return truncPad(" "+strings.Join(parts, dimStyle.Render("  ·  ")), m.width)
}

// --- modals -----------------------------------------------------------------

// renderModal returns the dialog to float over the middle of the screen, if the
// current mode has one.
func (m Model) renderModal() (string, bool) {
	w := 48
	if max := m.width - 8; w > max {
		w = max
	}
	if w < 20 {
		w = 20
	}

	switch m.mode {
	case modeCreate:
		return modalBox(accent, "new session", []string{
			"",
			inputField(m.input),
			"",
			dimStyle.Render("  leave blank and tmux picks the name"),
			"",
			keyHint("enter", "create") + "   " + keyHint("esc", "cancel"),
		}, w), true

	case modeCreateWindow:
		return modalBox(accent, "new window", []string{
			"",
			inputField(m.input),
			"",
			dimStyle.Render("  in  ") + titleStyle.Render(m.dialog.sessionName()),
			"",
			keyHint("enter", "create") + "   " + keyHint("esc", "cancel"),
		}, w), true

	case modeRename:
		title := "rename session"
		if m.dialog.kind == rowWindow {
			title = "rename window"
		}
		return modalBox(accent, title, []string{
			"",
			inputField(m.input),
			"",
			dimStyle.Render("  was  ") + m.renameFrom,
			"",
			keyHint("enter", "rename") + "   " + keyHint("esc", "cancel"),
		}, w), true

	case modeConfirmDelete:
		return modalBox(danger, "confirm", m.confirmLines(), w), true
	}
	return "", false
}

// confirmLines is the body of the kill dialog. A kill cannot be taken back, so
// it spells out what goes with it.
func (m Model) confirmLines() []string {
	bold := lipgloss.NewStyle().Bold(true)
	r := m.dialog
	var lines []string

	if r.kind == rowWindow {
		w := r.window
		lines = []string{
			"",
			"  " + bold.Render("kill window ") + titleStyle.Render(fmt.Sprintf("%s:%d", w.Session, w.Index)) + "?",
			dimStyle.Render(fmt.Sprintf("  %s in %s will be terminated", plural(w.Panes, "pane"), w.Name)),
		}
		if r.session.Windows <= 1 {
			lines = append(lines, errStyle.Render("  the last window takes the session with it"))
		}
	} else {
		s := r.session
		lines = []string{
			"",
			"  " + bold.Render("kill ") + titleStyle.Render(s.Name) + "?",
			dimStyle.Render(fmt.Sprintf("  %s will be terminated", plural(s.Windows, "window"))),
		}
		if s.Name == m.current {
			lines = append(lines, errStyle.Render("  this is the session you are in"))
		}
	}
	return append(lines, "", keyHint("y", "kill")+"   "+keyHint("n / esc", "cancel"))
}

// modalBox draws a bordered dialog with the title set into its top edge.
// Content lines are trimmed or padded to w cells.
func modalBox(border lipgloss.TerminalColor, title string, lines []string, w int) string {
	bs := lipgloss.NewStyle().Foreground(border)
	ts := lipgloss.NewStyle().Bold(true).Foreground(border)

	label := ansi.Truncate(" "+title+" ", w-2, "")
	fill := w - 1 - ansi.StringWidth(label)

	out := make([]string, 0, len(lines)+2)
	out = append(out, bs.Render("╭─")+ts.Render(label)+bs.Render(strings.Repeat("─", fill)+"╮"))
	for _, l := range lines {
		out = append(out, bs.Render("│")+truncPad(l, w)+bs.Render("│"))
	}
	out = append(out, bs.Render("╰"+strings.Repeat("─", w)+"╯"))
	return strings.Join(out, "\n")
}

// inputField draws the dialog text field with a block cursor at the end.
func inputField(value string) string {
	return "  name  " + value + selectStyle.Render(" ")
}

func keyHint(key, desc string) string {
	return "  " + selectStyle.Render(" "+key+" ") + dimStyle.Render(" "+desc)
}

// overlay composites box onto base at (x, y), leaving the rest of base intact.
// Both are treated as grids of terminal cells, so ANSI styling is skipped over
// rather than counted.
func overlay(base, box string, x, y int) string {
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	baseLines := strings.Split(base, "\n")
	for i, boxLine := range strings.Split(box, "\n") {
		row := y + i
		if row >= len(baseLines) {
			break
		}
		line := baseLines[row]
		left := ansi.Truncate(line, x, "")
		if pad := x - ansi.StringWidth(left); pad > 0 {
			left += strings.Repeat(" ", pad)
		}
		right := ansi.TruncateLeft(line, x+ansi.StringWidth(boxLine), "")
		baseLines[row] = left + "\x1b[0m" + boxLine + "\x1b[0m" + right
	}
	return strings.Join(baseLines, "\n")
}

// --- small helpers ----------------------------------------------------------

// cursorMark leaves the ▸ / ▾ pair free to mean "folded" and "unfolded".
func cursorMark(selected bool) string {
	if selected {
		return "❯"
	}
	return " "
}

func branchMark(last bool) string {
	if last {
		return "└"
	}
	return "├"
}

// fit places left and right on one line of exactly w cells, truncating left
// first if they do not both fit.
func fit(left, right string, w int) string {
	rw := ansi.StringWidth(right)
	if rw >= w {
		return truncPad(right, w)
	}
	left = ansi.Truncate(left, w-rw, "…")
	gap := w - rw - ansi.StringWidth(left)
	return left + strings.Repeat(" ", gap) + right
}

// truncPad makes an (possibly ANSI-styled) string exactly w cells wide.
func truncPad(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "")
	if d := w - ansi.StringWidth(s); d > 0 {
		s += strings.Repeat(" ", d)
	}
	return s + "\x1b[0m"
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
