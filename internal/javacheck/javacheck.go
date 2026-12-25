// Package javacheck caches precompiled render/android class files across test
// invocations so Android extension and CLI SDK-compile tests compile the shared
// renderer once per JDK version, Android SDK API level, and source content hash
// instead of recompiling all render/android/*.java files in every package.
package javacheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

const (
	// CacheDirEnv points at the shared directory holding content-addressed
	// precompiled render/android class files.
	CacheDirEnv = "GOFASTR_JAVA_CACHE"

	defaultPrepareTimeout = 5 * time.Minute
	commandWaitDelay      = 5 * time.Second
)

var (
	javacOnce sync.Once
	javacPath string
	javacVer  string
	javacErr  error

	javaOnce sync.Once
	javaPath string
	javaErr  error

	failMu         sync.Mutex
	failedPrepares = map[string]error{}
)

// CacheRoot returns the shared Java compile cache root directory.
func CacheRoot() string {
	if dir := strings.TrimSpace(os.Getenv(CacheDirEnv)); dir != "" {
		return dir
	}
	if base, err := os.UserCacheDir(); err == nil && base != "" {
		return filepath.Join(base, "gofastr-java-cache")
	}
	return filepath.Join(os.TempDir(), "gofastr-java-cache")
}

// LookJavac returns the javac executable path and version string.
func LookJavac() (string, string, error) {
	javacOnce.Do(func() {
		p, err := exec.LookPath("javac")
		if err != nil {
			javacErr = err
			return
		}
		out, err := exec.Command(p, "-version").CombinedOutput()
		if err != nil {
			javacErr = fmt.Errorf("javac -version: %w", err)
			return
		}
		javacPath = p
		javacVer = strings.TrimSpace(string(out))
	})
	return javacPath, javacVer, javacErr
}

// LookJava returns the java executable path.
func LookJava() (string, error) {
	javaOnce.Do(func() {
		p, err := exec.LookPath("java")
		if err != nil {
			javaErr = err
			return
		}
		javaPath = p
	})
	return javaPath, javaErr
}

// JavaArgs prepends flags suited for short-lived JVM test runs so HotSpot
// skips C2 background JIT compilation overhead.
func JavaArgs(args ...string) []string {
	out := make([]string, 0, len(args)+1)
	out = append(out, "-XX:TieredStopAtLevel=1")
	out = append(out, args...)
	return out
}

// FindAndroidJar locates the highest installed Android SDK platform android.jar
// with API level >= minAPI.
func FindAndroidJar(minAPI int) (string, int) {
	var roots []string
	for _, env := range []string{"ANDROID_SDK_ROOT", "ANDROID_HOME"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			roots = append(roots, value)
		}
	}
	if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
			filepath.Join(home, "AppData", "Local", "Android", "Sdk"),
		)
	}
	bestJar, bestAPI := "", 0
	for _, root := range roots {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < minAPI || api <= bestAPI {
				continue
			}
			jar := filepath.Join(root, "platforms", entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				bestJar, bestAPI = jar, api
			}
		}
	}
	return bestJar, bestAPI
}

// PrecompiledRenderer holds a cached compilation of render/android/*.java
// against a specific Android SDK platform jar.
type PrecompiledRenderer struct {
	Javac      string
	AndroidJar string
	API        int
	ClassesDir string
}

// Classpath returns ClassesDir followed by AndroidJar joined with os.PathListSeparator.
func (p *PrecompiledRenderer) Classpath() string {
	return p.ClassesDir + string(os.PathListSeparator) + p.AndroidJar
}

// CompileExtras compiles extraSources against the precompiled renderer classes
// and Android SDK jar, returning the output classes directory.
func (p *PrecompiledRenderer) CompileExtras(ctx context.Context, t *testing.T, extraJavacArgs []string, extraSources ...string) string {
	t.Helper()
	classes := filepath.Join(t.TempDir(), "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := []string{"--release", "11", "-encoding", "UTF-8"}
	args = append(args, extraJavacArgs...)
	args = append(args, "-classpath", p.Classpath(), "-d", classes)
	args = append(args, extraSources...)
	cmd := exec.CommandContext(ctx, p.Javac, args...)
	cmd.WaitDelay = commandWaitDelay
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("javac against android-%d failed: %v\n%s", p.API, err, output)
	}
	return classes
}

// RequireRenderer ensures javac and an Android SDK platform >= minAPI are
// available (skipping the test if either is missing) and returns the cached
// precompiled render/android classes.
func RequireRenderer(ctx context.Context, t *testing.T, minAPI int) *PrecompiledRenderer {
	t.Helper()
	javac, ver, err := LookJavac()
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar, api := FindAndroidJar(minAPI)
	if androidJar == "" {
		if minAPI > 0 {
			t.Skipf("Android SDK platform API %d+ unavailable", minAPI)
		}
		t.Skip("Android SDK platform android.jar unavailable")
	}
	pre, err := prepareRenderer(ctx, javac, ver, androidJar, api)
	if err != nil {
		t.Fatalf("precompile render/android against android-%d: %v", api, err)
	}
	return pre
}

func prepareRenderer(ctx context.Context, javac, ver, androidJar string, api int) (*PrecompiledRenderer, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultPrepareTimeout)
		defer cancel()
	}
	jarInfo, err := os.Stat(androidJar)
	if err != nil {
		return nil, fmt.Errorf("stat %s: %w", androidJar, err)
	}
	names, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		return nil, fmt.Errorf("list render/android sources: %w", err)
	}
	slices.Sort(names)

	type srcFile struct {
		name string
		data []byte
	}
	files := make([]srcFile, 0, len(names))
	h := sha256.New()
	writePart := func(s string) {
		_, _ = h.Write([]byte(s))
		_, _ = h.Write([]byte{0})
	}
	writePart("v1")
	writePart(ver)
	writePart(strconv.Itoa(api))
	writePart(strconv.FormatInt(jarInfo.Size(), 10))
	for _, name := range names {
		data, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("read render/android/%s: %w", name, err)
		}
		files = append(files, srcFile{name: name, data: data})
		writePart(name)
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}
	key := hex.EncodeToString(h.Sum(nil))[:24]

	root := filepath.Join(CacheRoot(), "renderer")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	entryDir := filepath.Join(root, key)
	classesDir := filepath.Join(entryDir, "classes")
	readyPath := filepath.Join(entryDir, "ready")

	entryReady := func() bool {
		info, err := os.Stat(readyPath)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		cinfo, err := os.Stat(classesDir)
		return err == nil && cinfo.IsDir()
	}
	result := func() *PrecompiledRenderer {
		return &PrecompiledRenderer{
			Javac:      javac,
			AndroidJar: androidJar,
			API:        api,
			ClassesDir: classesDir,
		}
	}

	if entryReady() {
		return result(), nil
	}

	failMu.Lock()
	if prev := failedPrepares[key]; prev != nil {
		failMu.Unlock()
		return nil, prev
	}
	failMu.Unlock()

	unlock, err := lockFile(ctx, filepath.Join(root, key+".lock"))
	if err != nil {
		return nil, fmt.Errorf("lock Java compile cache: %w", err)
	}
	defer unlock()

	if entryReady() {
		return result(), nil
	}

	failMu.Lock()
	if prev := failedPrepares[key]; prev != nil {
		failMu.Unlock()
		return nil, prev
	}
	failMu.Unlock()

	tmpDir, err := os.MkdirTemp(root, key+".tmp.*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	srcDir := filepath.Join(tmpDir, "src")
	tmpClasses := filepath.Join(tmpDir, "classes")
	if err := os.MkdirAll(srcDir, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(tmpClasses, 0o700); err != nil {
		return nil, err
	}

	srcPaths := make([]string, 0, len(files))
	for _, f := range files {
		dst := filepath.Join(srcDir, f.name)
		if err := os.WriteFile(dst, f.data, 0o600); err != nil {
			return nil, err
		}
		srcPaths = append(srcPaths, dst)
	}

	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath", androidJar, "-d", tmpClasses}, srcPaths...)
	cmd := exec.CommandContext(ctx, javac, args...)
	cmd.WaitDelay = commandWaitDelay
	if output, err := cmd.CombinedOutput(); err != nil {
		compileErr := fmt.Errorf("javac: %w\n%s", err, output)
		failMu.Lock()
		failedPrepares[key] = compileErr
		failMu.Unlock()
		return nil, compileErr
	}
	// Remove materialized sources before publishing so the cached entry holds
	// only compiled .class files and the ready sentinel.
	_ = os.RemoveAll(srcDir)
	if err := os.WriteFile(filepath.Join(tmpDir, "ready"), []byte("ok\n"), 0o600); err != nil {
		return nil, err
	}
	_ = os.RemoveAll(entryDir)
	if err := os.Rename(tmpDir, entryDir); err != nil {
		if entryReady() {
			return result(), nil
		}
		return nil, err
	}
	return result(), nil
}
