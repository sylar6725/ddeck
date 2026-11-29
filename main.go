// ddeck — a TUI for dd: disk cloning with tracking of several copies at once.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"

	tea "github.com/charmbracelet/bubbletea"

	"ddeck/internal/ui"
)

func main() {
	if runtime.GOOS != "linux" {
		fmt.Fprintln(os.Stderr, "ddeck only runs on Linux.")
		os.Exit(1)
	}
	if _, err := exec.LookPath("lsblk"); err != nil {
		fmt.Fprintln(os.Stderr, "command not found: lsblk")
		os.Exit(1)
	}
	_, errDD := exec.LookPath("dd")
	_, errGNU := exec.LookPath("gnudd") // GNU dd on Ubuntu releases that ship uutils as dd
	if errDD != nil && errGNU != nil {
		fmt.Fprintln(os.Stderr, "command not found: dd")
		os.Exit(1)
	}

	m := ui.New(os.Geteuid() == 0)
	p := tea.NewProgram(m, tea.WithAltScreen())
	m.SetSender(p.Send)
	_, err := p.Run()
	m.Shutdown()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
