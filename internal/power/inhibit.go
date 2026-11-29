// Package power keeps the machine awake while copies run.
package power

import (
	"os/exec"
	"sync"
)

var (
	mu   sync.Mutex
	held *exec.Cmd
)

// Hold blocks sleep, idle suspend and lid-close suspend until Release.
// It does nothing if systemd-inhibit is missing; calling it twice is harmless.
func Hold() bool {
	mu.Lock()
	defer mu.Unlock()
	if held != nil {
		return true
	}
	if _, err := exec.LookPath("systemd-inhibit"); err != nil {
		return false
	}
	cmd := exec.Command("systemd-inhibit",
		"--what=sleep:idle:handle-lid-switch", "--who=ddeck",
		"--why=disk copy in progress", "--mode=block",
		"sleep", "infinity")
	if err := cmd.Start(); err != nil {
		return false
	}
	held = cmd
	go cmd.Wait() // reap it whenever it ends
	return true
}

// Release lets the machine sleep again.
func Release() {
	mu.Lock()
	defer mu.Unlock()
	if held != nil {
		held.Process.Kill()
		held = nil
	}
}

// Held tells whether sleep is currently blocked.
func Held() bool {
	mu.Lock()
	defer mu.Unlock()
	return held != nil
}
