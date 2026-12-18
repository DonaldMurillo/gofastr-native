package health_test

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

func TestAndroidHealthConnectPolicyJVM(t *testing.T) {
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
	compile := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"HealthConnectPolicy.java", filepath.Join("testdata", "HealthConnectPolicyTest.java"),
	)
	if output, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile HealthConnectPolicy and fixture: %v\n%s", err, output)
	}
	run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.HealthConnectPolicyTest")
	output, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run HealthConnectPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
	for _, name := range []string{"write-pause", "sample-window", "weight-write", "heart-rate-write"} {
		t.Run(name, func(t *testing.T) {
			run := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.HealthConnectPolicyTest", name)
			if output, err := run.CombinedOutput(); err != nil {
				t.Fatalf("run HealthConnectPolicyTest: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidHealthConnectRecordMappingsJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	source, err := os.ReadFile("GofastrHealth.java")
	if err != nil {
		t.Fatal(err)
	}
	const first = "private static HealthConnectManager manager("
	_, methods, found := strings.Cut(string(source), first)
	if !found {
		t.Fatal("Health Connect read dispatch methods missing")
	}
	methods, _, found = strings.Cut(methods, "static void writeRecord(")
	if !found {
		t.Fatal("Health Connect record conversion method boundary missing")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "HealthConnectRecordMappingsTest.java"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "HealthConnectRecordMappingsTest.java")
	program := strings.Replace(string(fixture), "/* adapter methods */", first+methods, 1)
	if err := os.WriteFile(path, []byte(program), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", dir, "HealthConnectPolicy.java", path).CombinedOutput(); err != nil {
		t.Fatalf("compile Health Connect record mappings: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.HealthConnectRecordMappingsTest").CombinedOutput(); err != nil {
		t.Fatalf("run Health Connect record mappings: %v\n%s", err, output)
	}
	for _, name := range []string{"later-page", "end-of-results", "page-limit", "continuation-error"} {
		t.Run(name, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.HealthConnectRecordMappingsTest", name).CombinedOutput(); err != nil {
				t.Fatalf("run Health Connect read dispatch: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidHealthConnectCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar, api := findAndroidJarMinAPI(34)
	if androidJar == "" {
		t.Skip("Android SDK platform API 34+ unavailable")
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
	sources := make([]string, 0, len(rendererFiles)+2)
	for _, name := range rendererFiles {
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
	sources = append(sources, "HealthConnectPolicy.java", "GofastrHealth.java")

	classes := filepath.Join(dir, "classes")
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrHealth against Android SDK API %d: %v\n%s", api, err, output)
	}
	t.Logf("GofastrHealth.java + HealthConnectPolicy.java compiled against Android SDK API %d", api)
}

func findAndroidJarMinAPI(minAPI int) (string, int) {
	var roots []string
	for _, env := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(env); v != "" {
			roots = append(roots, v)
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
	bestAPI := 0
	bestJar := ""
	for _, root := range roots {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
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
			jar := filepath.Join(root, "platforms", entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				bestAPI = api
				bestJar = jar
			}
		}
	}
	return bestJar, bestAPI
}
