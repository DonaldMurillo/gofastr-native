package car_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidCarTemplatePolicy(t *testing.T) {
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
	if output, err := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"CarTemplatePolicy.java", filepath.Join("testdata", "CarTemplatePolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile CarTemplatePolicy and tests: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.CarTemplatePolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run CarTemplatePolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidCarAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK android.jar unavailable")
	}
	tmp := t.TempDir()
	rendererDir := filepath.Join(tmp, "renderer")
	if err := os.MkdirAll(rendererDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Compile against only the public adapter API 2 surface (ExtensionHost and
	// Extensions) plus android.jar to prove GofastrCar uses no renderer internals.
	var sources []string
	for _, name := range []string{"ExtensionHost.java", "Extensions.java"} {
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
	sources = append(sources, "CarTemplatePolicy.java", "GofastrCar.java")

	classes := filepath.Join(tmp, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrCar against Android SDK (%s): %v\n%s", androidJar, err, output)
	}
	for _, className := range []string{"CarTemplatePolicy.class", "GofastrCar.class", "GofastrCar$CarHostBridge.class"} {
		classFile := filepath.Join(classes, "dev", "gofastr", "nativeui", className)
		if _, err := os.Stat(classFile); err != nil {
			t.Fatalf("missing compiled class %s: %v", className, err)
		}
	}
}

func findAndroidJar() string {
	var roots []string
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(key); value != "" {
			roots = append(roots, value)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		roots = append(roots, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots,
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
		var apis []int
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err == nil && api >= 24 {
				apis = append(apis, api)
			}
		}
		sort.Sort(sort.Reverse(sort.IntSlice(apis)))
		for _, api := range apis {
			jar := filepath.Join(platformsDir, "android-"+strconv.Itoa(api), "android.jar")
			if info, err := os.Stat(jar); err == nil && info.Mode().IsRegular() {
				return jar
			}
		}
	}
	return ""
}
