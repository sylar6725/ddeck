package dd

import (
	"os/exec"
	"strings"
	"sync"
)

// ddeck needs GNU dd: it relies on conv=noerror,sync, on the format of
// status=progress and of read errors. Recent Ubuntu releases ship the Rust
// rewrite (uutils) as dd and keep GNU dd as gnudd; uutils dd 0.10 returned
// success on a direct-I/O copy that left the destination wrong.

var (
	binOnce sync.Once
	binName = "dd"
	binGNU  bool
)

// isGNU tells whether the command is GNU dd.
func isGNU(name string) bool {
	out, err := exec.Command(name, "--version").Output()
	return err == nil && isGNUVersion(string(out))
}

// isGNUVersion reads the output of dd --version. Ubuntu's gnudd prints
// "dd (coreutils) 9.7" without "GNU", but names the Free Software Foundation;
// uutils prints "dd (uutils coreutils) 0.10.0".
func isGNUVersion(out string) bool {
	if strings.Contains(out, "uutils") {
		return false
	}
	return strings.Contains(out, "GNU coreutils") || strings.Contains(out, "Free Software Foundation")
}

func resolveBinary() {
	for _, name := range []string{"dd", "gnudd"} {
		if _, err := exec.LookPath(name); err == nil && isGNU(name) {
			binName, binGNU = name, true
			return
		}
	}
}

// Binary returns the dd command ddeck runs ("dd" or "gnudd") and whether it is GNU dd.
func Binary() (string, bool) {
	binOnce.Do(resolveBinary)
	return binName, binGNU
}

func ddName() string {
	name, _ := Binary()
	return name
}
