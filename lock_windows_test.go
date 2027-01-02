package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	if got, grants := privateAccess(user.User.Sid, admins); grants ||
		strings.Contains(got, "(A;;FA;;;OW)") || !strings.Contains(got, "(A;;RC;;;OW)") {
		t.Errorf("elevated privateAccess did not restrict OW to RC: %s", got)
	}
	if got, grants := privateAccess(user.User.Sid, nil); grants ||
		strings.Contains(got, "(A;;FA;;;OW)") || !strings.Contains(got, "(A;;RC;;;OW)") {
		t.Errorf("unknown default owner privateAccess did not restrict OW to RC: %s", got)
	}
	if got, grants := privateAccess(user.User.Sid, user.User.Sid); !grants || !strings.Contains(got, "(A;;FA;;;OW)") {
		t.Errorf("user-owned privateAccess omitted full OW: %s", got)
	}
	if safe, err := checkSingleUserOwner(admins, ""); safe || err != nil {
		t.Errorf("checkSingleUserOwner(BUILTIN\\Administrators) = (%v, %v), want (false, nil)", safe, err)
	}
	if safe, err := checkSingleUserOwner(nil, ""); safe || err != nil {
		t.Errorf("checkSingleUserOwner(nil) = (%v, %v), want (false, nil)", safe, err)
	}
	guest, err := windows.StringToSid("S-1-5-21-1-2-3-501")
	if err != nil {
		t.Fatal(err)
	}
	if safe, err := checkSingleUserOwner(guest, ""); safe || err != nil {
		t.Errorf("checkSingleUserOwner(remote Guest RID 501) = (%v, %v), want (false, nil)", safe, err)
	}
	unixNobody, err := windows.StringToSid("S-1-22-1-65534")
	if err != nil {
		t.Fatal(err)
	}
	if safe, err := checkSingleUserOwner(unixNobody, ""); safe || err != nil {
		t.Errorf("checkSingleUserOwner(Samba Unix nobody) = (%v, %v), want (false, nil)", safe, err)
	}
	unmapped, err := windows.StringToSid("S-1-5-21-1-2-3-999999")
	if err != nil {
		t.Fatal(err)
	}
	if safe, err := checkSingleUserOwner(unmapped, ""); safe || err == nil {
		t.Errorf("checkSingleUserOwner(unmapped SID) = (%v, %v), want (false, non-nil err)", safe, err)
	}
	if safe, err := checkSingleUserOwner(user.User.Sid, ""); !safe || err != nil {
		t.Errorf("checkSingleUserOwner(current user) = (%v, %v), want (true, nil)", safe, err)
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
	// Exercise the OW share=0 creation, handle-based removal, and account-only
	// recreation with read-back verification live.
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
	nh, hasDelete, err := createNewFile(narrowName, &attrs, 0)
	runtime.KeepAlive(owSD)
	if err != nil {
		t.Fatal(err)
	}
	if !hasDelete {
		t.Error("createNewFile on local temp dir returned hasDelete=false, want true")
	}
	if got := serverOfHandle(nh); got != "" {
		t.Errorf("serverOfHandle(local temp file) = %q, want empty", got)
	}
	if r, rerr := os.Open(narrowPath); rerr == nil {
		_ = r.Close()
		cleanupNewFile(nh, narrowPath, hasDelete)
		t.Fatal("another handle opened an OW file while share mode was 0")
	}
	cleanupNewFile(nh, narrowPath, hasDelete)
	if _, err := os.Lstat(narrowPath); !os.IsNotExist(err) {
		t.Fatalf("cleanupNewFile left %s behind (err=%v)", narrowPath, err)
	}
	recreated, err := createAccountOnly(narrowPath, narrowName, user.User.Sid)
	if err != nil {
		t.Fatalf("createAccountOnly failed: %v", err)
	}
	narrowedSD, err := windows.GetSecurityInfo(
		windows.Handle(recreated.Fd()), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		_ = recreated.Close()
		t.Fatal(err)
	}
	if s := narrowedSD.String(); strings.Contains(s, "(A;;FA;;;OW)") || !strings.Contains(s, "(A;;RC;;;OW)") {
		t.Errorf("createAccountOnly DACL = %s, want OW restricted to RC", s)
	}
	if err := recreated.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(narrowPath); err != nil {
		t.Errorf("cannot read account-only recreated key file: %v", err)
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
