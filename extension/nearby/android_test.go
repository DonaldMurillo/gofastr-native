package nearby_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidNearbyPolicyJVM(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"NearbyPolicy.java", filepath.Join("testdata", "NearbyPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile NearbyPolicy.java and JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.NearbyPolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run NearbyPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidNearbyCompilesAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}
	tmp := t.TempDir()
	rendererDir := filepath.Join(tmp, "renderer")
	if err := os.MkdirAll(rendererDir, 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range entries {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(rendererDir, name)
		if err := os.WriteFile(dst, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dst)
	}
	sources = append(sources, "NearbyPolicy.java", "GofastrNearby.java")
	classes := filepath.Join(tmp, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrNearby.java against Android SDK: %v\n%s", err, output)
	}
	for _, class := range []string{"GofastrNearby", "NearbyPolicy", "NearbyPolicy$Controller", "NearbyPolicy$IdGenerator"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", class+".class")
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("expected compiled class %s: %v", class, err)
		}
	}
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			roots = append(roots, v)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	for _, root := range roots {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
		if err != nil {
			continue
		}
		bestAPI := 0
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err == nil && api >= 33 && api > bestAPI {
				candidate := filepath.Join(root, "platforms", entry.Name(), "android.jar")
				if _, err := os.Stat(candidate); err == nil {
					bestAPI = api
				}
			}
		}
		if bestAPI > 0 {
			return filepath.Join(root, "platforms", "android-"+strconv.Itoa(bestAPI), "android.jar")
		}
	}
	return ""
}
