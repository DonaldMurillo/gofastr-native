package watch_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestWatchCompanionPolicyJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	compile := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"WatchCompanionPolicy.java", filepath.Join("testdata", "WatchCompanionPolicyTest.java"),
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile WatchCompanionPolicy and JVM tests: %v\n%s", err, output)
	}
	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.WatchCompanionPolicyTest")
	output, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run WatchCompanionPolicyTest: %v\n%s", err, output)
	}
	t.Log(strings.TrimSpace(string(output)))
}

func TestAndroidWatchAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	pre := javacheck.RequireRenderer(t.Context(), t, 26)
	classes := pre.CompileExtras(t.Context(), t, nil, "WatchCompanionPolicy.java", "GofastrWatch.java")
	for _, className := range []string{"GofastrWatch", "WatchCompanionPolicy"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", className+".class")
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("expected compiled class %s: %v", className, err)
		}
	}
	t.Logf("compiled GofastrWatch.java and WatchCompanionPolicy.java against android-%d", pre.API)
}

func TestAndroidWatchAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	dir := t.TempDir()
	fixture, err := os.ReadFile(filepath.Join("testdata", "android-stubs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	classes := filepath.Join(dir, "classes")
	sources := []string{"WatchCompanionPolicy.java", "GofastrWatch.java", filepath.Join("testdata", "WatchAdapterTest.java")}
	for _, stub := range strings.Split(string(fixture), "--- ")[1:] {
		name, source, _ := strings.Cut(stub, "\n")
		path := filepath.Join(dir, strings.TrimSpace(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, path)
	}
	extensions, err := renderandroid.Sources.ReadFile("Extensions.java")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Extensions.java")
	if err := os.WriteFile(path, extensions, 0o600); err != nil {
		t.Fatal(err)
	}
	sources = append(sources, path)
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, sources...)
	if out, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile watch adapter fixture: %v\n%s", err, out)
	}
	for _, scenario := range []string{"stale-send", "owner-loss", "non-watch-association"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			if out, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.WatchAdapterTest", scenario)...).CombinedOutput(); err != nil {
				t.Fatalf("run watch adapter fixture: %v\n%s", err, out)
			}
		})
	}
}
