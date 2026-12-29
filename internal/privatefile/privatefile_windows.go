package privatefile

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Harden changes only the named application-owned path. Child files inherit
// this DACL; Windows mode bits cannot express per-user access.
func Harden(path string, directory bool) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	flags := ""
	if directory {
		flags = "OICI"
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;" + flags + ";FA;;;" + user.User.Sid.String() + ")(A;" + flags + ";FA;;;SY)(A;" + flags + ";FA;;;BA)")
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

func Check(path string) error {
	return checkACL(windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION))
}

func CheckFile(file *os.File) error {
	return checkACL(windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION))
}

func checkACL(sd *windows.SECURITY_DESCRIPTOR, err error) error {
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	if dacl == nil || dacl.AceCount == 0 {
		return errors.New("private file has no access control list")
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return errors.New("unsupported file access rule")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.Equals(user.User.Sid) && !sid.IsWellKnown(windows.WinLocalSystemSid) && !sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return errors.New("file grants access to other users")
		}
	}
	return nil
}

func replace(ctx context.Context, from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	// A reader can briefly hold either file without FILE_SHARE_DELETE.
	// Keep the old file in place and retry only that sharing conflict.
	for delay := time.Millisecond; ; delay *= 2 {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := windows.MoveFileEx(f, t, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
		if err != windows.ERROR_SHARING_VIOLATION || delay > 64*time.Millisecond {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

// Windows cannot FlushFileBuffers on a directory. Replace uses WRITE_THROUGH;
// callers sync file contents before replacement.
func SyncDirectory(string) error { return nil }

// Keep a handle without FILE_SHARE_DELETE open across the path-based ACL
// update and write-through replacement. Check it against the read directory.
func WriteIn(ctx context.Context, root *os.Root, name string, data []byte) error {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return os.ErrInvalid
	}
	dir, err := os.Open(root.Name())
	if err != nil {
		return err
	}
	defer dir.Close()
	opened, err := dir.Stat()
	if err != nil {
		return err
	}
	expected, err := root.Stat(".")
	if err != nil {
		return err
	}
	if !os.SameFile(opened, expected) {
		return errors.New("private file directory changed")
	}
	return WriteFile(ctx, root.Name(), ".draft-*", filepath.Join(root.Name(), name), data)
}

func SyncRoot(*os.Root) error { return nil }
