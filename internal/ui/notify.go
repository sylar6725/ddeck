package ui

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"time"
)

// notifyEnd rings the terminal bell and shows a desktop notification.
// Everything is best effort: no desktop (SSH, console) just means no popup.
func notifyEnd(body string) {
	os.Stdout.WriteString("\a")
	go desktopNotify("ddeck", body)
}

func desktopNotify(title, body string) {
	if _, err := exec.LookPath("notify-send"); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// ddeck runs through sudo: show the popup in the session of the real user.
	if name := os.Getenv("SUDO_USER"); name != "" && os.Geteuid() == 0 {
		u, err := user.Lookup(name)
		if err != nil {
			return
		}
		bus := "unix:path=/run/user/" + u.Uid + "/bus"
		exec.CommandContext(ctx, "runuser", "-u", name, "--",
			"env", "DBUS_SESSION_BUS_ADDRESS="+bus, "notify-send", "-a", "ddeck", title, body).Run()
		return
	}
	exec.CommandContext(ctx, "notify-send", "-a", "ddeck", title, body).Run()
}
