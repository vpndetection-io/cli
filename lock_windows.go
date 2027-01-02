package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
		runtime.KeepAlive(sd)
		return nil, err
	}
	if owner == nil {
		runtime.KeepAlive(sd)
		return nil, errors.ErrUnsupported
	}
	out, err := owner.Copy()
	runtime.KeepAlive(sd)
	return out, err
}

// accountOnlySDDL is a protected DACL granting full access to account alone
// while overriding Windows' implicit owner WRITE_DAC with READ_CONTROL only,
// so a shared owner group cannot edit the DACL to grant itself read access.
func accountOnlySDDL(account *windows.SID) string {
	return "D:P(A;;RC;;;OW)(A;;FA;;;" + account.String() + ")"
}

// privateAccess is an access list for one account, with nothing inherited.
// When the token's default owner is known to be that same account, OWNER RIGHTS
// is granted full access so a file on a share signed in to as another account
// stays readable; if the default owner differs (such as BUILTIN\Administrators
// in an elevated prompt) or cannot be read, OW is restricted to READ_CONTROL
// so no other account in a shared owner group can read the file or edit its
// DACL.
func privateAccess(account, defaultOwner *windows.SID) (sddl string, grantsOwner bool) {
	if defaultOwner != nil && defaultOwner.Equals(account) {
		return "D:P(A;;FA;;;OW)(A;;FA;;;" + account.String() + ")", true
	}
	return accountOnlySDDL(account), false
}

// isGuestSID reports whether owner is a built-in Guest account (local, domain,
// or remote NT machine SID ending in RID 501).
func isGuestSID(owner *windows.SID) bool {
	if owner.IsWellKnown(windows.WinAccountGuestSid) ||
		owner.IsWellKnown(windows.WinAccountDomainGuestsSid) {
		return true
	}
	const (
		ntNonUnique  = 21  // SECURITY_NT_NON_UNIQUE (S-1-5-21-...)
		guestUserRID = 501 // DOMAIN_USER_RID_GUEST
	)
	n := owner.SubAuthorityCount()
	return owner.IdentifierAuthority() == windows.SECURITY_NT_AUTHORITY &&
		n >= 2 &&
		owner.SubAuthority(0) == ntNonUnique &&
		owner.SubAuthority(uint32(n-1)) == guestUserRID
}

// isUnixSID reports whether owner is under the Samba Unix SID authority
// (S-1-22-*, e.g. Unix User\nobody S-1-22-1-65534), which a NAS can assign for
// guest or force-user mappings while still resolving it as SidTypeUser.
func isUnixSID(owner *windows.SID) bool {
	unixAuthority := windows.SidIdentifierAuthority{Value: [6]byte{0, 0, 0, 0, 0, 22}}
	return owner.IdentifierAuthority() == unixAuthority
}

// checkSingleUserOwner reports whether owner is known to be a single non-shared
// user account (on server, or on the local machine when server is empty). Any
// group, Guest account, unmapped Samba Unix SID, shared well-known SID, or
// unresolvable SID returns false so OWNER RIGHTS is never left in place when
// ownership cannot be verified. lookupErr is non-nil when LookupAccount failed.
func checkSingleUserOwner(owner *windows.SID, server string) (safe bool, lookupErr error) {
	if owner == nil ||
		owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) ||
		owner.IsWellKnown(windows.WinBuiltinUsersSid) ||
		owner.IsWellKnown(windows.WinBuiltinGuestsSid) ||
		owner.IsWellKnown(windows.WinWorldSid) ||
		owner.IsWellKnown(windows.WinAuthenticatedUserSid) ||
		owner.IsWellKnown(windows.WinAnonymousSid) ||
		isGuestSID(owner) ||
		isUnixSID(owner) {
		return false, nil
	}
	_, _, accType, err := owner.LookupAccount(server)
	if err != nil {
		return false, err
	}
	return accType == windows.SidTypeUser, nil
}

// serverFromFinalPath returns the UNC server name from a GetFinalPathNameByHandle
// DOS path, or "" for a local volume.
func serverFromFinalPath(p string) string {
	if rest, ok := strings.CutPrefix(p, `\\?\`); ok {
		if len(rest) >= 4 && strings.EqualFold(rest[:4], `UNC\`) {
			server, _, _ := strings.Cut(rest[4:], `\`)
			return server
		}
		return ""
	}
	if strings.HasPrefix(p, `\\.\`) {
		return ""
	}
	if rest, ok := strings.CutPrefix(p, `\\`); ok {
		server, _, _ := strings.Cut(rest, `\`)
		return server
	}
	return ""
}

// serverOfHandle returns the UNC server hosting handle, or "" for a local file.
func serverOfHandle(handle windows.Handle) string {
	buf := make([]uint16, 128)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return ""
		}
		if n < uint32(len(buf)) {
			return serverFromFinalPath(windows.UTF16ToString(buf[:n]))
		}
		buf = make([]uint16, n)
	}
}

func sameFileHandle(a, b windows.Handle) (bool, error) {
	var ia, ib windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(a, &ia); err != nil {
		return false, err
	}
	if err := windows.GetFileInformationByHandle(b, &ib); err != nil {
		return false, err
	}
	return ia.VolumeSerialNumber == ib.VolumeSerialNumber &&
		ia.FileIndexHigh == ib.FileIndexHigh &&
		ia.FileIndexLow == ib.FileIndexLow, nil
}

var errKeyFileUnreadable = errors.New("cannot keep key file readable after restricting permissions")

// verifyReadable confirms this process can open name for reading under its
// current DACL and that it refers to handle. On a remote share mapped as
// another account, the server does not recognize the local SID, so the read
// check fails before any secret is written. If the file system does not support
// GetFileInformationByHandle, the identity check is inconclusive and skipped
// because handle already prevents deleting or replacing name.
func verifyReadable(handle windows.Handle, name *uint16) error {
	readHandle, err := windows.CreateFile(
		name,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return fmt.Errorf("%w: %w", errKeyFileUnreadable, err)
	}
	defer windows.CloseHandle(readHandle)
	same, err := sameFileHandle(handle, readHandle)
	if err != nil {
		if fsOpUnsupported(err) {
			return nil
		}
		return err
	}
	if !same {
		return fmt.Errorf("%w: key file changed while verifying permissions", errKeyFileUnreadable)
	}
	return nil
}

// checkOwnerSafe reports whether handle's assigned owner is safe to leave with
// OWNER RIGHTS on a persistent-ACL file system.
func checkOwnerSafe(handle windows.Handle, account *windows.SID) (safe bool, lookupErr error, err error) {
	var fsFlags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &fsFlags, nil, 0); err == nil &&
		fsFlags&windows.FILE_PERSISTENT_ACLS == 0 {
		return true, nil, nil
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			return true, nil, nil
		}
		return false, nil, err
	}
	if sd == nil {
		return false, nil, errors.New("file system returned no owner security descriptor")
	}
	owner, _, err := sd.Owner()
	if err != nil {
		runtime.KeepAlive(sd)
		return false, nil, err
	}
	if owner != nil && owner.Equals(account) {
		runtime.KeepAlive(sd)
		return true, nil, nil
	}
	safe, lookupErr = checkSingleUserOwner(owner, serverOfHandle(handle))
	runtime.KeepAlive(sd)
	return safe, lookupErr, nil
}

func deleteByHandle(handle windows.Handle) error {
	var del byte = 1
	return windows.SetFileInformationByHandle(handle, windows.FileDispositionInfo, &del, 1)
}

func cleanupNewFile(handle windows.Handle, path string, hasDelete bool) {
	removed := hasDelete && deleteByHandle(handle) == nil
	_ = windows.CloseHandle(handle)
	if !removed {
		_ = os.Remove(path)
	}
}

func createNewFile(name *uint16, attrs *windows.SecurityAttributes, share uint32) (windows.Handle, bool, error) {
	const flags = windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_FLAG_OPEN_REPARSE_POINT
	handle, err := windows.CreateFile(
		name,
		windows.GENERIC_WRITE|windows.DELETE,
		share,
		attrs,
		windows.CREATE_NEW,
		flags,
		0,
	)
	if err == nil {
		return handle, true, nil
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		handle, err = windows.CreateFile(name, windows.GENERIC_WRITE, share, attrs, windows.CREATE_NEW, flags, 0)
		return handle, false, err
	}
	return 0, false, err
}

// createAccountOnly creates path with a protected DACL granting full access to
// account alone (with OWNER RIGHTS restricted to READ_CONTROL to strip implicit
// owner WRITE_DAC) and verifies this process can open it for reading before
// returning the handle.
func createAccountOnly(path string, name *uint16, account *windows.SID) (*os.File, error) {
	sd, err := windows.SecurityDescriptorFromString(accountOnlySDDL(account))
	if err != nil {
		return nil, err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: sd}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	handle, hasDelete, err := createNewFile(name, &attributes, windows.FILE_SHARE_READ)
	runtime.KeepAlive(sd)
	if err != nil {
		return nil, err
	}
	if err := verifyReadable(handle, name); err != nil {
		cleanupNewFile(handle, path, hasDelete)
		return nil, err
	}
	return os.NewFile(uintptr(handle), path), nil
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
	if !grantsOwner {
		file, err := createAccountOnly(path, name, user.User.Sid)
		if err != nil {
			if errors.Is(err, errKeyFileUnreadable) {
				err = fmt.Errorf("%w; use a local path", err)
			}
			return nil, &os.PathError{Op: "create", Path: path, Err: err}
		}
		return file, nil
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, err
	}
	attributes := windows.SecurityAttributes{SecurityDescriptor: sd}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	// Share mode 0 while OWNER RIGHTS is in place prevents another member of a
	// shared owner group from opening a read handle before ownership is checked.
	handle, hasDelete, err := createNewFile(name, &attributes, 0)
	runtime.KeepAlive(sd)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	safe, lookupErr, err := checkOwnerSafe(handle, user.User.Sid)
	if err != nil {
		cleanupNewFile(handle, path, hasDelete)
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	if safe {
		return os.NewFile(uintptr(handle), path), nil
	}
	cleanupNewFile(handle, path, hasDelete)
	file, err := createAccountOnly(path, name, user.User.Sid)
	if err != nil {
		if lookupErr != nil {
			err = fmt.Errorf(
				"cannot verify key file owner is a single user (%v): %w; use a local path",
				lookupErr, err,
			)
		} else {
			err = fmt.Errorf("key file owner is a shared account: %w; use a local path", err)
		}
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	return file, nil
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

func fsOpUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, windows.ERROR_INVALID_FUNCTION) ||
		errors.Is(err, windows.ERROR_INVALID_PARAMETER) ||
		errors.Is(err, windows.ERROR_NOT_SUPPORTED)
}

// syncUnsupported reports whether err is a file system saying it cannot flush.
// Go's syscall.EINVAL on Windows is a placeholder no system call returns; a
// driver that does not implement FlushFileBuffers answers one of these instead.
func syncUnsupported(err error) bool {
	return fsOpUnsupported(err)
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
