package power

import (
	"errors"
	"os/exec"
)

// Off flushes the disks and powers the machine off (needs root).
func Off() error {
	exec.Command("sync").Run()
	var err error
	for _, c := range [][]string{{"systemctl", "poweroff"}, {"poweroff"}, {"shutdown", "-h", "now"}} {
		if _, e := exec.LookPath(c[0]); e != nil {
			continue
		}
		if err = exec.Command(c[0], c[1:]...).Run(); err == nil {
			return nil
		}
	}
	if err == nil {
		err = errors.New("no systemctl, poweroff or shutdown command found")
	}
	return err
}
