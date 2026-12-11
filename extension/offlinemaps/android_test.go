package offlinemaps_test

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/offlinemaps"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidOfflineMapsPolicyJVM(t *testing.T) {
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
		"OfflineMapsPolicy.java",
		filepath.Join("testdata", "OfflineMapsPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile OfflineMapsPolicy.java and JVM fixture: %v\n%s", err, output)
	}

	vectors := []struct {
		bounds offlinemaps.Bounds
		minZ   int
		maxZ   int
	}{
		{offlinemaps.Bounds{South: -85.0511, West: -180, North: 85.0511, East: 180}, 0, 0},
		{offlinemaps.Bounds{South: -85.0511, West: -180, North: 85.0511, East: 180}, 0, 3},
		{offlinemaps.Bounds{South: 37.75, West: -122.45, North: 37.80, East: -122.40}, 10, 12},
		{offlinemaps.Bounds{South: 37.7793, West: -122.4193, North: 37.7793, East: -122.4193}, 0, 18},
		{offlinemaps.Bounds{South: -33.90, West: 151.15, North: -33.80, East: 151.25}, 9, 13},
		{offlinemaps.Bounds{South: 0.001, West: -180, North: 85.0511, East: 180}, 5, 5},
	}

	args := []string{"-cp", classes, "dev.gofastr.nativeui.OfflineMapsPolicyTest", t.TempDir()}
	for _, v := range vectors {
		count, err := offlinemaps.TileCount(v.bounds, v.minZ, v.maxZ)
		if err != nil {
			t.Fatalf("Go TileCount(%+v, %d, %d): %v", v.bounds, v.minZ, v.maxZ, err)
		}
		args = append(args, fmt.Sprintf("%.6f,%.6f,%.6f,%.6f,%d,%d,%d",
			v.bounds.South, v.bounds.West, v.bounds.North, v.bounds.East, v.minZ, v.maxZ, count))
	}

	output, err := exec.Command(java, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("run OfflineMapsPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidOfflineMapsCompileAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}

	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	if err := os.MkdirAll(rendererDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rendererFiles, err := fs.Glob(renderandroid.Sources, "*.java")
	if err != nil {
		t.Fatal(err)
	}
	sources := make([]string, 0, len(rendererFiles)+2)
	for _, name := range rendererFiles {
		content, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(rendererDir, name)
		if err := os.WriteFile(dest, content, 0o600); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, dest)
	}
	sources = append(sources, "OfflineMapsPolicy.java", "GofastrOfflineMaps.java")

	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	args := append([]string{
		"--release", "11",
		"-encoding", "UTF-8",
		"-classpath", androidJar,
		"-d", classes,
	}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against %s failed: %v\n%s", filepath.Base(filepath.Dir(androidJar)), err, output)
	}
}

func findAndroidJar() string {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(env); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
			filepath.Join(os.Getenv("LOCALAPPDATA"), "Android", "Sdk"),
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
		)
	}
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		bestAPI := 0
		bestJar := ""
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			suffix, ok := strings.CutPrefix(entry.Name(), "android-")
			if !ok {
				continue
			}
			api, err := strconv.Atoi(suffix)
			if err != nil || api < 24 {
				continue
			}
			candidate := filepath.Join(platformsDir, entry.Name(), "android.jar")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && api > bestAPI {
				bestAPI = api
				bestJar = candidate
			}
		}
		if bestJar != "" {
			return bestJar
		}
	}
	return ""
}
