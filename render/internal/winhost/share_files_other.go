//go:build !windows

package winhost

func (s *stagedShare) pinTemp(temp string) (*folderDir, error) {
	return s.pin(openFolderRoot(temp))
}
