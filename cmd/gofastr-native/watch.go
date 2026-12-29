package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/devwatch"
)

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
func newWatchLoop(r *runner, queries []watchQuery, exclude []string, screenshot string, out io.Writer, poll, settle time.Duration, build func(context.Context) error) (*devwatch.DevLoop, error) {
	set, err := computeWatchSet(r, queries, exclude, screenshot)
	if err != nil {
		return nil, err
	}
	fmt.Fprintf(out, "watching %d directories and %d files\n", len(set.Dirs), len(set.Files))
	lastWatchError := ""
	return &devwatch.DevLoop{
		Poll: poll, Settle: settle, MaxSettle: devMaxSettle,
		Now: time.Now, Sleep: devwatch.SleepContext, Out: out,
		Scan:  func() map[string]devwatch.Stamp { return set.Fingerprint() },
		Build: build,
		Refresh: func(base map[string]devwatch.Stamp) map[string]devwatch.Stamp {
			next, err := computeWatchSet(r, queries, exclude, screenshot)
			if err != nil {
				if msg := err.Error(); msg != lastWatchError {
					fmt.Fprintf(out, "\nkeeping the previous watch set: %v\n", err)
					lastWatchError = msg
				}
				return base
			}
			lastWatchError = ""
			if next.Equal(set) {
				return base
			}
			base = devwatch.Rebase(base, set, next)
			set = next
			fmt.Fprintf(out, "now watching %d directories and %d files\n", len(set.Dirs), len(set.Files))
			return base
		},
	}, nil
}

func computeWatchSet(r *runner, queries []watchQuery, exclude []string, screenshot string) (devwatch.WatchSet, error) {
	query := *r
	query.dryRun = false
	modCache, err := query.quietOutput("go", "env", "GOMODCACHE")
	if err != nil {
		return devwatch.WatchSet{}, fmt.Errorf("locate the Go module cache: %w", err)
	}
	modCache = strings.TrimSpace(modCache)
	index := watchIndex{dirs: map[string]bool{}, files: map[string]bool{}, embeds: map[devwatch.EmbedTree]bool{}}
	for _, q := range queries {
		decoder, err := watchPackages(query, q)
		if err != nil {
			return devwatch.WatchSet{}, err
		}
		for {
			var p goListPackage
			if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return devwatch.WatchSet{}, fmt.Errorf("go list %s: %w", q.pattern, err)
			}
			if p.Standard || p.Dir == "" || p.Module == nil || !watchLocalModule(p.Module) || devwatch.PathWithin(modCache, p.Dir) || !watchIncludedDir(p.Module.Dir, p.Dir, exclude) {
				continue
			}
			index.add(p)
		}
	}
	set := devwatch.WatchSet{Exclude: exclude, Screenshot: screenshot, Dirs: slices.Sorted(maps.Keys(index.dirs)), Files: slices.Sorted(maps.Keys(index.files))}
	for tree := range index.embeds {
		set.Embeds = append(set.Embeds, tree)
	}
	slices.SortFunc(set.Embeds, func(a, b devwatch.EmbedTree) int {
		if c := strings.Compare(a.Dir, b.Dir); c != 0 {
			return c
		}
		if c := strings.Compare(a.Pattern, b.Pattern); c != 0 {
			return c
		}
		return strings.Compare(fmt.Sprint(a.All), fmt.Sprint(b.All))
	})
	if len(set.Dirs) == 0 {
		return set, errors.New("go list found no local packages to watch")
	}
	return set, nil
}

func watchLocalModule(m *goListModule) bool {
	return m.Main || m.Replace != nil && m.Replace.Version == "" && m.Dir != ""
}

func watchIncludedDir(moduleDir, dir string, exclude []string) bool {
	if devwatch.WatchExcludedPath(dir, exclude) {
		return false
	}
	rel, err := filepath.Rel(moduleDir, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if devwatch.WatchExcludedDirs[part] || part != "." && strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}

func watchPackages(query runner, q watchQuery) (*json.Decoder, error) {
	args := []string{"list", "-e", "-deps", "-json"}
	if q.test {
		args = append(args, "-test")
	}
	query.dir = q.dir
	cmd := query.command("go", append(args, q.pattern)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("go list %s: %v\n%s", q.pattern, err, strings.TrimSpace(stderr.String()))
	}
	return json.NewDecoder(&stdout), nil
}

type watchIndex struct {
	dirs, files map[string]bool
	embeds      map[devwatch.EmbedTree]bool
}

func (index watchIndex) add(p goListPackage) {
	dir := filepath.Clean(p.Dir)
	index.dirs[dir] = true
	for _, embedded := range slices.Concat(p.EmbedFiles, p.TestEmbedFiles, p.XTestEmbedFiles) {
		index.files[filepath.Join(dir, filepath.FromSlash(embedded))] = true
	}
	for _, pattern := range slices.Concat(p.EmbedPatterns, p.TestEmbedPatterns, p.XTestEmbedPatterns) {
		if tree, ok := devwatch.NewEmbedTree(dir, pattern); ok {
			index.embeds[tree] = true
		}
	}
	if p.Module.GoMod != "" {
		index.files[filepath.Clean(p.Module.GoMod)] = true
		index.files[filepath.Join(filepath.Dir(p.Module.GoMod), "go.sum")] = true
	}
}
