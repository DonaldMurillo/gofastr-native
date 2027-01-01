//go:build !windows

// Package privatefile keeps installation files private on each host OS.
package privatefile

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
)

func Harden(path string, directory bool) error {
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}

func Check(path string) error {
	return checkMode(os.Lstat(path))
}

func CheckFile(file *os.File) error {
	return checkMode(file.Stat())
}

func checkMode(info os.FileInfo, err error) error {
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0077 != 0 {
		return errors.New("file grants access to other users")
	}
	return nil
}

func replace(ctx context.Context, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func SyncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// WriteIn keeps both the temporary file and the rename relative to the
// directory opened for the revision check.
func WriteIn(ctx context.Context, root *os.Root, name string, data []byte) error {
	tmp := ".draft-" + rand.Text()
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	defer file.Close()
	if err := writeAndClose(file, data); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		return err
	}
	return SyncRoot(root)
}

func SyncRoot(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
