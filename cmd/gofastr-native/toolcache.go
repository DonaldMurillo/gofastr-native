package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
)

// The gomobile and gobind binaries every mobile and macOS build needs are
// cached per user, keyed by everything that decides their bytes: the Go
// toolchain, the target the go command builds for, GOFLAGS and
// GOEXPERIMENT, and the version and checksum of every module the two
// commands import. A key changes whenever go.mod pins another
// golang.org/x/mobile or the toolchain changes, so a stale binary is never
// reused. A module replaced by a local directory has no checksum, and the
// tools are then rebuilt every time, as before.
//
// GOFASTR_NATIVE_TOOL_CACHE names another cache directory, or "off" to
// build the tools into the output directory on every build.

const toolCacheEnv = "GOFASTR_NATIVE_TOOL_CACHE"

// toolCacheVersion changes when the cache layout or key inputs change.
const toolCacheVersion = "gofastr-native tool cache v1"

var gomobileTools = []string{"gomobile", "gobind"}

// toolCacheRoot is the directory holding one subdirectory per key, or ""
// when caching is off. Tests replace it.
var toolCacheRoot = func(r *runner) string {
	switch value := r.envValue(toolCacheEnv); {
	case strings.EqualFold(value, "off"):
		return ""
	case value != "":
		if abs, err := filepath.Abs(value); err == nil {
			return abs
		}
		return ""
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gofastr-native", "tools")
}

// gomobileToolKeyFunc computes the cache key; tests replace it.
var gomobileToolKeyFunc = gomobileToolKey

// buildGoTool builds one tool package into out; tests replace it.
var buildGoTool = func(r *runner, desc, out, pkg string) error {
	return r.run(desc, "go", "build", "-o", out, pkg)
}

// gomobileToolKey asks the go command, read-only and without a step, for
// the inputs of the tools' build. reason explains an empty key.
func gomobileToolKey(r *runner) (key, reason string) {
	query := *r
	query.dryRun, query.out, query.probe = false, io.Discard, nil
	env, err := query.query("go", "env", "GOVERSION", "GOOS", "GOARCH", "GOFLAGS", "GOEXPERIMENT", "CGO_ENABLED")
	if err != nil {
		return "", "go env failed"
	}
	modules, err := query.query("go", "list", "-deps", "-f",
		"{{with .Module}}{{.Path}}\t{{.Version}}\t{{.Sum}}\t{{.Main}}{{with .Replace}}\t{{.Path}}\t{{.Version}}{{end}}{{end}}",
		"golang.org/x/mobile/cmd/gomobile", "golang.org/x/mobile/cmd/gobind")
	if err != nil {
		return "", "go list could not resolve golang.org/x/mobile"
	}
	return toolCacheKey(strings.Split(strings.TrimSpace(env), "\n"), strings.Split(modules, "\n"))
}

// toolCacheKey hashes the go env lines and go list module lines into a
// directory name. Modules without a version and checksum (the main module,
// a local replacement) make the build uncacheable.
func toolCacheKey(env, modules []string) (key, reason string) {
	seen := map[string]bool{}
	var lines []string
	for _, line := range modules {
		line = strings.TrimSpace(line)
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		fields := strings.Split(line, "\t")
		if len(fields) < 4 || fields[1] == "" || fields[2] == "" || fields[3] == "true" {
			return "", fields[0] + " is the main module or has no checksum"
		}
		if len(fields) > 4 && (len(fields) < 6 || fields[5] == "") {
			return "", fields[0] + " is replaced by a local directory"
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "", "go list found no modules for gomobile"
	}
	slices.Sort(lines)
	if len(env) == 0 || strings.TrimSpace(env[0]) == "" {
		return "", "go env reported no GOVERSION"
	}
	sum := sha256.New()
	fmt.Fprintln(sum, toolCacheVersion)
	for _, line := range env {
		fmt.Fprintln(sum, strings.TrimSpace(line))
	}
	for _, line := range lines {
		fmt.Fprintln(sum, line)
	}
	return hex.EncodeToString(sum.Sum(nil))[:32], ""
}

// bootstrapGomobile puts the gomobile and gobind the module pins (the
// go.mod tool directive) into bin and puts bin first on PATH, so nothing
// is installed globally and every run uses the same version. Binaries built
// for the same key come from the per-user tool cache; bin receives a copy
// only when its own differs, so an unchanged tool keeps its timestamp.
func bootstrapGomobile(r *runner, bin string) error {
	if err := r.do("create the tools directory", func() error { return os.MkdirAll(bin, 0o700) }); err != nil {
		return err
	}
	defer func() {
		r.env = append(r.env, "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}()
	root := ""
	if !r.dryRun {
		root = toolCacheRoot(r)
	}
	key, reason := "", "dry run"
	if root != "" {
		key, reason = gomobileToolKeyFunc(r)
	}
	if key == "" {
		if root != "" {
			fmt.Fprintf(r.out, "    (gomobile and gobind are not cached: %s)\n", reason)
		}
		return buildGomobileTools(r, bin, "")
	}
	cached := filepath.Join(root, key)
	if !toolsPresent(cached) {
		if err := fillToolCache(r, root, key); err != nil {
			return err
		}
	}
	return r.do("reuse gomobile and gobind from the tool cache ("+key[:12]+")", func() error {
		for _, tool := range gomobileTools {
			content, err := os.ReadFile(filepath.Join(cached, projectfs.ExecutableName(tool)))
			if err != nil {
				return err
			}
			if _, err := projectfs.WriteFileIfChanged(filepath.Join(bin, projectfs.ExecutableName(tool)), content, 0o700); err != nil {
				return err
			}
		}
		return nil
	})
}

func buildGomobileTools(r *runner, dir, suffix string) error {
	for _, tool := range gomobileTools {
		if err := buildGoTool(r, "build "+tool+" at the version go.mod pins"+suffix, filepath.Join(dir, projectfs.ExecutableName(tool)), "golang.org/x/mobile/cmd/"+tool); err != nil {
			return gomobileHint(err)
		}
	}
	return nil
}

// fillToolCache builds both tools into a private temporary directory and
// renames it into place, so a concurrent build never sees half a cache
// entry. If another build won the rename, its entry is used.
func fillToolCache(r *runner, root, key string) error {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(root, key+".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	if err := buildGomobileTools(r, staging, " (cached for later builds)"); err != nil {
		return err
	}
	if err := os.Rename(staging, filepath.Join(root, key)); err != nil {
		if toolsPresent(filepath.Join(root, key)) {
			return nil
		}
		return fmt.Errorf("store gomobile and gobind in the tool cache: %w", err)
	}
	return nil
}

// toolsPresent reports whether dir holds both tools as regular files.
func toolsPresent(dir string) bool {
	for _, tool := range gomobileTools {
		info, err := os.Lstat(filepath.Join(dir, projectfs.ExecutableName(tool)))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return false
		}
	}
	return true
}

func gomobileHint(err error) error {
	return fmt.Errorf("%w\n    (the module running gofastr-native must require golang.org/x/mobile: go get -tool golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind)", err)
}
