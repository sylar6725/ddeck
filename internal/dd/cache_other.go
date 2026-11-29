//go:build !linux

package dd

import "os"

func dropCache(*os.File) {}
