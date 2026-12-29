package projectfs

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

func ResetDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.MkdirAll(dir, 0o700)
}

func CopyFileOwnerOnly(src, dst string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return WriteOwnerOnly(dst, b)
}

func BytesSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func ReadZipEntryLimited(f *zip.File, limit int64) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(io.LimitReader(rc, limit))
}

// writeFileIfChanged writes b to path with mode perm unless path already
// holds exactly b. An unchanged file keeps its modification time, so tools
// that compare timestamps see no edit; only its mode is corrected when it
// differs. It reports whether the content was written.
func WriteFileIfChanged(path string, b []byte, perm fs.FileMode) (bool, error) {
	if fileHolds(path, b) {
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		if info.Mode().Perm() != perm {
			return false, os.Chmod(path, perm)
		}
		return false, nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return false, err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return false, err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}

// fileHolds reports whether path is a regular file whose content is b. A
// missing file, a directory or any other kind of entry reads as different,
// so the write that follows reports the real problem.
func fileHolds(path string, b []byte) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(b)) {
		return false
	}
	content, err := os.ReadFile(path)
	return err == nil && bytes.Equal(content, b)
}

// pruneGenerated removes files under each root that are not in keep, then
// the directories, roots included, that are left empty. Roots are
// directories the build owns outright (copied renderer and host sources);
// a missing root is skipped. Symbolic links are removed, never followed.
// It returns the removed files, sorted.
func PruneGenerated(roots, keep []string) ([]string, error) {
	kept := make(map[string]bool, len(keep))
	for _, path := range keep {
		kept[filepath.Clean(path)] = true
	}
	var removed []string
	for _, root := range roots {
		root = filepath.Clean(root)
		if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var dirs []string
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				dirs = append(dirs, path)
				return nil
			}
			if kept[path] {
				return nil
			}
			if err := os.Remove(path); err != nil {
				return err
			}
			removed = append(removed, path)
			return nil
		})
		if err != nil {
			return removed, err
		}
		// Deepest first, so a parent empties after its children go.
		slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
		for _, dir := range dirs {
			if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
				if err := os.Remove(dir); err != nil {
					return removed, err
				}
			}
		}
	}
	slices.Sort(removed)
	return removed, nil
}
