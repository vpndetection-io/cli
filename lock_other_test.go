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

	if err := ownPartAs(file, path, os.Geteuid()); err != nil {
		t.Fatalf("ownPartAs(self) = %v, want nil", err)
	}
	err = ownPartAs(file, path, os.Geteuid()+1)
	if err == nil || !strings.Contains(err.Error(), "another account") {
		t.Errorf("ownPartAs(other) = %v, want another-account refusal", err)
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
