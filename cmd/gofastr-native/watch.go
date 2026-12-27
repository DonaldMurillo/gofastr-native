package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
)

// stamp is what a poll compares. A save by rename changes the set or the
// stamp, so editors that replace files are seen too.
type stamp struct {
	size int64
	mod  int64
	mode fs.FileMode
}

// watchSet is the polled input of one app. Directories are read
// non-recursively on every poll, so a new file in a watched package is
// seen without recomputing the set. Embed patterns are matched against the
// package directory on every poll, so a new file a pattern would embed,
// even one in a new subdirectory, is seen the same way.
type watchSet struct {
	dirs       []string    // package directories, sorted
	files      []string    // embedded files, go.mod and go.sum, sorted
	embeds     []embedTree // //go:embed patterns, sorted
	exclude    []string    // build output directories
	screenshot string      // absolute capture destination, if configured
}

// embedTree is one //go:embed pattern of one package. A poll reads only
// the directories the pattern can reach: each path element is matched with
// path.Match, and a matched directory is taken whole, as go:embed does.
// Symbolic links are never followed.
type embedTree struct {
	dir     string // package directory
	pattern string // slash-separated, without the all: prefix
	all     bool   // all: keeps names starting with . or _ inside matched directories
}

func (w watchSet) equal(other watchSet) bool {
	return slices.Equal(w.dirs, other.dirs) && slices.Equal(w.files, other.files) && slices.Equal(w.embeds, other.embeds)
}

func (w watchSet) covers(p string) bool {
	if w.isScreenshot(p) {
		return false
	}
	if _, found := slices.BinarySearch(w.files, p); found {
		return true
	}
	if _, found := slices.BinarySearch(w.dirs, filepath.Dir(p)); found && !watchIgnoredName(filepath.Base(p)) {
		return true
	}
	return slices.ContainsFunc(w.embeds, func(t embedTree) bool { return t.covers(p, w.exclude) })
}

func (w watchSet) fingerprint() map[string]stamp {
	stamps := map[string]stamp{}
	for _, dir := range w.dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type().IsRegular() && !watchIgnoredName(entry.Name()) {
				if info, err := entry.Info(); err == nil {
					stamps[filepath.Join(dir, entry.Name())] = stamp{info.Size(), info.ModTime().UnixNano(), info.Mode()}
				}
			}
		}
	}
	for _, p := range w.files {
		if info, err := os.Lstat(p); err == nil && info.Mode().IsRegular() {
			stamps[p] = stamp{info.Size(), info.ModTime().UnixNano(), info.Mode()}
		}
	}
	for _, tree := range w.embeds {
		tree.walk(tree.dir, 0, false, w.exclude, stamps)
	}
	if len(w.exclude) != 0 || w.screenshot != "" {
		maps.DeleteFunc(stamps, func(p string, _ stamp) bool {
			return watchExcludedPath(p, w.exclude) || w.isScreenshot(p)
		})
	}
	return stamps
}

func (w watchSet) isScreenshot(p string) bool {
	if w.screenshot == "" {
		return false
	}
	base, name := filepath.Base(p), filepath.Base(w.screenshot)
	if base != name && (runtime.GOOS != "windows" || !strings.EqualFold(base, name)) {
		return false
	}
	dir, parent := filepath.Dir(p), filepath.Dir(w.screenshot)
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
	dir, errA = resolveExistingPath(dir)
	parent, errB = resolveExistingPath(parent)
	return errA == nil && errB == nil && (dir == parent || runtime.GOOS == "windows" && strings.EqualFold(dir, parent))
}

func (t embedTree) elements() []string { return strings.Split(t.pattern, "/") }

func (t embedTree) walk(dir string, depth int, matched bool, exclude []string, stamps map[string]stamp) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	elements := t.elements()
	for _, entry := range entries {
		name, child := entry.Name(), filepath.Join(dir, entry.Name())
		switch {
		case entry.IsDir():
			if below, ok := t.enterDir(elements, depth, matched, name); ok && !watchExcludedPath(child, exclude) && !fileExists(filepath.Join(child, "go.mod")) {
				t.walk(child, depth+1, below, exclude, stamps)
			}
		case entry.Type().IsRegular() && t.acceptFile(elements, depth, matched, name):
			if info, err := entry.Info(); err == nil {
				stamps[child] = stamp{info.Size(), info.ModTime().UnixNano(), info.Mode()}
			}
		}
	}
}

func (t embedTree) enterDir(elements []string, depth int, matched bool, name string) (below, ok bool) {
	if watchExcludedDirs[name] {
		return false, false
	}
	if matched {
		return true, t.all || !hiddenEmbedName(name)
	}
	if depth >= len(elements) {
		return false, false
	}
	if found, _ := path.Match(elements[depth], name); !found {
		return false, false
	}
	return depth+1 == len(elements), true
}

func (t embedTree) acceptFile(elements []string, depth int, matched bool, name string) bool {
	if watchTemporaryName(name) {
		return false
	}
	if matched {
		return t.all || !hiddenEmbedName(name)
	}
	if depth+1 != len(elements) {
		return false
	}
	found, _ := path.Match(elements[depth], name)
	return found
}

func (t embedTree) covers(file string, exclude []string) bool {
	if watchExcludedPath(file, exclude) || !pathWithin(t.dir, file) {
		return false
	}
	rel, err := filepath.Rel(t.dir, file)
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

func watchExcludedPath(p string, exclude []string) bool {
	return slices.ContainsFunc(exclude, func(ex string) bool { return ex != "" && pathWithin(ex, p) })
}

func sameFingerprint(a, b map[string]stamp) bool { return maps.Equal(a, b) }

func changedPaths(before, after map[string]stamp, limit int) []string {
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

var watchExcludedDirs = map[string]bool{"dist": true, ".git": true, "node_modules": true, "vendor": true, "testdata": true}

type goListPackage struct {
	Dir                                                  string
	ImportPath                                           string
	Standard                                             bool
	Module                                               *goListModule
	EmbedPatterns, TestEmbedPatterns, XTestEmbedPatterns []string
	EmbedFiles, TestEmbedFiles, XTestEmbedFiles          []string
}

type watchQuery struct {
	dir     string
	pattern string
	test    bool
}

// newWatchLoop computes the initial watch set and builds a devLoop that
// refreshes it after each iteration.
func newWatchLoop(r *runner, queries []watchQuery, exclude []string, screenshot string, out io.Writer, poll, settle time.Duration, build func(context.Context) error) (*devLoop, error) {
	set, err := computeWatchSet(r, queries, exclude, screenshot)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "watching %d directories and %d files\n", len(set.dirs), len(set.files))
	lastWatchError := ""
	return &devLoop{
		poll: poll, settle: settle, maxSettle: devMaxSettle,
		now: time.Now, sleep: sleepContext, out: out,
		scan:  func() map[string]stamp { return set.fingerprint() },
		build: build,
		refresh: func(base map[string]stamp) map[string]stamp {
			next, err := computeWatchSet(r, queries, exclude, screenshot)
			if err != nil {
				if msg := err.Error(); msg != lastWatchError {
					fmt.Fprintf(out, "\nkeeping the previous watch set: %v\n", err)
					lastWatchError = msg
				}
				return base
			}
			lastWatchError = ""
			if next.equal(set) {
				return base
			}
			base = rebase(base, set, next)
			set = next
			fmt.Fprintf(out, "now watching %d directories and %d files\n", len(set.dirs), len(set.files))
			return base
		},
	}, nil
}

func computeWatchSet(r *runner, queries []watchQuery, exclude []string, screenshot string) (watchSet, error) {
	query := *r
	query.dryRun = false
	modCache, _ := query.quietOutput("go", "env", "GOMODCACHE")
	modCache = strings.TrimSpace(modCache)
	dirs, files, embeds := map[string]bool{}, map[string]bool{}, map[embedTree]bool{}
	for _, q := range queries {
		args := []string{"list", "-e", "-deps", "-json"}
		if q.test {
			args = append(args, "-test")
		}
		query.dir = q.dir
		cmd := query.command("go", append(args, q.pattern)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			return watchSet{}, fmt.Errorf("go list %s: %v\n%s", q.pattern, err, strings.TrimSpace(stderr.String()))
		}
		decoder := json.NewDecoder(&stdout)
		for {
			var p goListPackage
			if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return watchSet{}, fmt.Errorf("go list %s: %w", q.pattern, err)
			}
			if p.Standard || p.Dir == "" || p.Module == nil || !watchLocalModule(p.Module) || pathWithin(modCache, p.Dir) || !watchIncludedDir(p.Module.Dir, p.Dir, exclude) {
				continue
			}
			dir := filepath.Clean(p.Dir)
			dirs[dir] = true
			for _, embedded := range slices.Concat(p.EmbedFiles, p.TestEmbedFiles, p.XTestEmbedFiles) {
				files[filepath.Join(dir, filepath.FromSlash(embedded))] = true
			}
			for _, pattern := range slices.Concat(p.EmbedPatterns, p.TestEmbedPatterns, p.XTestEmbedPatterns) {
				if tree, ok := newEmbedTree(dir, pattern); ok {
					embeds[tree] = true
				}
			}
			if p.Module.GoMod != "" {
				files[filepath.Clean(p.Module.GoMod)] = true
				files[filepath.Join(filepath.Dir(p.Module.GoMod), "go.sum")] = true
			}
		}
	}
	set := watchSet{exclude: exclude, screenshot: screenshot, dirs: slices.Sorted(maps.Keys(dirs)), files: slices.Sorted(maps.Keys(files))}
	for tree := range embeds {
		set.embeds = append(set.embeds, tree)
	}
	slices.SortFunc(set.embeds, func(a, b embedTree) int {
		if c := strings.Compare(a.dir, b.dir); c != 0 {
			return c
		}
		if c := strings.Compare(a.pattern, b.pattern); c != 0 {
			return c
		}
		return strings.Compare(fmt.Sprint(a.all), fmt.Sprint(b.all))
	})
	if len(set.dirs) == 0 {
		return set, errors.New("go list found no local packages to watch")
	}
	return set, nil
}

func newEmbedTree(dir, pattern string) (embedTree, bool) {
	tree := embedTree{dir: dir, pattern: pattern}
	if rest, ok := strings.CutPrefix(pattern, "all:"); ok {
		tree.pattern, tree.all = rest, true
	}
	if tree.pattern == "" || path.Clean(tree.pattern) != tree.pattern || strings.HasPrefix(tree.pattern, "/") {
		return embedTree{}, false
	}
	for _, el := range tree.elements() {
		if el == "." || el == ".." {
			return embedTree{}, false
		}
		if _, err := path.Match(el, ""); err != nil {
			return embedTree{}, false
		}
	}
	return tree, true
}

func watchLocalModule(m *goListModule) bool {
	return m.Main || m.Replace != nil && m.Replace.Version == "" && m.Dir != ""
}

func watchIncludedDir(moduleDir, dir string, exclude []string) bool {
	if watchExcludedPath(dir, exclude) {
		return false
	}
	rel, err := filepath.Rel(moduleDir, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if watchExcludedDirs[part] || part != "." && strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func pathWithin(base, p string) bool {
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

func rebase(base map[string]stamp, old, next watchSet) map[string]stamp {
	current := next.fingerprint()
	adjusted := map[string]stamp{}
	for p, s := range current {
		if old.covers(p) {
			if before, ok := base[p]; ok {
				adjusted[p] = before
			}
			continue
		}
		adjusted[p] = s
	}
	for p, before := range base {
		if _, ok := adjusted[p]; !ok && next.covers(p) {
			if _, exists := current[p]; !exists {
				adjusted[p] = before
			}
		}
	}
	return adjusted
}
