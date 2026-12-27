package main

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// tryLock takes an exclusive lock on file without waiting, and reports whether
// it did. It is the process's, not the file's as flock's is, which one download
// a process makes no difference to.
func tryLock(file *os.File) (bool, error) {
	err := syscall.FcntlFlock(file.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK, Whence: io.SeekStart})
	if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EACCES) {
		return false, nil
	}
	return err == nil, err
}
