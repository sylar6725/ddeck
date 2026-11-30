// ddeck — a TUI for dd: disk cloning with tracking of several copies at once.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"

	tea "github.com/charmbracelet/bubbletea"

	"ddeck/internal/power"
	"ddeck/internal/ui"
	"ddeck/internal/version"
)

const usage = `Usage: ddeck [--screen]

  --screen    run ddeck inside a GNU screen session named "ddeck", so copies go on
              when the terminal or the SSH connection closes. Detach with Ctrl+A then D,
              come back with "sudo ddeck --screen" (or "sudo screen -r ddeck").
  --version   print the version
  --help      print this help
`

func main() {
	inScreen := false
	for _, a := range os.Args[1:] {
		switch a {
		case "--screen", "-screen":
			inScreen = true
		case "--version", "-version", "-v":
			fmt.Println("ddeck", version.Version)
			return
		case "--help", "-help", "-h":
			fmt.Print(usage)
			return
		default:
			fmt.Fprintf(os.Stderr, "unknown option: %s\n\n%s", a, usage)
			os.Exit(2)
		}
	}

	if runtime.GOOS != "linux" {
		fmt.Fprintln(os.Stderr, "ddeck only runs on Linux.")
		os.Exit(1)
	}
	if inScreen && os.Getenv("STY") == "" {
		runInScreen() // does not return unless it fails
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
	if m.PowerOffRequested() {
		fmt.Println("ddeck: every copy is done, powering off.")
		if err := power.Off(); err != nil {
			fmt.Fprintln(os.Stderr, "ddeck: could not power off:", err)
			os.Exit(1)
		}
	}
}

// runInScreen replaces ddeck with "screen -D -R -S ddeck ddeck": it reattaches
// the ddeck session if one exists, otherwise starts ddeck in a new one.
func runInScreen() {
	bin, err := exec.LookPath("screen")
	if err != nil {
		fmt.Fprintln(os.Stderr, "--screen needs GNU screen: sudo apt install screen")
		os.Exit(1)
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	err = syscall.Exec(bin, []string{"screen", "-D", "-R", "-S", "ddeck", self}, os.Environ())
	fmt.Fprintln(os.Stderr, "could not start screen:", err)
	os.Exit(1)
}
