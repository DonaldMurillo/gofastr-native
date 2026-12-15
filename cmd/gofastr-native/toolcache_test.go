package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var toolEnv = []string{"go1.27.4", "darwin", "arm64", "", "", "1"}

var toolModules = []string{
	"golang.org/x/mobile\tv0.0.0-20261011034528-197770444867\th1:mobile=\tfalse",
	"golang.org/x/tools\tv0.53.0\th1:tools=\tfalse",
	"golang.org/x/mobile\tv0.0.0-20261011034528-197770444867\th1:mobile=\tfalse", // go list repeats modules
	"",
}

func TestToolCacheKeyFollowsVersionsAndToolchain(t *testing.T) {
	key, reason := toolCacheKey(toolEnv, toolModules)
	if key == "" {
		t.Fatalf("no key: %s", reason)
	}
	reordered := []string{toolModules[1], toolModules[0]}
	if again, _ := toolCacheKey(toolEnv, reordered); again != key {
		t.Fatalf("module order changed the key: %s != %s", again, key)
	}
	changed := map[string][2][]string{
		"Go version":    {{"go1.27.5", "darwin", "arm64", "", "", "1"}, toolModules},
		"host arch":     {{"go1.27.4", "darwin", "amd64", "", "", "1"}, toolModules},
		"GOFLAGS":       {{"go1.27.4", "darwin", "arm64", "-trimpath", "", "1"}, toolModules},
		"mobile module": {toolEnv, {"golang.org/x/mobile\tv0.0.0-20261111000000-aaaaaaaaaaaa\th1:other=\tfalse", toolModules[1]}},
		"dependency":    {toolEnv, {toolModules[0], "golang.org/x/tools\tv0.54.0\th1:newer=\tfalse"}},
	}
	for name, inputs := range changed {
		if other, _ := toolCacheKey(inputs[0], inputs[1]); other == "" || other == key {
			t.Errorf("%s: key %q, want a new key", name, other)
		}
	}
	uncacheable := map[string][]string{
		"local replace": {"golang.org/x/mobile\tv0.0.0-20261011034528-197770444867\th1:mobile=\tfalse\t../mobile\t"},
		"main module":   {"golang.org/x/mobile\t\t\ttrue"},
		"no checksum":   {"golang.org/x/mobile\tv0.1.0\t\tfalse"},
		"no modules":    {""},
	}
	for name, modules := range uncacheable {
		if other, reason := toolCacheKey(toolEnv, modules); other != "" || reason == "" {
			t.Errorf("%s: key %q reason %q, want no key and a reason", name, other, reason)
		}
	}
	if replaced, _ := toolCacheKey(toolEnv, []string{"golang.org/x/mobile\tv0.1.0\th1:x=\tfalse\texample.com/fork\tv0.1.1"}); replaced == "" {
		t.Error("a replacement by another module version must stay cacheable")
	}
}

// fakeToolBuilds replaces the go build of gomobile and gobind with one
// that writes content and counts the calls.
func fakeToolBuilds(t *testing.T, root string, key *string, content *string) *int {
	t.Helper()
	builds := 0
	oldRoot, oldKey, oldBuild := toolCacheRoot, gomobileToolKeyFunc, buildGoTool
	t.Cleanup(func() { toolCacheRoot, gomobileToolKeyFunc, buildGoTool = oldRoot, oldKey, oldBuild })
	toolCacheRoot = func(*runner) string { return root }
	gomobileToolKeyFunc = func(*runner) (string, string) {
		if *key == "" {
			return "", "golang.org/x/mobile is replaced by a local directory"
		}
		return *key, ""
	}
	buildGoTool = func(r *runner, desc, out, pkg string) error {
		r.header(desc)
		builds++
		return os.WriteFile(out, []byte(*content+" "+filepath.Base(pkg)), 0o700)
	}
	return &builds
}

func TestBootstrapGomobileReusesCachedTools(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	key, content := strings.Repeat("a", 32), "v1"
	builds := fakeToolBuilds(t, root, &key, &content)
	bin := filepath.Join(t.TempDir(), "bin")
	var out bytes.Buffer
	r := &runner{ctx: context.Background(), out: &out}

	if err := bootstrapGomobile(r, bin); err != nil {
		t.Fatal(err)
	}
	if *builds != 2 {
		t.Fatalf("cache miss built %d tools, want 2", *builds)
	}
	gomobile := filepath.Join(bin, executableName("gomobile"))
	if got, _ := os.ReadFile(gomobile); string(got) != "v1 gomobile" {
		t.Fatalf("bin gomobile = %q", got)
	}
	if !toolsPresent(filepath.Join(root, key)) {
		t.Fatal("the cache entry was not stored")
	}
	if !strings.Contains(r.env[len(r.env)-1], "PATH="+bin) {
		t.Fatalf("bin is not first on PATH: %v", r.env)
	}
	old := backdate(t, gomobile)

	// Same key: nothing is built and bin keeps its timestamp.
	r = &runner{ctx: context.Background(), out: &out}
	if err := bootstrapGomobile(r, bin); err != nil {
		t.Fatal(err)
	}
	if *builds != 2 {
		t.Fatalf("cache hit rebuilt the tools (%d builds)", *builds)
	}
	if got := modTime(t, gomobile); !got.Equal(old) {
		t.Fatal("a cache hit rewrote an identical gomobile in bin")
	}
	if !strings.Contains(out.String(), "reuse gomobile and gobind from the tool cache") {
		t.Fatalf("cache hit not reported:\n%s", out.String())
	}

	// Another output directory shares the entry.
	other := filepath.Join(t.TempDir(), "bin")
	if err := bootstrapGomobile(&runner{ctx: context.Background(), out: &out}, other); err != nil {
		t.Fatal(err)
	}
	if *builds != 2 {
		t.Fatal("a second output directory rebuilt the tools")
	}

	// A new key (another x/mobile version or toolchain) builds again, and
	// bin receives the new binaries.
	key, content = strings.Repeat("b", 32), "v2"
	if err := bootstrapGomobile(&runner{ctx: context.Background(), out: &out}, bin); err != nil {
		t.Fatal(err)
	}
	if *builds != 4 {
		t.Fatalf("a new key built %d tools in total, want 4", *builds)
	}
	if got, _ := os.ReadFile(gomobile); string(got) != "v2 gomobile" {
		t.Fatalf("bin gomobile after a key change = %q", got)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("a staging directory was left: %s", entry.Name())
		}
	}
}

func TestBootstrapGomobileWithoutCacheBuildsIntoBin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	key, content := "", "local"
	builds := fakeToolBuilds(t, root, &key, &content)
	bin := filepath.Join(t.TempDir(), "bin")
	var out bytes.Buffer
	for range 2 {
		if err := bootstrapGomobile(&runner{ctx: context.Background(), out: &out}, bin); err != nil {
			t.Fatal(err)
		}
	}
	if *builds != 4 {
		t.Fatalf("uncacheable tools were built %d times over two runs, want 4", *builds)
	}
	if !strings.Contains(out.String(), "not cached: golang.org/x/mobile is replaced by a local directory") {
		t.Fatalf("missing reason:\n%s", out.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("an uncacheable build wrote to the cache")
	}
}

func TestBootstrapGomobileDryRunPrintsBuildsOnly(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache")
	key, content := strings.Repeat("c", 32), "v1"
	builds := fakeToolBuilds(t, root, &key, &content)
	var out bytes.Buffer
	bin := filepath.Join(t.TempDir(), "bin")
	r := &runner{ctx: context.Background(), out: &out, dryRun: true}
	// The fake writes files, so route the dry run through the real step
	// printer instead.
	buildGoTool = func(r *runner, desc, out, pkg string) error { return r.run(desc, "go", "build", "-o", out, pkg) }
	if err := bootstrapGomobile(r, bin); err != nil {
		t.Fatal(err)
	}
	if *builds != 0 || !strings.Contains(out.String(), "build gomobile at the version go.mod pins") {
		t.Fatalf("dry run: %d builds\n%s", *builds, out.String())
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("a dry run touched the tool cache")
	}
}

func TestToolCacheRootHonorsEnvironment(t *testing.T) {
	dir := t.TempDir()
	r := &runner{getenv: func(key string) string {
		if key == toolCacheEnv {
			return dir
		}
		return ""
	}}
	if got := toolCacheRoot(r); got != dir {
		t.Fatalf("root = %q, want %q", got, dir)
	}
	r.getenv = func(key string) string {
		if key == toolCacheEnv {
			return "OFF"
		}
		return ""
	}
	if got := toolCacheRoot(r); got != "" {
		t.Fatalf("root with caching off = %q", got)
	}
}

// This module pins golang.org/x/mobile from the module proxy, so the real
// query yields a stable key.
func TestGomobileToolKeyForThisModule(t *testing.T) {
	r := &runner{ctx: context.Background(), out: &bytes.Buffer{}}
	key, reason := gomobileToolKey(r)
	if key == "" {
		t.Fatalf("no key for this module: %s", reason)
	}
	if again, _ := gomobileToolKey(r); again != key {
		t.Fatalf("key changed between identical queries: %s, %s", key, again)
	}
}
