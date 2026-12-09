// Package xdg picks a Linux app's per-user data directory, which the GTK
// renderer and the WebKitGTK web host share.
package xdg

import (
	"fmt"
	"os"
	"path"
)

// DataDir is the app's private data directory, $XDG_DATA_HOME/<id>, or
// ~/.local/share/<id> when XDG_DATA_HOME is unset or not absolute,
// created if missing.
func DataDir(id string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil && os.Getenv("XDG_DATA_HOME") == "" {
		return "", err
	}
	dir, err := Dir(id, os.Getenv("XDG_DATA_HOME"), home)
	if err != nil {
		return "", err
	}
	return dir, os.MkdirAll(dir, 0o700)
}

// Dir picks the data directory for id from XDG_DATA_HOME and the home
// directory, following the XDG Base Directory specification: a relative
// XDG_DATA_HOME is ignored. Paths are slash-separated Linux paths, so it
// gives the same answer when its tests run on another system.
func Dir(id, xdgDataHome, home string) (string, error) {
	if id == "" || id != path.Base(id) || id == "." || id == ".." {
		return "", fmt.Errorf("app ID %q is not a directory name", id)
	}
	if path.IsAbs(xdgDataHome) {
		return path.Join(xdgDataHome, id), nil
	}
	if home == "" {
		return "", fmt.Errorf("no home directory for the app's data")
	}
	return path.Join(home, ".local", "share", id), nil
}
