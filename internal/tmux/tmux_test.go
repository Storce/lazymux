package tmux

import "testing"

// TestListAgainstServer is a smoke test against whatever tmux server the
// environment points at. It is skipped when tmux is unavailable.
func TestListAgainstServer(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	sessions, err := List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	t.Logf("%d sessions", len(sessions))
	for _, s := range sessions {
		t.Logf("%+v age=%s", s, s.Age())
		if s.Name == "" {
			t.Errorf("session with empty name: %+v", s)
		}
		if s.Windows < 1 {
			t.Errorf("session %q has %d windows", s.Name, s.Windows)
		}
	}
}

// TestListWindowsAgainstServer checks that every listed session's windows come
// back, and that they agree with the window count the session reported.
func TestListWindowsAgainstServer(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	sessions, err := List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) == 0 {
		t.Skip("no sessions to inspect")
	}

	for _, s := range sessions {
		windows, err := ListWindows(s.Name)
		if err != nil {
			t.Fatalf("ListWindows(%q): %v", s.Name, err)
		}
		if len(windows) != s.Windows {
			t.Errorf("session %q reports %d windows, listed %d", s.Name, s.Windows, len(windows))
		}
		active := 0
		for _, w := range windows {
			t.Logf("%+v", w)
			if w.Session != s.Name {
				t.Errorf("window %d carries session %q, want %q", w.Index, w.Session, s.Name)
			}
			if w.Panes < 1 {
				t.Errorf("window %s:%d has %d panes", s.Name, w.Index, w.Panes)
			}
			if w.Active {
				active++
			}
		}
		if active != 1 {
			t.Errorf("session %q has %d active windows, want 1", s.Name, active)
		}
	}
}

// TestListWindowsMissingSession checks the case a refresh races into: the
// session is gone by the time its windows are asked for.
func TestListWindowsMissingSession(t *testing.T) {
	if !Available() {
		t.Skip("tmux not installed")
	}
	windows, err := ListWindows("lazymux-no-such-session")
	if err != nil {
		t.Fatalf("ListWindows: %v", err)
	}
	if len(windows) != 0 {
		t.Errorf("got %d windows for a session that does not exist", len(windows))
	}
}
