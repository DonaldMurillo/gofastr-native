package camera_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidCameraControlState(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"CameraControlState.java", filepath.Join("testdata", "CameraControlStateTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile camera control state and fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.CameraControlStateTest")...).CombinedOutput()
	if err != nil {
		t.Fatalf("run camera control state fixture: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidCameraAdapter(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	stubs, err := os.ReadFile(filepath.Join("testdata", "android-stubs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", classes,
		"GofastrCamera.java", "CameraControlState.java", filepath.Join("testdata", "CameraAdapterTest.java")}
	for _, stub := range strings.Split(strings.ReplaceAll(string(stubs), "\r\n", "\n"), "\n--- ")[1:] {
		name, source, ok := strings.Cut(stub, "\n")
		if !ok {
			t.Fatalf("missing source for %q", name)
		}
		file := filepath.Join(classes, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, file)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile camera adapter and platform doubles: %v\n%s", err, output)
	}
	for _, scenario := range []string{
		"pending-success", "pending-error", "stale-success", "stale-device-error", "stale-session-error",
		"stale-controls", "missing-front", "missing-back", "exact-back", "focus-lock", "fixed-focus",
		"focus-start-failed", "focus-start-aborted", "focus-start-rejected", "stale-focus-mode", "stale-focus-open",
		"crop-focus", "zoom-ratio-focus",
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.CameraAdapterTest", scenario)...).CombinedOutput()
			if err != nil {
				t.Fatalf("run camera adapter fixture: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidCameraCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}

	dir := t.TempDir()
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}

	// Compile unmodified GofastrCamera.java and CameraControlState.java against
	// the real Android SDK and the bundled Extensions / ExtensionHost contracts.
	var sources []string
	for _, hostFile := range []string{"Extensions.java", "ExtensionHost.java"} {
		content, err := renderandroid.Sources.ReadFile(hostFile)
		if err != nil {
			t.Fatalf("read bundled %s: %v", hostFile, err)
		}
		target := filepath.Join(dir, hostFile)
		if err := os.WriteFile(target, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, target)
	}
	sources = append(sources, "CameraControlState.java", "GofastrCamera.java")

	args := append([]string{
		"--release", "11",
		"-encoding", "UTF-8",
		"-Xlint:all,-serial",
		"-classpath", androidJar,
		"-d", classes,
	}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android camera adapter against SDK (%s): %v\n%s", androidJar, err, output)
	}

	for _, classFile := range []string{
		"GofastrCamera.class",
		"GofastrCamera$Api30.class",
		"GofastrCamera$CameraView.class",
		"CameraControlState.class",
	} {
		if _, err := os.Stat(filepath.Join(classes, "dev", "gofastr", "nativeui", classFile)); err != nil {
			t.Fatalf("expected compiled class %s missing: %v", classFile, err)
		}
	}
}

func findAndroidJar() string {
	var roots []string
	for _, key := range []string{"ANDROID_SDK_ROOT", "ANDROID_HOME"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots,
			filepath.Join(home, "Android", "Sdk"),
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "AppData", "Local", "Android", "Sdk"),
		)
	}
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		type candidate struct {
			api int
			jar string
		}
		var found []candidate
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < 30 {
				continue
			}
			jar := filepath.Join(platformsDir, entry.Name(), "android.jar")
			if _, err := os.Stat(jar); err == nil {
				found = append(found, candidate{api: api, jar: jar})
			}
		}
		if len(found) > 0 {
			sort.Slice(found, func(i, j int) bool { return found[i].api > found[j].api })
			return found[0].jar
		}
	}
	return ""
}
