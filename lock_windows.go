package main

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLock takes an exclusive lock on file without waiting, and reports whether
// it did. The system drops it with the file, however the process ends.
func tryLock(file *os.File) (bool, error) {
	const flags = windows.LOCKFILE_EXCLUSIVE_LOCK | windows.LOCKFILE_FAIL_IMMEDIATELY
	const all = ^uint32(0)
	err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, all, all, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}

// moveLocked puts file at out, closing it first, since Windows renames no open
// file. A run that opens it in between makes the rename fail, never succeed on
// that run's bytes, since that run has it open.
func moveLocked(file *os.File, out string) error {
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), out)
}

// removeLocked removes file, closing it first, since Windows removes no open file.
func removeLocked(file *os.File) {
	_ = file.Close()
	_ = os.Remove(file.Name())
}
