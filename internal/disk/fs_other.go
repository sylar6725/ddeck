//go:build !linux

package disk

import "errors"

// FreeSpace is only available on Linux.
func FreeSpace(dir string) (int64, error) { return 0, errors.New("not supported") }
