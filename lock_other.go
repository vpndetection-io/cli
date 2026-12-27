//go:build !windows

package main

import "os"

// openShared opens path to read and write, creating it where there is none.
func openShared(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o666)
}

// rename is os.Rename.
func rename(from, to string) error {
	return os.Rename(from, to)
}

// whenFree is do, once: no other process keeps a file from being opened here.
func whenFree(do func() error) error {
	return do()
}
