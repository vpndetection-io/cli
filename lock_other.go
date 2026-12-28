//go:build !windows

package main

import (
	"os"
	"syscall"
)

// openShared opens path to read and write, creating it where there is none, and
// follows no link.
func openShared(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o666)
}

// rename is os.Rename.
func rename(from, to string) error {
	return os.Rename(from, to)
}

// whenFree is do, once: no other process keeps a file from being opened here.
func whenFree(do func() error) error {
	return do()
}
