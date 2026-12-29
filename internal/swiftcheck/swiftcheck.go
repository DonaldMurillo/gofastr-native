// Package swiftcheck caches compiled Swift object files and Clang/Swift SDK
// module caches across test invocations on macOS so suites that compile small
// test harnesses or extensions against the full render/ios or render/macos
// Swift sources only compile the shared base once per toolchain, SDK build,
// target, and source content hash.
package swiftcheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/cachelock"
)

const (
	// CacheDirEnv points at the shared directory that holds Clang/Swift SDK
	// module caches and content-addressed precompiled Swift object files.
	CacheDirEnv = "GOFASTR_SWIFT_CACHE"

	defaultPrepareTimeout = 5 * time.Minute
	commandWaitDelay      = 5 * time.Second
)

func xcrunCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "xcrun", args...)
	// Ensure a cancelled or timed-out driver cannot block CombinedOutput
	// indefinitely if child swift-frontend processes keep stdout/stderr open.
	cmd.WaitDelay = commandWaitDelay
	return cmd
}

var (
	sdkMu          sync.Mutex
	sdkPaths       = map[string]string{}
	sdkBuildVers   = map[string]string{}
	failedPrepares = map[string]error{}

	versionOnce sync.Once
	swiftVer    string
	swiftVerErr error

	frontendSemOnce sync.Once
	frontendSem     chan struct{}
)

// Jobs returns the parallel compilation job count for swiftc (-j / -num-threads).
func Jobs() int {
	n := runtime.NumCPU()
	if n < 1 {
		return 1
	}
	return n
}

func acquireFrontendSlot(ctx context.Context) (func(), error) {
	frontendSemOnce.Do(func() {
		frontendSem = make(chan struct{}, Jobs())
	})
	select {
	case frontendSem <- struct{}{}:
		return func() { <-frontendSem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Arch maps runtime.GOARCH onto the Apple Swift target architecture.
func Arch() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return runtime.GOARCH
}

// CacheRoot returns the shared Swift cache root directory. Defaults to
// os.UserCacheDir so macOS periodic /tmp cleanup does not evict individual
// cached object files out from under a completed entry.
func CacheRoot() string {
	if dir := strings.TrimSpace(os.Getenv(CacheDirEnv)); dir != "" {
		return dir
	}
	if base, err := os.UserCacheDir(); err == nil && base != "" {
		return filepath.Join(base, "gofastr-swift-cache")
	}
	return filepath.Join(os.TempDir(), "gofastr-swift-cache")
}

// ModuleCacheDir returns a shared Clang/Swift module cache directory
// partitioned by target label (for example "macosx", "iphoneos",
// "iphonesimulator", or "maccatalyst").
func ModuleCacheDir(partition string) (string, error) {
	dir := filepath.Join(CacheRoot(), "module-cache", partition)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create Swift module cache %s: %w", dir, err)
	}
	return dir, nil
}

// ModuleCache is the testing wrapper around ModuleCacheDir.
func ModuleCache(t *testing.T, partition string) string {
	t.Helper()
	dir, err := ModuleCacheDir(partition)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// SDKPath returns the cached `xcrun --sdk <sdk> --show-sdk-path` output.
func SDKPath(sdk string) (string, error) {
	sdkMu.Lock()
	if p, ok := sdkPaths[sdk]; ok {
		sdkMu.Unlock()
		return p, nil
	}
	sdkMu.Unlock()

	out, err := exec.Command("xcrun", "--sdk", sdk, "--show-sdk-path").Output()
	if err != nil {
		return "", err
	}
	p := strings.TrimSpace(string(out))
	if p == "" {
		return "", fmt.Errorf("empty SDK path for %s", sdk)
	}
	sdkMu.Lock()
	sdkPaths[sdk] = p
	sdkMu.Unlock()
	return p, nil
}

// SDKBuildVersion returns the cached `xcrun --sdk <sdk> --show-sdk-build-version`
// output so SDK updates invalidate cached object files even when the path stays
// unchanged.
func SDKBuildVersion(sdk string) (string, error) {
	sdkMu.Lock()
	if v, ok := sdkBuildVers[sdk]; ok {
		sdkMu.Unlock()
		return v, nil
	}
	sdkMu.Unlock()

	out, err := exec.Command("xcrun", "--sdk", sdk, "--show-sdk-build-version").Output()
	if err != nil {
		return "", err
	}
	v := strings.TrimSpace(string(out))
	sdkMu.Lock()
	sdkBuildVers[sdk] = v
	sdkMu.Unlock()
	return v, nil
}

func swiftVersion() (string, error) {
	versionOnce.Do(func() {
		out, err := exec.Command("xcrun", "swiftc", "--version").Output()
		if err != nil {
			swiftVerErr = err
			return
		}
		swiftVer = strings.TrimSpace(string(out))
	})
	return swiftVer, swiftVerErr
}

// Source represents one named Swift source file.
type Source struct {
	Name string
	Data []byte
}

// ReadSourcesFromFS reads the named files from fsys, or every *.swift file at
// the root of fsys when names is empty.
func ReadSourcesFromFS(fsys fs.ReadFileFS, names ...string) ([]Source, error) {
	if len(names) == 0 {
		entries, err := fs.ReadDir(fsys, ".")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".swift") {
				names = append(names, entry.Name())
			}
		}
	}
	out := make([]Source, 0, len(names))
	for _, name := range names {
		data, err := fsys.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("read embedded Swift source %s: %w", name, err)
		}
		out = append(out, Source{Name: name, Data: data})
	}
	return out, nil
}

// SourcesFromFS reads the named files from fsys, or every *.swift file at the
// root of fsys when names is empty.
func SourcesFromFS(t *testing.T, fsys fs.ReadFileFS, names ...string) []Source {
	t.Helper()
	out, err := ReadSourcesFromFS(fsys, names...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// SourcesFromGlob reads every file matching pattern (for example
// "../../render/ios/*.swift") into Sources sorted by filename.
func SourcesFromGlob(t *testing.T, pattern string) []Source {
	t.Helper()
	paths, err := filepath.Glob(pattern)
	if err != nil || len(paths) == 0 {
		t.Fatalf("locate Swift sources %q: %v", pattern, err)
	}
	slices.Sort(paths)
	out := make([]Source, 0, len(paths))
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read Swift source %s: %v", p, err)
		}
		out = append(out, Source{Name: filepath.Base(p), Data: data})
	}
	return out
}

// IOSDeviceSpec returns the shared BaseSpec for compiling against the iOS
// device SDK (iphoneos, arm64-apple-ios16.0).
func IOSDeviceSpec(sources []Source) BaseSpec {
	return BaseSpec{
		SDK:        "iphoneos",
		Partition:  "iphoneos",
		Target:     "arm64-apple-ios16.0",
		ModuleName: "GofastrIOSHost",
		Sources:    sources,
	}
}

// IOSSimulatorSpec returns the shared BaseSpec for compiling against the iOS
// Simulator SDK (iphonesimulator, <arch>-apple-ios16.0-simulator).
func IOSSimulatorSpec(sources []Source) BaseSpec {
	return IOSSimulatorSpecWithMinIOS("16.0", sources)
}

// IOSSimulatorSpecWithMinIOS returns the shared BaseSpec for compiling against
// the iOS Simulator SDK at a specific minimum iOS deployment target.
func IOSSimulatorSpecWithMinIOS(minIOS string, sources []Source) BaseSpec {
	return BaseSpec{
		SDK:        "iphonesimulator",
		Partition:  "iphonesimulator",
		Target:     Arch() + "-apple-ios" + minIOS + "-simulator",
		ModuleName: "GofastrIOSSimHost",
		Sources:    sources,
	}
}

// MacCatalystSpec returns the shared BaseSpec for compiling UIKit tests on Mac
// Catalyst (<arch>-apple-ios16.0-macabi).
func MacCatalystSpec(t *testing.T, sources []Source) (BaseSpec, error) {
	t.Helper()
	sdk, err := SDKPath("macosx")
	if err != nil {
		return BaseSpec{}, err
	}
	frameworks := filepath.Join(sdk, "System", "iOSSupport", "System", "Library", "Frameworks")
	return BaseSpec{
		SDK:         "macosx",
		Partition:   "maccatalyst",
		Target:      Arch() + "-apple-ios16.0-macabi",
		ModuleName:  "UIKitChecks",
		CompileArgs: []string{"-F", frameworks},
		LinkArgs:    []string{"-F", frameworks},
		Sources:     sources,
	}, nil
}

// BaseSpec describes a set of base Swift sources compiled into reusable object
// files for one SDK, target, module name, and compiler flag set.
type BaseSpec struct {
	SDK         string   // xcrun --sdk value: "macosx", "iphoneos", "iphonesimulator"
	Partition   string   // module-cache partition name, e.g. "maccatalyst"
	Target      string   // optional -target triple
	ModuleName  string   // Swift -module-name shared by base and extra files
	CompileArgs []string // extra compiler flags (e.g. "-O", "-F", path)
	LinkArgs    []string // extra linker flags (e.g. "-F", path, "-framework", "CarPlay")
	Sources     []Source
}

// Precompiled holds the materialized base source paths and their precompiled
// object files for one BaseSpec.
type Precompiled struct {
	SDK        string
	SDKPath    string
	Partition  string
	Target     string
	ModuleName string
	ModCache   string
	Compile    []string
	Link       []string
	SrcPaths   []string
	ObjPaths   []string
}

type outputMapEntry struct {
	Object string `json:"object"`
}

func entryComplete(readyPath string, srcPaths, objPaths []string) bool {
	if info, err := os.Stat(readyPath); err != nil || !info.Mode().IsRegular() {
		return false
	}
	for _, p := range srcPaths {
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	for _, p := range objPaths {
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return false
		}
	}
	return true
}

// Prepare ensures the base Swift sources described by spec are compiled into
// object files in the shared cache and returns their paths. Concurrent tests
// and parallel `go test` packages coordinate via a lock file so the base is
// compiled once. If ctx has no deadline, a default timeout is applied so a
// stalled compile fails cleanly rather than hitting go test's panic timeout.
func Prepare(ctx context.Context, t *testing.T, spec BaseSpec) (*Precompiled, error) {
	t.Helper()
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultPrepareTimeout)
		defer cancel()
	}
	sdkPath, err := SDKPath(spec.SDK)
	if err != nil {
		return nil, fmt.Errorf("locate %s SDK: %w", spec.SDK, err)
	}
	sdkBuild, err := SDKBuildVersion(spec.SDK)
	if err != nil {
		return nil, fmt.Errorf("query %s SDK build version: %w", spec.SDK, err)
	}
	ver, err := swiftVersion()
	if err != nil {
		return nil, fmt.Errorf("query swiftc version: %w", err)
	}
	partition := spec.Partition
	if partition == "" {
		partition = spec.SDK
	}
	modCache, err := ModuleCacheDir(partition)
	if err != nil {
		return nil, err
	}

	sources := slices.Clone(spec.Sources)
	slices.SortFunc(sources, func(a, b Source) int {
		return strings.Compare(a.Name, b.Name)
	})

	h := sha256.New()
	writePart := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	writePart("v2")
	writePart(ver)
	writePart(spec.SDK)
	writePart(sdkPath)
	writePart(sdkBuild)
	writePart(spec.Target)
	writePart(spec.ModuleName)
	for _, flag := range spec.CompileArgs {
		writePart(flag)
	}
	writePart("--sources--")
	for _, s := range sources {
		writePart(s.Name)
		_, _ = h.Write(s.Data)
		_, _ = h.Write([]byte{0})
	}
	key := hex.EncodeToString(h.Sum(nil))[:24]

	objectsRoot := filepath.Join(CacheRoot(), "objects")
	if err := os.MkdirAll(objectsRoot, 0o700); err != nil {
		return nil, err
	}
	entryDir := filepath.Join(objectsRoot, key)
	readyPath := filepath.Join(entryDir, "ready")

	buildResult := func() *Precompiled {
		srcPaths := make([]string, len(sources))
		objPaths := make([]string, len(sources))
		for i, s := range sources {
			srcPaths[i] = filepath.Join(entryDir, "src", s.Name)
			objPaths[i] = filepath.Join(entryDir, "obj", s.Name+".o")
		}
		return &Precompiled{
			SDK:        spec.SDK,
			SDKPath:    sdkPath,
			Partition:  partition,
			Target:     spec.Target,
			ModuleName: spec.ModuleName,
			ModCache:   modCache,
			Compile:    slices.Clone(spec.CompileArgs),
			Link:       slices.Clone(spec.LinkArgs),
			SrcPaths:   srcPaths,
			ObjPaths:   objPaths,
		}
	}

	res := buildResult()
	if entryComplete(readyPath, res.SrcPaths, res.ObjPaths) {
		return res, nil
	}

	// Fast-fail if an earlier test in this process already failed to compile
	// the exact same key, instead of serially retrying under the lock.
	sdkMu.Lock()
	if prevErr := failedPrepares[key]; prevErr != nil {
		sdkMu.Unlock()
		return nil, prevErr
	}
	sdkMu.Unlock()

	unlock, err := cachelock.Acquire(ctx, filepath.Join(objectsRoot, key+".lock"))
	if err != nil {
		return nil, fmt.Errorf("lock Swift object cache: %w", err)
	}
	defer unlock()

	if entryComplete(readyPath, res.SrcPaths, res.ObjPaths) {
		return res, nil
	}
	sdkMu.Lock()
	if prevErr := failedPrepares[key]; prevErr != nil {
		sdkMu.Unlock()
		return nil, prevErr
	}
	sdkMu.Unlock()

	// Clean up any leftover temp or stale directories for this key from a
	// previously killed process (safe because we hold the per-key lock).
	for _, pattern := range []string{key + ".tmp.*", key + ".stale.*"} {
		if matches, _ := filepath.Glob(filepath.Join(objectsRoot, pattern)); len(matches) > 0 {
			for _, m := range matches {
				_ = os.RemoveAll(m)
			}
		}
	}

	tmpDir, err := os.MkdirTemp(objectsRoot, key+".tmp.")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	srcDir := filepath.Join(tmpDir, "src")
	objDir := filepath.Join(tmpDir, "obj")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(objDir, 0o700); err != nil {
		return nil, err
	}

	ofm := make(map[string]outputMapEntry, len(sources))
	tmpSrcs := make([]string, len(sources))
	for i, s := range sources {
		sp := filepath.Join(srcDir, s.Name)
		if err := os.WriteFile(sp, s.Data, 0o600); err != nil {
			return nil, err
		}
		tmpSrcs[i] = sp
		ofm[sp] = outputMapEntry{Object: filepath.Join(objDir, s.Name+".o")}
	}
	ofmBytes, err := json.Marshal(ofm)
	if err != nil {
		return nil, err
	}
	ofmPath := filepath.Join(tmpDir, "output-file-map.json")
	if err := os.WriteFile(ofmPath, ofmBytes, 0o600); err != nil {
		return nil, err
	}

	args := []string{"--sdk", spec.SDK, "swiftc", "-parse-as-library", "-c",
		"-j", strconv.Itoa(Jobs()),
		"-module-name", spec.ModuleName,
		"-sdk", sdkPath,
		"-module-cache-path", modCache}
	if spec.Target != "" {
		args = append(args, "-target", spec.Target)
	}
	args = append(args, spec.CompileArgs...)
	args = append(args, "-output-file-map", ofmPath)
	args = append(args, tmpSrcs...)

	if out, err := xcrunCommand(ctx, args...).CombinedOutput(); err != nil {
		prepErr := fmt.Errorf("precompile Swift base %s: %w\n%s", spec.ModuleName, err, out)
		if ctx.Err() == nil {
			sdkMu.Lock()
			failedPrepares[key] = prepErr
			sdkMu.Unlock()
		}
		return nil, prepErr
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "ready"), []byte("ok\n"), 0o600); err != nil {
		return nil, err
	}
	// Move any incomplete prior entry aside before publishing the verified
	// build, then clean up the stale directory after the atomic swap.
	staleDir := filepath.Join(objectsRoot, key+".stale."+strconv.Itoa(os.Getpid())+"."+strconv.FormatInt(time.Now().UnixNano(), 36))
	movedStale := os.Rename(entryDir, staleDir) == nil
	if movedStale {
		defer os.RemoveAll(staleDir)
	}
	if err := os.Rename(tmpDir, entryDir); err != nil {
		if movedStale {
			_ = os.Rename(staleDir, entryDir)
		}
		if !entryComplete(readyPath, res.SrcPaths, res.ObjPaths) {
			return nil, err
		}
	}
	return res, nil
}

// CompileExtras compiles only extraFiles in the same Swift module as p using
// swift-frontend -c -primary-file, returning the resulting .o paths inside
// outDir. When parseAsLibrary is false, top-level code in extraFiles is allowed
// (for executable main.swift harnesses).
//
// Note: swift-frontend is invoked directly without the Swift driver, so sources
// that require driver-supplied macro plugins (such as @Observable) are not
// supported here.
func (p *Precompiled) CompileExtras(ctx context.Context, outDir string, parseAsLibrary bool, extraCompileArgs []string, extraFiles ...string) ([]string, error) {
	objs, _, err := p.CompileExtrasOutput(ctx, outDir, parseAsLibrary, extraCompileArgs, extraFiles...)
	return objs, err
}

// CompileExtrasOutput behaves like CompileExtras and also returns the combined
// compiler output (for tests that assert zero warnings on extraFiles).
func (p *Precompiled) CompileExtrasOutput(ctx context.Context, outDir string, parseAsLibrary bool, extraCompileArgs []string, extraFiles ...string) ([]string, string, error) {
	if len(extraFiles) == 0 {
		return nil, "", nil
	}
	release, err := acquireFrontendSlot(ctx)
	if err != nil {
		return nil, "", err
	}
	defer release()

	args := []string{"--sdk", p.SDK, "swift-frontend", "-c"}
	if parseAsLibrary {
		args = append(args, "-parse-as-library")
	}
	args = append(args, "-sdk", p.SDKPath, "-module-cache-path", p.ModCache, "-module-name", p.ModuleName)
	if p.Target != "" {
		args = append(args, "-target", p.Target)
	}
	args = append(args, p.Compile...)
	args = append(args, extraCompileArgs...)

	extraObjs := make([]string, len(extraFiles))
	for i, f := range extraFiles {
		args = append(args, "-primary-file", f)
		extraObjs[i] = filepath.Join(outDir, fmt.Sprintf("extra-%d-%s.o", i, filepath.Base(f)))
	}
	args = append(args, p.SrcPaths...)
	for _, o := range extraObjs {
		args = append(args, "-o", o)
	}
	out, err := xcrunCommand(ctx, args...).CombinedOutput()
	if err != nil {
		return nil, string(out), fmt.Errorf("compile Swift files: %w\n%s", err, out)
	}
	return extraObjs, string(out), nil
}

// LinkExecutable compiles extraFiles against p and links them with p's cached
// base object files into exePath.
func (p *Precompiled) LinkExecutable(ctx context.Context, workDir, exePath string, parseAsLibrary bool, extraCompileArgs []string, extraFiles ...string) error {
	extraObjs, err := p.CompileExtras(ctx, workDir, parseAsLibrary, extraCompileArgs, extraFiles...)
	if err != nil {
		return err
	}
	return p.linkObjectsToExecutable(ctx, exePath, extraObjs)
}

// LinkExecutableSplit compiles libraryFiles (with -parse-as-library) and
// mainFile (with top-level entry point) in parallel against p (bounded by the
// package-wide frontend semaphore), then links them with p's cached base
// object files into exePath.
func (p *Precompiled) LinkExecutableSplit(ctx context.Context, workDir, exePath, mainFile string, libraryFiles ...string) error {
	allExtra := make([]string, 0, len(libraryFiles)+1)
	allExtra = append(allExtra, mainFile)
	allExtra = append(allExtra, libraryFiles...)

	objs := make([]string, len(allExtra))
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error

	for i, primary := range allExtra {
		isLib := i > 0
		objPath := filepath.Join(workDir, fmt.Sprintf("split-%d-%s.o", i, filepath.Base(primary)))
		objs[i] = objPath
		wg.Add(1)
		go func(idx int, prim, outObj string, parseLib bool) {
			defer wg.Done()
			release, err := acquireFrontendSlot(ctx)
			if err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
				return
			}
			defer release()

			errMu.Lock()
			failed := firstErr != nil
			errMu.Unlock()
			if failed {
				return
			}

			args := []string{"--sdk", p.SDK, "swift-frontend", "-c"}
			if parseLib {
				args = append(args, "-parse-as-library")
			}
			args = append(args, "-sdk", p.SDKPath, "-module-cache-path", p.ModCache, "-module-name", p.ModuleName)
			if p.Target != "" {
				args = append(args, "-target", p.Target)
			}
			args = append(args, p.Compile...)
			args = append(args, "-primary-file", prim)
			for j, other := range allExtra {
				if j == idx {
					continue
				}
				if parseLib && j == 0 {
					continue // library files do not include top-level main.swift
				}
				args = append(args, other)
			}
			args = append(args, p.SrcPaths...)
			args = append(args, "-o", outObj)

			if out, err := xcrunCommand(ctx, args...).CombinedOutput(); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("compile Swift file %s: %w\n%s", filepath.Base(prim), err, out)
				}
				errMu.Unlock()
			}
		}(i, primary, objPath, isLib)
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	return p.linkObjectsToExecutable(ctx, exePath, objs)
}

func (p *Precompiled) linkObjectsToExecutable(ctx context.Context, exePath string, extraObjs []string) error {
	args := []string{"--sdk", p.SDK, "swiftc", "-sdk", p.SDKPath}
	if p.Target != "" {
		args = append(args, "-target", p.Target)
	}
	args = append(args, p.Link...)
	args = append(args, "-o", exePath)
	args = append(args, extraObjs...)
	args = append(args, p.ObjPaths...)
	if out, err := xcrunCommand(ctx, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("link Swift executable: %w\n%s", err, out)
	}
	return nil
}

// LinkLibrary compiles extraFiles against p and links them with p's cached
// base object files into a dynamic library at libPath.
func (p *Precompiled) LinkLibrary(ctx context.Context, workDir, libPath string, extraCompileArgs, extraLinkArgs []string, extraFiles ...string) error {
	extraObjs, err := p.CompileExtras(ctx, workDir, true, extraCompileArgs, extraFiles...)
	if err != nil {
		return err
	}
	args := []string{"--sdk", p.SDK, "swiftc", "-sdk", p.SDKPath, "-emit-library"}
	if p.Target != "" {
		args = append(args, "-target", p.Target)
	}
	args = append(args, p.Link...)
	args = append(args, extraLinkArgs...)
	args = append(args, "-o", libPath)
	args = append(args, extraObjs...)
	args = append(args, p.ObjPaths...)
	if out, err := xcrunCommand(ctx, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("link Swift library: %w\n%s", err, out)
	}
	return nil
}
