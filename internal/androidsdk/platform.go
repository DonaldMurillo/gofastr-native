// Package androidsdk locates installed stable Android SDK platforms.
package androidsdk

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Highest returns the jar and API level of the newest stable platform.
// API 37 introduced minor platform versions such as android-37.0.
func Highest(roots ...string) (jar string, api int) {
	bestMinor := -1
	for _, root := range roots {
		dir := filepath.Join(root, "platforms")
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			name, ok := strings.CutPrefix(entry.Name(), "android-")
			if !ok || !entry.IsDir() {
				continue
			}
			level, version := parseVersion(name)
			if level < 1 || level < api {
				continue
			}
			if level == api && version <= bestMinor {
				continue
			}
			path := filepath.Join(dir, entry.Name(), "android.jar")
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				jar, api, bestMinor = path, level, version
			}
		}
	}
	return jar, api
}

func parseVersion(name string) (int, int) {
	major, minor, hasMinor := strings.Cut(name, ".")
	level, err := strconv.Atoi(major)
	if err != nil {
		return 0, 0
	}
	if !hasMinor {
		return level, -1
	}
	version, err := strconv.Atoi(minor)
	if err != nil || version < 0 {
		return 0, 0
	}
	return level, version
}
