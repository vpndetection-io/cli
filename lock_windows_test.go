package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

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

// The folder's permissions are inherited by any file made with none of its own, so a key in a shared
// folder would be everyone's.
func TestCreatePrivateIsThisAccountsAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "web.key")
	file, err := createPrivate(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	tok := windows.GetCurrentProcessToken()
	user, err := tok.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	def, _ := tokenDefaultOwner(tok)
	// Written out and back, since the text names some accounts by an alias.
	sddl, _ := privateAccess(user.User.Sid, def)
	want, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	if sd.String() != want.String() {
		t.Errorf("the file's access list is %s, want this account alone and nothing inherited, %s", sd, want)
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		t.Fatal(err)
	}
	if got, grants := privateAccess(user.User.Sid, admins); grants || strings.Contains(got, ";OW)") {
		t.Errorf("elevated privateAccess granted OW: %s", got)
	}
	if got, grants := privateAccess(user.User.Sid, nil); grants || strings.Contains(got, ";OW)") {
		t.Errorf("unknown default owner privateAccess granted OW: %s", got)
	}
	if got, grants := privateAccess(user.User.Sid, user.User.Sid); !grants || !strings.Contains(got, ";OW)") {
		t.Errorf("user-owned privateAccess omitted OW: %s", got)
	}
	if isSingleUserOwner(admins, "") {
		t.Error("isSingleUserOwner(BUILTIN\\Administrators) = true, want false")
	}
	if isSingleUserOwner(nil, "") {
		t.Error("isSingleUserOwner(nil) = true, want false")
	}
	unmapped, err := windows.StringToSid("S-1-5-21-1-2-3-999999")
	if err != nil {
		t.Fatal(err)
	}
	if isSingleUserOwner(unmapped, "") {
		t.Error("isSingleUserOwner(unmapped SID) = true, want false")
	}
	if !isSingleUserOwner(user.User.Sid, "") {
		t.Error("isSingleUserOwner(current user) = false, want true")
	}
	for in, wantServer := range map[string]string{
		`\\?\C:\Users\alice\web.key`:       "",
		`\\?\UNC\fileserver\share\web.key`: "fileserver",
		`\\?\unc\fileserver\share\web.key`: "fileserver",
		`\\fileserver\share\web.key`:       "fileserver",
		`\\.\C:\Users\alice\web.key`:       "",
	} {
		if got := serverFromFinalPath(in); got != wantServer {
			t.Errorf("serverFromFinalPath(%q) = %q, want %q", in, got, wantServer)
		}
	}
	// Exercise narrowToAccount and deleteByHandle on a real handle so the
	// narrowed DACL, read-back check and handle-based cleanup are verified live.
	narrowPath := filepath.Join(t.TempDir(), "narrow.key")
	narrowName, err := windows.UTF16PtrFromString(narrowPath)
	if err != nil {
		t.Fatal(err)
	}
	owSD, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;OW)(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	attrs := windows.SecurityAttributes{SecurityDescriptor: owSD}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	nh, err := windows.CreateFile(
		narrowName,
		windows.GENERIC_WRITE|windows.WRITE_DAC|windows.DELETE,
		windows.FILE_SHARE_READ,
		&attrs,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := serverOfHandle(nh); got != "" {
		t.Errorf("serverOfHandle(local temp file) = %q, want empty", got)
	}
	if err := narrowToAccount(nh, narrowName, user.User.Sid); err != nil {
		_ = windows.CloseHandle(nh)
		t.Fatalf("narrowToAccount failed: %v", err)
	}
	narrowedSD, err := windows.GetSecurityInfo(nh, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		_ = windows.CloseHandle(nh)
		t.Fatal(err)
	}
	if strings.Contains(narrowedSD.String(), ";OW)") {
		t.Errorf("narrowToAccount left OW in DACL: %s", narrowedSD)
	}
	if err := deleteByHandle(nh); err != nil {
		_ = windows.CloseHandle(nh)
		t.Fatalf("deleteByHandle failed: %v", err)
	}
	if err := windows.CloseHandle(nh); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(narrowPath); !os.IsNotExist(err) {
		t.Errorf("deleteByHandle left %s behind (err=%v)", narrowPath, err)
	}
	if again, err := createPrivate(path); err == nil {
		_ = again.Close()
		t.Error("createPrivate opened a file that was already there")
	}
	if _, err := os.ReadFile(path); err != nil {
		t.Errorf("the account that made the file can't read it: %v", err)
	}
}

// A link planted under the name, to a file that isn't there yet, would have the secret written there.
func TestCreatePrivateFollowsNoLink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "theirs"), filepath.Join(dir, "web.key")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	if file, err := createPrivate(link); err == nil {
		_ = file.Close()
		t.Error("createPrivate opened a link")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Errorf("createPrivate made the link's target: %v", err)
	}
}

func TestOwnerOfNewIsWhoOwnsAFileMadeHere(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.part")
	file, _, err := openShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	want, _, err := sd.Owner()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ownerOfNew(filepath.Dir(path)); err != nil || !got.Equals(want) {
		t.Errorf("ownerOfNew = %v, %v; want %v", got, err, want)
	}
}
