// Package tmux is a thin wrapper around the tmux CLI.
package tmux

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// ErrNoServer is returned when tmux is installed but no server is running,
// which is the normal state when there are simply no sessions.
var ErrNoServer = errors.New("no tmux server running")

// Session is one entry of `tmux list-sessions`.
type Session struct {
	Name     string
	Windows  int
	Attached bool
	Created  time.Time
}

// Window is one entry of `tmux list-windows` for a single session.
type Window struct {
	Session string
	Index   int
	Name    string
	Panes   int
	Active  bool // the session's current window
	Zoomed  bool
	Bell    bool
}

// tmux escapes control characters in -F output (a literal 0x1f comes back as
// the four characters `\037`), so the separator has to be printable. The name
// goes last and is taken as the rest of the line, so it may contain the
// separator itself.
const sep = "|"

const listFormat = "#{session_windows}" + sep +
	"#{session_attached}" + sep +
	"#{session_created}" + sep +
	"#{session_name}"

// Windows are listed one session at a time rather than with `list-windows -a`,
// so that the window name is the only free-form field on the line and can be
// taken as the rest of it. With -a the session name would be free-form too and
// neither could be parsed reliably.
const windowFormat = "#{window_index}" + sep +
	"#{window_active}" + sep +
	"#{window_panes}" + sep +
	"#{window_flags}" + sep +
	"#{window_name}"

// Available reports whether the tmux binary is on PATH.
func Available() bool {
	_, err := exec.LookPath("tmux")
	return err == nil
}

// InsideTmux reports whether we are running inside a tmux client.
func InsideTmux() bool {
	return os.Getenv("TMUX") != ""
}

// target builds an exact-match session target so a session named "foo" is never
// resolved to "foobar" by tmux's prefix matching.
func target(name string) string { return "=" + name }

// paneTarget is the exact-match form for pane targets, which need the trailing
// colon to be parsed as "the active pane of this session's current window".
func paneTarget(name string) string { return "=" + name + ":" }

// windowTarget addresses a window by index. Windows are always addressed by
// index rather than by name, so window names are free to contain anything.
func windowTarget(session string, index int) string {
	return "=" + session + ":" + strconv.Itoa(index)
}

func run(args ...string) (string, error) {
	cmd := exec.Command("tmux", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "no server running") || strings.Contains(msg, "error connecting to") {
			return "", ErrNoServer
		}
		if msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return stdout.String(), nil
}

// List returns the current sessions, oldest first. No server means no sessions.
func List() ([]Session, error) {
	out, err := run("list-sessions", "-F", listFormat)
	if err != nil {
		if errors.Is(err, ErrNoServer) {
			return nil, nil
		}
		return nil, err
	}

	var sessions []Session
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, sep, 4)
		if len(fields) != 4 {
			continue
		}
		s := Session{Name: fields[3], Attached: fields[1] != "0"}
		s.Windows, _ = strconv.Atoi(fields[0])
		if unix, err := strconv.ParseInt(fields[2], 10, 64); err == nil {
			s.Created = time.Unix(unix, 0)
		}
		sessions = append(sessions, s)
	}
	return sessions, nil
}

// ListWindows returns one session's windows in index order. A session that
// disappeared between listing and this call reports no windows rather than an
// error, since the refresh that follows will drop it anyway.
func ListWindows(session string) ([]Window, error) {
	out, err := run("list-windows", "-t", target(session), "-F", windowFormat)
	if err != nil {
		if errors.Is(err, ErrNoServer) || strings.Contains(err.Error(), "can't find session") {
			return nil, nil
		}
		return nil, err
	}

	var windows []Window
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if line == "" {
			continue
		}
		fields := strings.SplitN(line, sep, 5)
		if len(fields) != 5 {
			continue
		}
		w := Window{
			Session: session,
			Name:    fields[4],
			Active:  fields[1] != "0",
			Zoomed:  strings.Contains(fields[3], "Z"),
			Bell:    strings.Contains(fields[3], "!"),
		}
		if idx, err := strconv.Atoi(fields[0]); err == nil {
			w.Index = idx
		} else {
			continue // a window we cannot address is not worth showing
		}
		w.Panes, _ = strconv.Atoi(fields[2])
		windows = append(windows, w)
	}
	return windows, nil
}

// Current returns the name of the session we are attached to, or "".
func Current() string {
	if !InsideTmux() {
		return ""
	}
	out, err := run("display-message", "-p", "#{session_name}")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Capture returns the visible contents of a session's active pane, with SGR
// escapes preserved. Trailing blank lines are dropped.
func Capture(name string) ([]string, error) { return capture(paneTarget(name)) }

// CaptureWindow is Capture for the active pane of one specific window.
func CaptureWindow(session string, index int) ([]string, error) {
	return capture(windowTarget(session, index))
}

func capture(t string) ([]string, error) {
	out, err := run("capture-pane", "-p", "-e", "-t", t)
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

// CheckName rejects names tmux cannot use for a session.
func CheckName(name string) error {
	if strings.ContainsAny(name, ".:") {
		return fmt.Errorf("session name may not contain '.' or ':'")
	}
	return nil
}

// New creates a detached session and returns its name. An empty name lets tmux
// pick the next number.
func New(name string) (string, error) {
	args := []string{"new-session", "-d", "-P", "-F", "#{session_name}"}
	if name != "" {
		if err := CheckName(name); err != nil {
			return "", err
		}
		args = append(args, "-s", name)
	}
	out, err := run(args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// Rename changes a session's name.
func Rename(from, to string) error {
	if to == "" {
		return fmt.Errorf("session name may not be empty")
	}
	if err := CheckName(to); err != nil {
		return err
	}
	_, err := run("rename-session", "-t", target(from), to)
	return err
}

// Kill destroys a session.
func Kill(name string) error {
	_, err := run("kill-session", "-t", target(name))
	return err
}

// NewWindow creates a window in a session and returns its index. An empty name
// lets tmux apply its default. The new window is not selected.
func NewWindow(session, name string) (int, error) {
	args := []string{"new-window", "-d", "-t", paneTarget(session), "-P", "-F", "#{window_index}"}
	if name != "" {
		args = append(args, "-n", name)
	}
	out, err := run(args...)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(out))
}

// RenameWindow changes a window's name. Window names are unconstrained because
// windows are addressed by index, never by name.
func RenameWindow(session string, index int, to string) error {
	if to == "" {
		return fmt.Errorf("window name may not be empty")
	}
	_, err := run("rename-window", "-t", windowTarget(session, index), to)
	return err
}

// KillWindow destroys a window. Killing a session's last window destroys the
// session too, which is tmux's own behaviour and not worked around here.
func KillWindow(session string, index int) error {
	_, err := run("kill-window", "-t", windowTarget(session, index))
	return err
}

// SelectWindow makes a window its session's current one, so that attaching to
// the session lands on it.
func SelectWindow(session string, index int) error {
	_, err := run("select-window", "-t", windowTarget(session, index))
	return err
}

// AttachCommand is the command that takes over the terminal from outside tmux.
func AttachCommand(name string) *exec.Cmd {
	return exec.Command("tmux", "attach-session", "-t", target(name))
}

// Switch moves the current tmux client to another session. Only valid when
// already inside tmux.
func Switch(name string) error {
	_, err := run("switch-client", "-t", target(name))
	return err
}

// Age renders a session's lifetime as a compact string like "3h12m".
func (s Session) Age() string {
	if s.Created.IsZero() {
		return ""
	}
	d := time.Since(s.Created).Truncate(time.Minute)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
