//go:build !windows

package winhost

import "os"

func (s *stagedShare) pinTemp(temp string) (*folderDir, error) {
	return s.pin(openFolderRoot(temp))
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
