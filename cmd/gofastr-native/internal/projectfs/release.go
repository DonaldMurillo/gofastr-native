package projectfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// inside reports whether path is dir or below it, lexically or after
// resolving symlinks. Missing suffixes must use the same resolved ancestors
// as existing paths (notably /var -> /private/var on macOS). Resolution errors
// fail closed because this guards signing inputs from output cleanup.
func Inside(dir, path string) bool {
	within := func(dir, path string) bool {
		rel, err := filepath.Rel(dir, path)
		return err == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return true
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return true
	}
	if within(dir, path) {
		return true
	}
	if dir, err = ResolveExistingPath(dir); err != nil {
		return true
	}
	path, err = ResolveExistingPath(path)
	return err != nil || within(dir, path)
}

// resolveExistingPath resolves the deepest existing ancestor and preserves any
// missing suffix. A dangling link or inaccessible ancestor is an error, rather
// than evidence that an input is safely outside the output directory.
func ResolveExistingPath(path string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	} else if _, statErr := os.Lstat(path); !errors.Is(statErr, os.ErrNotExist) {
		return "", err
	} else if parent := filepath.Dir(path); parent == path {
		return "", err
	} else if resolved, err := ResolveExistingPath(parent); err != nil {
		return "", err
	} else {
		return filepath.Join(resolved, filepath.Base(path)), nil
	}
}
