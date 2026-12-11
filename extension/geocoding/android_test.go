package geocoding_test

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

func TestAndroidGeocodingPolicy(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"GeocodingPolicy.java", filepath.Join("testdata", "GeocodingPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile geocoding policy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.GeocodingPolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run geocoding policy tests: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidGeocodingCompilesAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar, api := findAndroidJar(33)
	if androidJar == "" {
		t.Skip("Android SDK platform API 33+ unavailable")
	}
	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	if err := os.MkdirAll(rendererDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rendererNames, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range rendererNames {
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
	sources = append(sources, "GeocodingPolicy.java", "GofastrGeocoding.java")
	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against android-%d failed: %v\n%s", api, err, output)
	}
	t.Logf("compiled GofastrGeocoding.java and GeocodingPolicy.java against android-%d", api)
}

func findAndroidJar(minAPI int) (string, int) {
	var roots []string
	for _, env := range []string{"ANDROID_SDK_ROOT", "ANDROID_HOME"} {
		if value := strings.TrimSpace(os.Getenv(env)); value != "" {
			roots = append(roots, value)
		}
	}
	bestJar, bestAPI := "", 0
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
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
			jar := filepath.Join(platformsDir, entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				bestJar, bestAPI = jar, api
			}
		}
	}
	return bestJar, bestAPI
}
