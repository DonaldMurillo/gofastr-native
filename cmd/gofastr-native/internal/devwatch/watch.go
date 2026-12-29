package devwatch

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

// stamp is what a poll compares. A save by rename changes the set or the
// stamp, so editors that replace files are seen too.
type Stamp struct {
	Size int64
	Mod  int64
	mode fs.FileMode
}

// watchSet is the polled input of one app. Directories are read
// non-recursively on every poll, so a new file in a watched package is
// seen without recomputing the set. Embed patterns are matched against the
// package directory on every poll, so a new file a pattern would embed,
// even one in a new subdirectory, is seen the same way.
type WatchSet struct {
	Dirs       []string    // package directories, sorted
	Files      []string    // embedded files, go.mod and go.sum, sorted
	Embeds     []EmbedTree // //go:embed patterns, sorted
	Exclude    []string    // build output directories
	Screenshot string      // absolute capture destination, if configured
}

// embedTree is one //go:embed pattern of one package. A poll reads only
// the directories the pattern can reach: each path element is matched with
// path.Match, and a matched directory is taken whole, as go:embed does.
// Symbolic links are never followed.
type EmbedTree struct {
	Dir     string // package directory
	Pattern string // slash-separated, without the all: prefix
	All     bool   // all: keeps names starting with . or _ inside matched directories
}

func (w WatchSet) Equal(other WatchSet) bool {
	return slices.Equal(w.Dirs, other.Dirs) && slices.Equal(w.Files, other.Files) && slices.Equal(w.Embeds, other.Embeds)
}

func (w WatchSet) Covers(p string) bool {
	if w.IsScreenshot(p) {
		return false
	}
	if _, found := slices.BinarySearch(w.Files, p); found {
		return true
	}
	if _, found := slices.BinarySearch(w.Dirs, filepath.Dir(p)); found && !watchIgnoredName(filepath.Base(p)) {
		return true
	}
	return slices.ContainsFunc(w.Embeds, func(t EmbedTree) bool { return t.Covers(p, w.Exclude) })
}

func (w WatchSet) Fingerprint() map[string]Stamp {
	stamps := map[string]Stamp{}
	for _, dir := range w.Dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && !watchIgnoredName(entry.Name()) {
				if info, err := entry.Info(); err == nil {
					stamps[filepath.Join(dir, entry.Name())] = Stamp{info.Size(), info.ModTime().UnixNano(), info.Mode()}
				}
			}
		}
	}
	for _, p := range w.Files {
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
			stamps[p] = Stamp{info.Size(), info.ModTime().UnixNano(), info.Mode()}
		}
	}
	for _, tree := range w.Embeds {
		tree.walk(tree.Dir, 0, false, w.Exclude, stamps)
	}
	if len(w.Exclude) != 0 || w.Screenshot != "" {
		maps.DeleteFunc(stamps, func(p string, _ Stamp) bool {
			return WatchExcludedPath(p, w.Exclude) || w.IsScreenshot(p)
		})
	}
	return stamps
}

func (w WatchSet) IsScreenshot(p string) bool {
	if w.Screenshot == "" {
		return false
	}
	base, name := filepath.Base(p), filepath.Base(w.Screenshot)
	if base != name && (runtime.GOOS != "windows" || !strings.EqualFold(base, name)) {
		return false
	}
	dir, parent := filepath.Dir(p), filepath.Dir(w.Screenshot)
	if dir == parent {
		return true
	}
	a, errA := os.Stat(dir)
	b, errB := os.Stat(parent)
	if errA == nil && errB == nil {
		return os.SameFile(a, b)
	}
	if !errors.Is(errA, os.ErrNotExist) || !errors.Is(errB, os.ErrNotExist) {
		return false
	}
	dir, errA = projectfs.ResolveExistingPath(dir)
	parent, errB = projectfs.ResolveExistingPath(parent)
	return errA == nil && errB == nil && (dir == parent || runtime.GOOS == "windows" && strings.EqualFold(dir, parent))
}

func (t EmbedTree) elements() []string { return strings.Split(t.Pattern, "/") }

func (t EmbedTree) walk(dir string, depth int, matched bool, exclude []string, stamps map[string]Stamp) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	elements := t.elements()
	for _, entry := range entries {
		name, child := entry.Name(), filepath.Join(dir, entry.Name())
		switch {
		case entry.IsDir():
			if below, ok := t.enterDir(elements, depth, matched, name); ok && !WatchExcludedPath(child, exclude) && !projectfs.FileExists(filepath.Join(child, "go.mod")) {
				t.walk(child, depth+1, below, exclude, stamps)
			}
		case entry.Type().IsRegular() && t.acceptFile(elements, depth, matched, name):
			if info, err := entry.Info(); err == nil {
				stamps[child] = Stamp{info.Size(), info.ModTime().UnixNano(), info.Mode()}
			}
		}
	}
}

func (t EmbedTree) enterDir(elements []string, depth int, matched bool, name string) (below, ok bool) {
	if WatchExcludedDirs[name] {
		return false, false
	}
	if matched {
		return true, t.All || !hiddenEmbedName(name)
	}
	if depth >= len(elements) {
		return false, false
	}
	if found, _ := path.Match(elements[depth], name); !found {
		return false, false
	}
	return depth+1 == len(elements), true
}

func (t EmbedTree) acceptFile(elements []string, depth int, matched bool, name string) bool {
	if watchTemporaryName(name) {
		return false
	}
	if matched {
		return t.All || !hiddenEmbedName(name)
	}
	if depth+1 != len(elements) {
		return false
	}
	found, _ := path.Match(elements[depth], name)
	return found
}

func (t EmbedTree) Covers(file string, exclude []string) bool {
	if WatchExcludedPath(file, exclude) || !PathWithin(t.Dir, file) {
		return false
	}
	rel, err := filepath.Rel(t.Dir, file)
	if err != nil || rel == "." {
		return false
	}
	parts, elements := strings.Split(filepath.ToSlash(rel), "/"), t.elements()
	depth, matched := 0, false
	for _, name := range parts[:len(parts)-1] {
		var ok bool
		if matched, ok = t.enterDir(elements, depth, matched, name); !ok {
			return false
		}
		depth++
	}
	return t.acceptFile(elements, depth, matched, parts[len(parts)-1])
}

func hiddenEmbedName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

func WatchExcludedPath(p string, exclude []string) bool {
	return slices.ContainsFunc(exclude, func(ex string) bool { return ex != "" && PathWithin(ex, p) })
}

func SameFingerprint(a, b map[string]Stamp) bool { return maps.Equal(a, b) }

func ChangedPaths(before, after map[string]Stamp, limit int) []string {
	var paths []string
	for p, s := range after {
		if old, ok := before[p]; !ok || old != s {
			paths = append(paths, p)
		}
	}
	for p := range before {
		if _, ok := after[p]; !ok {
			paths = append(paths, p+" (removed)")
		}
	}
	sort.Strings(paths)
	if len(paths) > limit {
		paths = append(paths[:limit], fmt.Sprintf("and %d more", len(paths)-limit))
	}
	return paths
}

func watchIgnoredName(name string) bool {
	return strings.HasPrefix(name, ".") || watchTemporaryName(name)
}

func watchTemporaryName(name string) bool {
	if strings.HasPrefix(name, "#") || strings.HasPrefix(name, ".#") || name == "4913" {
		return true
	}
	return slices.ContainsFunc([]string{"~", ".swp", ".swx", ".swo", ".tmp", "___jb_tmp___", "___jb_old___"}, func(s string) bool {
		return strings.HasSuffix(name, s)
	})
}

var WatchExcludedDirs = map[string]bool{"dist": true, ".git": true, "node_modules": true, "vendor": true, "testdata": true}

func NewEmbedTree(dir, pattern string) (EmbedTree, bool) {
	tree := EmbedTree{Dir: dir, Pattern: pattern}
	if rest, ok := strings.CutPrefix(pattern, "all:"); ok {
		tree.Pattern, tree.All = rest, true
	}
	if tree.Pattern == "" || path.Clean(tree.Pattern) != tree.Pattern || strings.HasPrefix(tree.Pattern, "/") {
		return EmbedTree{}, false
	}
	for _, el := range tree.elements() {
		if el == "." || el == ".." {
			return EmbedTree{}, false
		}
		if _, err := path.Match(el, ""); err != nil {
			return EmbedTree{}, false
		}
	}
	return tree, true
}

func PathWithin(base, p string) bool {
	if base == "" {
		return false
	}
	base, p = filepath.Clean(base), filepath.Clean(p)
	if runtime.GOOS == "windows" {
		base, p = strings.ToLower(base), strings.ToLower(p)
	}
	rel, err := filepath.Rel(base, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func Rebase(base map[string]Stamp, old, next WatchSet) map[string]Stamp {
	current := next.Fingerprint()
	adjusted := map[string]Stamp{}
	for p, s := range current {
		if old.Covers(p) {
			if before, ok := base[p]; ok {
				adjusted[p] = before
			}
			continue
		}
		adjusted[p] = s
	}
	for p, before := range base {
		if _, ok := adjusted[p]; !ok && next.Covers(p) {
			if _, exists := current[p]; !exists {
				adjusted[p] = before
			}
		}
	}
	return adjusted
}
