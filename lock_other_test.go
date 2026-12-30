//go:build !windows

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestSyncUnsupported(t *testing.T) {
	for _, err := range []error{
		errors.ErrUnsupported,
		syscall.EINVAL,
		&os.PathError{Op: "sync", Path: "x", Err: syscall.EINVAL},
	} {
		if !syncUnsupported(err) {
			t.Errorf("syncUnsupported(%v) = false, want true", err)
		}
	}
	for _, err := range []error{nil, os.ErrPermission, io.ErrShortWrite, syscall.ENOSPC} {
		if syncUnsupported(err) {
			t.Errorf("syncUnsupported(%v) = true, want false", err)
		}
	}
}

// Even when tests run unprivileged and cannot chown a file, ownPartAs must
// refuse a file whose owner does not match the caller, and openShared must tell
// a freshly created file from one that was already there.
func TestOwnPartAsRefusesAnotherOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.part")
	file, created, err := openShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if !created {
		t.Error("openShared on a new path reported created=false, want true")
	}

	existing, created2, err := openShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer existing.Close()
	if created2 {
		t.Error("openShared on an existing path reported created=true, want false")
	}

	mine := func(string) (uint32, error) { return uint32(os.Geteuid()), nil }
	theirs := func(string) (uint32, error) { return uint32(os.Geteuid()) + 1, nil }
	if err := ownPartAs(file, path, os.Geteuid(), mine); err != nil {
		t.Fatalf("ownPartAs(self) = %v, want nil", err)
	}
	err = ownPartAs(file, path, os.Geteuid()+1, theirs)
	if err == nil || !strings.Contains(err.Error(), "another account") {
		t.Errorf("ownPartAs(other) = %v, want another-account refusal", err)
	}
	// A mount that gives every new file this owner gave it to a run of ours that was cut short.
	if err := ownPartAs(file, path, os.Geteuid()+1, mine); err != nil {
		t.Errorf("ownPartAs(an owner the mount gives) = %v, want nil", err)
	}
	if owner, err := ownerOfNew(filepath.Dir(path)); err != nil || owner != uint32(os.Geteuid()) {
		t.Errorf("ownerOfNew = %d, %v; want %d", owner, err, os.Geteuid())
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".vpndetection-*")); len(left) != 0 {
		t.Errorf("ownerOfNew left %v behind", left)
	}
}

func TestOwnPartRefusesNonRegular(t *testing.T) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if err := checkPartFile(file, os.DevNull); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("checkPartFile(%s) = %v, want non-regular refusal", os.DevNull, err)
	}
	if err := ownPart(file, os.DevNull); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("ownPart(%s) = %v, want non-regular refusal", os.DevNull, err)
	}
}
