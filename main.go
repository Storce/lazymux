// Command lazymux is a terminal UI for managing tmux sessions.
package main

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/storce/myterminal/lazymux/internal/tmux"
	"github.com/storce/myterminal/lazymux/internal/ui"
)

func main() {
	if !tmux.Available() {
		fmt.Fprintln(os.Stderr, "lazymux: tmux not found in PATH")
		os.Exit(1)
	}

	p := tea.NewProgram(ui.New(), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "lazymux:", err)
		os.Exit(1)
	}
}
