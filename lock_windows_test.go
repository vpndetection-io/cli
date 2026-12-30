package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestSyncUnsupported(t *testing.T) {
	for _, err := range []error{
		errors.ErrUnsupported,
		windows.ERROR_INVALID_FUNCTION,
		windows.ERROR_INVALID_PARAMETER,
		windows.ERROR_NOT_SUPPORTED,
		&os.PathError{Op: "sync", Path: "x", Err: windows.ERROR_INVALID_FUNCTION},
		&os.PathError{Op: "sync", Path: "x", Err: windows.ERROR_INVALID_PARAMETER},
	} {
		if !syncUnsupported(err) {
			t.Errorf("syncUnsupported(%v) = false, want true", err)
		}
	}
	for _, err := range []error{nil, windows.ERROR_DISK_FULL, windows.ERROR_ACCESS_DENIED} {
		if syncUnsupported(err) {
			t.Errorf("syncUnsupported(%v) = true, want false", err)
		}
	}
}

// A link planted between Lstat and CreateFile must land on the reparse point
// itself rather than following it to the target, so ownPart refuses it.
func TestOpenSharedDoesNotFollowSymlink(t *testing.T) {
	dir := t.TempDir()
	theirs := filepath.Join(dir, "theirs")
	link := filepath.Join(dir, "x.csv.gz.part")
	if err := os.WriteFile(theirs, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(theirs, link); err != nil {
		t.Skip(err)
	}
	file, created, err := openShared(link)
	if err == nil {
		defer file.Close()
		if created {
			t.Error("openShared on an existing symlink reported created=true, want false")
		}
		if err := checkPartFile(file, link); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("checkPartFile(symlink) = %v, want link refusal", err)
		}
		if err := ownPart(file, link); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("ownPart(symlink) = %v, want link refusal", err)
		}
	}
	if got, err := os.ReadFile(theirs); err != nil || string(got) != "theirs" {
		t.Errorf("linked target holds %q (%v), want it untouched", got, err)
	}

	// Nor create the target of a dangling symlink.
	if err := os.Remove(theirs); err != nil {
		t.Fatal(err)
	}
	file2, created2, err := openShared(link)
	if err == nil {
		defer file2.Close()
		if created2 {
			t.Error("openShared on a dangling symlink reported created=true, want false")
		}
		if err := checkPartFile(file2, link); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("checkPartFile(dangling symlink) = %v, want link refusal", err)
		}
		if err := ownPart(file2, link); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("ownPart(dangling symlink) = %v, want link refusal", err)
		}
	}
	if _, err := os.Lstat(theirs); !os.IsNotExist(err) {
		t.Errorf("openShared on a dangling symlink created its target: %v", err)
	}
}
