package javacheck

import (
	"os"
	"path/filepath"
	"testing"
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
