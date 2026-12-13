//go:build !windows && !linux

package winhost

import (
	"errors"
	"os"
)

type folderDir struct {
	*os.File
	root *os.Root
}

func openFolderRoot(name string) (*folderDir, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, errSymlinkRefused
	}
	if !info.IsDir() {
		return nil, errInvalidFolder
	}
	root, err := os.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	dir, err := openFolderDir(root)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat()
	if err != nil {
		dir.Close()
		return nil, err
	}
	if !os.SameFile(info, opened) {
		dir.Close()
		return nil, errInputChanged
	}
	return dir, nil
}

func openFolderDir(root *os.Root) (*folderDir, error) {
	file, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	return &folderDir{File: file, root: root}, nil
}

func (dir *folderDir) Close() error {
	return errors.Join(dir.File.Close(), dir.root.Close())
}

func (dir *folderDir) lstat(name string) (os.FileInfo, error) {
	return dir.root.Lstat(name)
}

func (dir *folderDir) openDir(name string) (*folderDir, error) {
	root, err := dir.root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	return openFolderDir(root)
}

func (dir *folderDir) openSource(name string) (*os.File, error) {
	return dir.root.Open(name)
}

func isReparsePoint(info os.FileInfo) bool {
	return info != nil && info.Mode()&os.ModeSymlink != 0
}

func (dir *folderDir) makeShareDir(name string, allowExisting bool) (*folderDir, error) {
	if err := dir.root.Mkdir(name, 0700); err != nil && !(allowExisting && os.IsExist(err)) {
		return nil, err
	}
	return dir.openDir(name)
}

func (dir *folderDir) createShareFile(name string) (*os.File, error) {
	return dir.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
}
