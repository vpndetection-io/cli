//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// openShared opens path to read and write, creating it where there is none, and
// follows no link. created is true when this call created the file exclusively,
// so mounts that map new files to another uid (such as NFS root_squash or vfat)
// do not reject a file this run just created.
func openShared(path string) (*os.File, bool, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0o666)
	if err == nil {
		return file, true, nil
	}
	if !os.IsExist(err) {
		return nil, false, err
	}
	file, err = os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW, 0o666)
	if os.IsNotExist(err) {
		return nil, false, errPartVanished
	}
	return file, false, err
}

// checkPartFile refuses a non-regular file before any lock is attempted.
func checkPartFile(file *os.File, path string) error {
	st, err := file.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file; remove it, or name another file", path)
	}
	return nil
}

// ownPart refuses an existing .part file owned by another account or with more
// than one link: in a shared folder, another account's file can be rewritten
// after verification, and a hard link would have Truncate empty what it names.
// Run after tryLock so an active download reports "still running" rather than
// telling the caller to remove it.
func ownPart(file *os.File, path string) error {
	return ownPartAs(file, path, os.Geteuid(), ownerOfNew)
}

func ownPartAs(file *os.File, path string, euid int, ownerOfNew func(dir string) (uint32, error)) error {
	st, err := file.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file; remove it, or name another file", path)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return nil
	}
	if euid >= 0 && uint64(sys.Uid) != uint64(euid) {
		// A mount that gives new files another owner gave it to a run of ours that was cut short, too.
		if owner, err := ownerOfNew(filepath.Dir(path)); err == nil && owner == sys.Uid {
			return linkedOnce(sys, path)
		}
		return fmt.Errorf("%s belongs to another account; remove it, or name another file", path)
	}
	return linkedOnce(sys, path)
}

func linkedOnce(sys *syscall.Stat_t, path string) error {
	if sys.Nlink > 1 {
		return fmt.Errorf("%s has more than one link; remove it, or name another file", path)
	}
	return nil
}

// ownerOfNew is who owns a file this process makes in dir.
func ownerOfNew(dir string) (uint32, error) {
	probe, err := os.CreateTemp(dir, ".vpndetection-*")
	if err != nil {
		return 0, err
	}
	defer func() {
		_ = probe.Close()
		_ = os.Remove(probe.Name())
	}()
	st, err := probe.Stat()
	if err != nil {
		return 0, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, errors.ErrUnsupported
	}
	return sys.Uid, nil
}

// createPrivate makes a new file that this account alone can open, and follows no link.
func createPrivate(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
}

// syncUnsupported reports whether err is a file system saying it cannot flush.
func syncUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL)
}

// rename is os.Rename.
func rename(from, to string) error {
	return os.Rename(from, to)
}

// whenFree is do, once: no other process keeps a file from being opened here.
func whenFree(do func() error) error {
	return do()
}
