package javacheck

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestJavaArgsPrependsTieredStopAtLevel1(t *testing.T) {
	got := JavaArgs("-cp", "/tmp/classes", "Main", "arg1")
	want := []string{"-XX:TieredStopAtLevel=1", "-cp", "/tmp/classes", "Main", "arg1"}
	if len(got) != len(want) {
		t.Fatalf("len=%d want %d: %v", len(got), len(want), got)
	}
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
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p, "android.jar"), []byte("jar"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ANDROID_SDK_ROOT", sdk)
	t.Setenv("ANDROID_HOME", "")

	jar, api := FindAndroidJar(33)
	if api != 35 || jar != filepath.Join(sdk, "platforms", "android-35", "android.jar") {
		t.Fatalf("FindAndroidJar(33) = (%q, %d), want android-35", jar, api)
	}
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
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("classbytes"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	writeClass(rendererDir, "dev/gofastr/nativeui/ViewTree.class")
	writeClass(extraDir, "dev/gofastr/nativeui/ExtensionOnly.class")
	if err := checkDuplicateClasses(rendererDir, extraDir); err != nil {
		t.Fatalf("distinct classes reported duplicate: %v", err)
	}

	writeClass(extraDir, "dev/gofastr/nativeui/ViewTree.class")
	err := checkDuplicateClasses(rendererDir, extraDir)
	if err == nil {
		t.Fatal("expected duplicate class error, got nil")
	}
	if !strings.Contains(err.Error(), "dev.gofastr.nativeui.ViewTree") {
		t.Fatalf("unexpected duplicate error: %v", err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	if err := zip.NewWriter(jf).Close(); err != nil {
		_ = jf.Close()
		t.Fatal(err)
	}
	if err := jf.Close(); err != nil {
		t.Fatal(err)
	}

	srcV1 := fstest.MapFS{
		"ViewTree.java": {Data: []byte("package dev.gofastr.nativeui;\npublic class ViewTree { public static int v() { return 1; } }\n")},
	}
	ctx := context.Background()
	pre1, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV1)
	if err != nil {
		t.Fatalf("prepareRendererFromFS(v1): %v", err)
	}
	classPath1 := filepath.Join(pre1.ClassesDir, "dev", "gofastr", "nativeui", "ViewTree.class")
	info1, err := os.Stat(classPath1)
	if err != nil {
		t.Fatalf("missing compiled v1 class: %v", err)
	}

	// Second call with identical sources hits the warm cache without recompiling.
	pre1Again, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV1)
	if err != nil {
		t.Fatalf("prepareRendererFromFS(v1 warm): %v", err)
	}
	if pre1Again.ClassesDir != pre1.ClassesDir {
		t.Fatalf("warm cache returned %q, want %q", pre1Again.ClassesDir, pre1.ClassesDir)
	}
	info1Again, err := os.Stat(classPath1)
	if err != nil || !info1Again.ModTime().Equal(info1.ModTime()) {
		t.Fatalf("warm cache recompiled unexpectedly")
	}

	// Changing a renderer source produces a distinct cache key and directory.
	srcV2 := fstest.MapFS{
		"ViewTree.java": {Data: []byte("package dev.gofastr.nativeui;\npublic class ViewTree { public static int v() { return 2; } }\n")},
	}
	pre2, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV2)
	if err != nil {
		t.Fatalf("prepareRendererFromFS(v2): %v", err)
	}
	if pre2.ClassesDir == pre1.ClassesDir {
		t.Fatalf("modified renderer source reused cache key %q", pre1.ClassesDir)
	}

	// Changing javac version or Android API level must produce distinct cache keys.
	preVer, err := prepareRendererFromFS(ctx, javac, ver+"-other", fakeJar, 35, srcV1)
	if err != nil {
		t.Fatalf("prepareRendererFromFS(other javac version): %v", err)
	}
	if preVer.ClassesDir == pre1.ClassesDir {
		t.Fatalf("different javac version reused cache key %q", pre1.ClassesDir)
	}
	preAPI, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 34, srcV1)
	if err != nil {
		t.Fatalf("prepareRendererFromFS(other API level): %v", err)
	}
	if preAPI.ClassesDir == pre1.ClassesDir {
		t.Fatalf("different API level reused cache key %q", pre1.ClassesDir)
	}

	// Breaking a renderer source must fail even when earlier versions are cached.
	srcBroken := fstest.MapFS{
		"ViewTree.java": {Data: []byte("package dev.gofastr.nativeui;\npublic class ViewTree { BROKEN }\n")},
	}
	if _, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcBroken); err == nil {
		t.Fatal("broken renderer source unexpectedly succeeded")
	}

	// Deleting a cached .class file invalidates entryReady and forces a recompile.
	if err := os.Remove(classPath1); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareRendererFromFS(ctx, javac, ver, fakeJar, 35, srcV1); err != nil {
		t.Fatalf("prepareRendererFromFS after class removal: %v", err)
	}
	if _, err := os.Stat(classPath1); err != nil {
		t.Fatalf("expected recompiled class after removal: %v", err)
	}

	// CompileExtras against pre1 must compile non-colliding extensions cleanly
	// and catch a duplicate class name via checkDuplicateClasses.
	goodExt := filepath.Join(t.TempDir(), "ExtGood.java")
	if err := os.WriteFile(goodExt, []byte("package dev.gofastr.nativeui;\npublic class ExtGood { int x = ViewTree.v(); }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pre1.CompileExtras(ctx, t, nil, goodExt)

	dupExtDir := t.TempDir()
	dupExt := filepath.Join(dupExtDir, "ViewTree.java")
	if err := os.WriteFile(dupExt, []byte("package dev.gofastr.nativeui;\npublic class ViewTree {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dupOut := filepath.Join(t.TempDir(), "classes")
	err = pre1.compileExtras(ctx, dupOut, nil, dupExt)
	if err == nil {
		t.Fatal("compileExtras did not reject duplicate ViewTree class")
	}
	if !strings.Contains(err.Error(), "duplicate class") || !strings.Contains(err.Error(), "dev.gofastr.nativeui.ViewTree") {
		t.Fatalf("unexpected duplicate class error: %v", err)
	}
}
