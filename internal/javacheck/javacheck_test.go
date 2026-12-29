package javacheck

import (
	"archive/zip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/internal/cachelock"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestJavaArgsPrependsTieredStopAtLevel1(t *testing.T) {
	got := JavaArgs("-cp", "/tmp/classes", "Main", "arg1")
	want := []string{"-XX:TieredStopAtLevel=1", "-cp", "/tmp/classes", "Main", "arg1"}
	mustErrIf(t, len(got) != len(want), "len=%d want %d: %v", len(got), len(want), got)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got[%d]=%q want %q", i, got[i], want[i])
		}
	}
}

func TestFindAndroidJarPicksHighestAPIAtOrAboveMinimum(t *testing.T) {
	sdk := t.TempDir()
	for _, dir := range []string{"android-31", "android-34", "android-35"} {
		p := filepath.Join(sdk, "platforms", dir)
		mustErr(t, os.MkdirAll(p, 0o700))
		mustErr(t, os.WriteFile(filepath.Join(p, "android.jar"), []byte("jar"), 0o600))
	}
	t.Setenv("ANDROID_SDK_ROOT", sdk)
	t.Setenv("ANDROID_HOME", "")
	jar, api := FindAndroidJar(33)
	mustErrIf(t, api != 35 || jar != filepath.Join(sdk, "platforms", "android-35", "android.jar"), "FindAndroidJar(33) = (%q, %d), want android-35", jar, api)
	if jar, api := FindAndroidJar(36); jar != "" || api != 0 {
		t.Fatalf("FindAndroidJar(36) = (%q, %d), want empty", jar, api)
	}
}

func TestCacheRootUsesEnvOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(CacheDirEnv, dir)
	if got := CacheRoot(); got != dir {
		t.Fatalf("CacheRoot() = %q, want %q", got, dir)
	}
}

func TestCheckDuplicateClassesDetectsRendererCollision(t *testing.T) {
	rendererDir := t.TempDir()
	extraDir := t.TempDir()
	writeClass := func(root, rel string) {
		t.Helper()
		full := filepath.Join(root, filepath.FromSlash(rel))
		mustErr(t, os.MkdirAll(filepath.Dir(full), 0o700))
		mustErr(t, os.WriteFile(full, []byte("classbytes"), 0o600))
	}
	writeClass(rendererDir, "dev/gofastr/nativeui/ViewTree.class")
	writeClass(extraDir, "dev/gofastr/nativeui/ExtensionOnly.class")
	mustErrf(t, checkDuplicateClasses(rendererDir, extraDir), "distinct classes reported duplicate")
	writeClass(extraDir, "dev/gofastr/nativeui/ViewTree.class")
	err := checkDuplicateClasses(rendererDir, extraDir)
	mustErrIf(t, err == nil, "expected duplicate class error, got nil")
	mustErrIf(t, !strings.Contains(err.Error(), "dev.gofastr.nativeui.ViewTree"), "unexpected duplicate error: %v", err)
}

func TestPrepareRendererCacheKeyCoversSourcesAndInvalidates(t *testing.T) {
	javac, ver, err := LookJavac()
	if err != nil {
		t.Skip("JDK unavailable")
	}
	cacheRoot := t.TempDir()
	t.Setenv(CacheDirEnv, cacheRoot)
	fakeJar := filepath.Join(t.TempDir(), "android.jar")
	jf, err := os.Create(fakeJar)
	mustErr(t, err)
	if err := zip.NewWriter(jf).Close(); err != nil {
		_ = jf.Close()
		t.Fatal(err)
	}
	mustErr(t, jf.Close())
	srcV1 := fstest.MapFS{"ViewTree.java": {Data: []byte("package dev.gofastr.nativeui;\npublic class ViewTree { public static int v() { return 1; } }\n")}}
	ctx := context.Background()
	pre1, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV1)
	mustErrf(t, err, "prepareRendererFromFS(v1)")
	classPath1 := filepath.Join(pre1.ClassesDir, "dev", "gofastr", "nativeui", "ViewTree.class")
	info1, err := os.Stat(classPath1)
	mustErrf(t, err, "missing compiled v1 class")
	pre1Again, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV1)
	mustErrf(t, err, "prepareRendererFromFS(v1 warm)")
	mustErrIf(t, pre1Again.ClassesDir != pre1.ClassesDir, "warm cache returned %q, want %q", pre1Again.ClassesDir, pre1.ClassesDir)
	info1Again, err := os.Stat(classPath1)
	mustErrIf(t, err != nil || !info1Again.ModTime().Equal(info1.ModTime()), "warm cache recompiled unexpectedly")
	srcV2 := fstest.MapFS{"ViewTree.java": {Data: []byte("package dev.gofastr.nativeui;\npublic class ViewTree { public static int v() { return 2; } }\n")}}
	pre2, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV2)
	mustErrf(t, err, "prepareRendererFromFS(v2)")
	mustErrIf(t, pre2.ClassesDir == pre1.ClassesDir, "modified renderer source reused cache key %q", pre1.ClassesDir)
	preVer, err := prepareRendererFromFS(ctx, javac, ver+"-other", fakeJar, 35, srcV1)
	mustErrf(t, err, "prepareRendererFromFS(other javac version)")
	mustErrIf(t, preVer.ClassesDir == pre1.ClassesDir, "different javac version reused cache key %q", pre1.ClassesDir)
	preAPI, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 34, srcV1)
	mustErrf(t, err, "prepareRendererFromFS(other API level)")
	mustErrIf(t, preAPI.ClassesDir == pre1.ClassesDir, "different API level reused cache key %q", pre1.ClassesDir)
	srcBroken := fstest.MapFS{"ViewTree.java": {Data: []byte("package dev.gofastr.nativeui;\npublic class ViewTree { BROKEN }\n")}}
	if _, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcBroken); err == nil {
		t.Fatal("broken renderer source unexpectedly succeeded")
	}
	mustErr(t, os.Remove(classPath1))
	if _, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV1); err != nil {
		t.Fatalf("prepareRendererFromFS after class removal: %v", err)
	}
	if _, err := os.Stat(classPath1); err != nil {
		t.Fatalf("expected recompiled class after removal: %v", err)
	}
	goodExt := filepath.Join(t.TempDir(), "ExtGood.java")
	mustErr(t, os.WriteFile(goodExt, []byte("package dev.gofastr.nativeui;\npublic class ExtGood { int x = ViewTree.v(); }\n"), 0o600))
	pre1.CompileExtras(ctx, t, nil, goodExt)
	dupExtDir := t.TempDir()
	dupExt := filepath.Join(dupExtDir, "ViewTree.java")
	mustErr(t, os.WriteFile(dupExt, []byte("package dev.gofastr.nativeui;\npublic class ViewTree {}\n"), 0o600))
	dupOut := filepath.Join(t.TempDir(), "classes")
	err = pre1.compileExtras(ctx, dupOut, nil, dupExt)
	mustErrIf(t, err == nil, "compileExtras did not reject duplicate ViewTree class")
	mustErrIf(t, !strings.Contains(err.Error(), "duplicate class") || !strings.Contains(err.Error(), "dev.gofastr.nativeui.ViewTree"), "unexpected duplicate class error: %v", err)
}

func TestCompilerCacheExclusion(t *testing.T) {
	switch runtime.GOOS {
	case "linux", "darwin", "windows", "freebsd", "netbsd", "openbsd", "dragonfly":
	default:
		t.Skip("no file locking on this platform")
	}
	path := filepath.Join(t.TempDir(), "entry.lock")
	release, err := cachelock.Acquire(t.Context(), path)
	mustErr(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	second, err := cachelock.Acquire(ctx, path)
	release()
	if second != nil {
		second()
		t.Fatal("acquired a locked cache entry")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	release, err = cachelock.Acquire(t.Context(), path)
	mustErr(t, err)
	release()
}
