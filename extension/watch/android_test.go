package watch_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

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
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}

	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	if err := os.MkdirAll(rendererDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rendererFiles, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range rendererFiles {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(rendererDir, name)
		if err := os.WriteFile(target, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, target)
	}
	sources = append(sources, "WatchCompanionPolicy.java", "GofastrWatch.java")

	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against %s failed: %v\n%s", androidJar, err, output)
	}
	for _, className := range []string{"GofastrWatch", "WatchCompanionPolicy"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", className+".class")
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("expected compiled class %s: %v", className, err)
		}
	}
	t.Logf("compiled GofastrWatch.java and WatchCompanionPolicy.java against %s", filepath.Base(filepath.Dir(androidJar)))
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
			if out, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.WatchAdapterTest", scenario).CombinedOutput(); err != nil {
				t.Fatalf("run watch adapter fixture: %v\n%s", err, out)
			}
		})
	}
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			roots = append(roots, value)
		}
	}
	for _, root := range roots {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
		if err != nil {
			continue
		}
		type platform struct {
			api int
			jar string
		}
		var found []platform
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < 26 {
				continue
			}
			jar := filepath.Join(root, "platforms", entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				found = append(found, platform{api: api, jar: jar})
			}
		}
		sort.Slice(found, func(i, j int) bool { return found[i].api > found[j].api })
		if len(found) > 0 {
			return found[0].jar
		}
	}
	return ""
}
