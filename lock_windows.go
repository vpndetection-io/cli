package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
	"unsafe"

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

// openShared opens path to read and write, creating it where there is none,
// follows no link, and lets it be renamed or removed while it is open, which a
// file os.OpenFile opens here refuses. created is true when this call created
// the file exclusively.
func openShared(path string) (*os.File, bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	const (
		access = windows.GENERIC_READ | windows.GENERIC_WRITE
		share  = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
		flags  = windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_FLAG_OPEN_REPARSE_POINT
	)
	handle, err := windows.CreateFile(name, access, share, nil, windows.CREATE_NEW, flags, 0)
	if err == nil {
		return os.NewFile(uintptr(handle), path), true, nil
	}
	if !errors.Is(err, windows.ERROR_FILE_EXISTS) {
		return nil, false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	handle, err = windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING, flags, 0)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil, false, errPartVanished
	}
	if err != nil {
		return nil, false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), false, nil
}

// checkPartFile refuses a link or directory before any lock is attempted.
// Opening with FILE_FLAG_OPEN_REPARSE_POINT lands on the reparse point itself
// rather than following it, so checking the handle closes the race between
// Lstat and CreateFile.
func checkPartFile(file *os.File, path string) error {
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("%s is a link; remove it, or name another file", path)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return fmt.Errorf("%s is not a regular file; remove it, or name another file", path)
	}
	return nil
}

// ownPart refuses an existing .part file that is a link, has more than one
// link, or belongs to another account. Run after tryLock so an active download
// reports "still running" rather than telling the caller to remove it.
func ownPart(file *os.File, path string) error {
	handle := windows.Handle(file.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("%s is a link; remove it, or name another file", path)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return fmt.Errorf("%s is not a regular file; remove it, or name another file", path)
	}
	if info.NumberOfLinks > 1 {
		return fmt.Errorf("%s has more than one link; remove it, or name another file", path)
	}
	return ownedByCurrentUser(handle, path)
}

func ownedByCurrentUser(handle windows.Handle, path string) error {
	var fsFlags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &fsFlags, nil, 0); err == nil &&
		fsFlags&windows.FILE_PERSISTENT_ACLS == 0 {
		return nil
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			return nil
		}
		return err
	}
	if sd == nil {
		return nil
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil {
		runtime.KeepAlive(sd)
		return err
	}
	// File systems without security descriptors can synthesize Everyone (S-1-1-0).
	if owner.IsWellKnown(windows.WinWorldSid) {
		runtime.KeepAlive(sd)
		return nil
	}
	tok := windows.GetCurrentProcessToken()
	user, err := tok.GetTokenUser()
	if err != nil {
		runtime.KeepAlive(sd)
		return err
	}
	if owner.Equals(user.User.Sid) {
		runtime.KeepAlive(sd)
		return nil
	}
	// An elevated administrator's new files are owned by the token's default
	// owner (BUILTIN\Administrators), not its own user SID.
	if def, err := tokenDefaultOwner(tok); err == nil && def != nil && owner.Equals(def) {
		runtime.KeepAlive(sd)
		return nil
	}
	// A share that gives new files another owner gave it to a run of ours that was cut short, too.
	if given, err := ownerOfNew(filepath.Dir(path)); err == nil && owner.Equals(given) {
		runtime.KeepAlive(sd)
		return nil
	}
	runtime.KeepAlive(sd)
	return fmt.Errorf("%s belongs to another account; remove it, or name another file", path)
}

// ownerOfNew is who owns a file this process makes in dir.
func ownerOfNew(dir string) (*windows.SID, error) {
	probe, err := os.CreateTemp(dir, ".vpndetection-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = probe.Close()
		_ = os.Remove(probe.Name())
	}()
	sd, err := windows.GetSecurityInfo(
		windows.Handle(probe.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return nil, err
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return nil, err
	}
	if owner == nil {
		return nil, errors.ErrUnsupported
	}
	out, err := owner.Copy()
	runtime.KeepAlive(sd)
	return out, err
}

// privateAccess is an access list for one account, with nothing inherited.
// When the token's default owner is known to be that same account, OWNER RIGHTS
// is also granted so a file on a share signed in to as another account stays
// readable; if the default owner differs (such as BUILTIN\Administrators in an
// elevated prompt) or cannot be read, OW is omitted so no other account gains
// access.
func privateAccess(account, defaultOwner *windows.SID) (sddl string, grantsOwner bool) {
	if defaultOwner != nil && defaultOwner.Equals(account) {
		return "D:P(A;;FA;;;OW)(A;;FA;;;" + account.String() + ")", true
	}
	return "D:P(A;;FA;;;" + account.String() + ")", false
}

// isSharedOwner reports whether owner is a group or shared well-known account
// that must never receive OWNER RIGHTS on a private key file.
func isSharedOwner(owner *windows.SID) bool {
	if owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		owner.IsWellKnown(windows.WinBuiltinUsersSid) ||
		owner.IsWellKnown(windows.WinBuiltinGuestsSid) ||
		owner.IsWellKnown(windows.WinWorldSid) ||
		owner.IsWellKnown(windows.WinAuthenticatedUserSid) ||
		owner.IsWellKnown(windows.WinAnonymousSid) {
		return true
	}
	_, _, accType, err := owner.LookupAccount("")
	return err == nil && (accType == windows.SidTypeGroup ||
		accType == windows.SidTypeAlias ||
		accType == windows.SidTypeWellKnownGroup)
}

// dropSharedOwnerRights strips OWNER RIGHTS from handle if the file system
// supports persistent ACLs and assigned the new file a shared or group owner.
func dropSharedOwnerRights(handle windows.Handle, account *windows.SID) error {
	var fsFlags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &fsFlags, nil, 0); err == nil &&
		fsFlags&windows.FILE_PERSISTENT_ACLS == 0 {
		return nil
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			return nil
		}
		return err
	}
	if sd == nil {
		return nil
	}
	owner, _, err := sd.Owner()
	if err != nil {
		runtime.KeepAlive(sd)
		return err
	}
	shared := owner != nil && isSharedOwner(owner)
	runtime.KeepAlive(sd)
	if !shared {
		return nil
	}
	narrowSD, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + account.String() + ")")
	if err != nil {
		return err
	}
	dacl, _, err := narrowSD.DACL()
	if err != nil {
		runtime.KeepAlive(narrowSD)
		return err
	}
	err = windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil)
	runtime.KeepAlive(narrowSD)
	return err
}

// createPrivate makes a new file that this account alone can open, and follows
// no link. Its permissions are given at its creation, since Go's file mode
// restricts nobody here and the folder's would be inherited.
func createPrivate(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	tok := windows.GetCurrentProcessToken()
	user, err := tok.GetTokenUser()
	if err != nil {
		return nil, err
	}
	def, _ := tokenDefaultOwner(tok)
	sddl, grantsOwner := privateAccess(user.User.Sid, def)
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: sd}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	access := uint32(windows.GENERIC_WRITE)
	if grantsOwner {
		access |= windows.WRITE_DAC
	}
	handle, err := windows.CreateFile(name, access, 0, &attributes, windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	if grantsOwner {
		if err := dropSharedOwnerRights(handle, user.User.Sid); err != nil {
			_ = windows.CloseHandle(handle)
			_ = os.Remove(path)
			return nil, &os.PathError{Op: "create", Path: path, Err: err}
		}
	}
	return os.NewFile(uintptr(handle), path), nil
}

func tokenDefaultOwner(tok windows.Token) (*windows.SID, error) {
	n := uint32(64)
	for {
		buf := make([]byte, n)
		err := windows.GetTokenInformation(tok, windows.TokenOwner, &buf[0], uint32(len(buf)), &n)
		if err == nil {
			sid := *(**windows.SID)(unsafe.Pointer(&buf[0]))
			if sid == nil {
				return nil, nil
			}
			out, err := sid.Copy()
			runtime.KeepAlive(buf)
			return out, err
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER || n <= uint32(len(buf)) {
			return nil, err
		}
	}
}

// syncUnsupported reports whether err is a file system saying it cannot flush.
// Go's syscall.EINVAL on Windows is a placeholder no system call returns; a
// driver that does not implement FlushFileBuffers answers one of these instead.
func syncUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, windows.ERROR_INVALID_FUNCTION) ||
		errors.Is(err, windows.ERROR_INVALID_PARAMETER) ||
		errors.Is(err, windows.ERROR_NOT_SUPPORTED)
}

// rename is os.Rename, once nothing has either file open.
func rename(from, to string) error {
	return whenFree(func() error { return os.Rename(from, to) })
}

// whenFree tries do for two seconds: Windows refuses to open or rename a file
// while another process has it open or is moving it, a virus scanner or this
// command run twice.
func whenFree(do func() error) error {
	var err error
	for range 40 {
		err = do()
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
	return err
}
