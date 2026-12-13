package winhost

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"
)

type folderDir struct{ *os.File }

// Resolve the absolute selection one directory at a time. O_PATH allows
// traversal through searchable parents without requiring read permission.
func openFolderRoot(name string) (*folderDir, error) {
	if len(name) >= unix.PathMax || !filepath.IsAbs(name) || filepath.Clean(name) != name {
		return nil, errInvalidFolder
	}
	parent, err := os.OpenFile("/", unix.O_PATH|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	dir := &folderDir{parent}
	for part := range strings.SplitSeq(strings.TrimPrefix(name, "/"), "/") {
		if part == "" {
			break
		}
		next, err := dir.openChild(part, unix.O_PATH|unix.O_DIRECTORY, 0)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = &folderDir{next}
	}
	defer dir.Close()
	return dir.openDir(".")
}

// The walker passes a single validated component relative to a pinned
// directory. Never follow a replacement link or wait on a replacement FIFO.
func (dir *folderDir) openChild(name string, flags int, mode uint32) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, mode)
	runtime.KeepAlive(dir)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), filepath.Join(dir.Name(), name)), nil
}

func (dir *folderDir) lstat(name string) (os.FileInfo, error) {
	file, err := dir.openChild(name, unix.O_PATH, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return file.Stat()
}

func (dir *folderDir) openDir(name string) (*folderDir, error) {
	file, err := dir.openChild(name, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	return &folderDir{file}, nil
}

func (dir *folderDir) openSource(name string) (*os.File, error) {
	return dir.openChild(name, unix.O_RDONLY|unix.O_NOCTTY, 0)
}

func isReparsePoint(info os.FileInfo) bool {
	return info != nil && info.Mode()&os.ModeSymlink != 0
}

func (dir *folderDir) makeShareDir(name string, allowExisting bool) (*folderDir, error) {
	err := unix.Mkdirat(int(dir.Fd()), name, 0700)
	runtime.KeepAlive(dir)
	if err != nil && !(allowExisting && os.IsExist(err)) {
		return nil, err
	}
	return dir.openDir(name)
}

func (dir *folderDir) createShareFile(name string) (*os.File, error) {
	return dir.openChild(name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL, 0600)
}
