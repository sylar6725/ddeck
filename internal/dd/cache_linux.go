//go:build linux

package dd

import (
	"os"
	"syscall"
)

// posixFadvDontneed is POSIX_FADV_DONTNEED on Linux.
const posixFadvDontneed = 4

// dropCache asks the kernel to forget cached pages of f, so that reads come
// from the disk itself.
func dropCache(f *os.File) {
	syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, posixFadvDontneed, 0, 0)
}
