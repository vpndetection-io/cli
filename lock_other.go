//go:build !windows

package main

import "os"

// moveLocked puts file at out while it is still locked: once unlocked, another
// run could write into it before the rename.
func moveLocked(file *os.File, out string) error {
	return os.Rename(file.Name(), out)
}

// removeLocked removes file while it is still locked, for the same reason.
func removeLocked(file *os.File) {
	_ = os.Remove(file.Name())
}
