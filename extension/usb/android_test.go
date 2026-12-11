package usb_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidUSBPolicyJVM(t *testing.T) {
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
		"USBPolicy.java", filepath.Join("testdata", "USBPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile USBPolicy and JVM fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.nativeui.USBPolicyTest").CombinedOutput()
	if err != nil {
		t.Fatalf("run USBPolicyTest: %v\n%s", err, output)
	}
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidUSBCompileAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform API 33+ android.jar unavailable")
	}
	source, err := os.ReadFile("GofastrUSB.java")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(source), "getSerialNumber") {
		t.Fatal("GofastrUSB.java must never call UsbDevice.getSerialNumber()")
	}
	if strings.Contains(string(source), "GofastrActivity") {
		t.Fatal("GofastrUSB.java must use ExtensionHost (adapter API 2), not GofastrActivity")
	}

	dir := t.TempDir()
	rendererDir := filepath.Join(dir, "renderer")
	if err := os.MkdirAll(rendererDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, name := range []string{"ExtensionHost.java", "Extensions.java"} {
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
	sources = append(sources, "USBPolicy.java", "GofastrUSB.java")

	classes := filepath.Join(dir, "classes")
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile GofastrUSB.java and USBPolicy.java against Android SDK: %v\n%s", err, output)
	}
	for _, classFile := range []string{"GofastrUSB.class", "USBPolicy.class"} {
		if _, err := os.Stat(filepath.Join(classes, "dev", "gofastr", "nativeui", classFile)); err != nil {
			t.Fatalf("missing compiled class %s: %v", classFile, err)
		}
	}
}

func findAndroidJar() string {
	var candidates []string
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if v := os.Getenv(key); v != "" {
			candidates = append(candidates, v)
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "Android", "Sdk"))
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidates = append(candidates,
			filepath.Join(home, "Library", "Android", "sdk"),
			filepath.Join(home, "Android", "Sdk"),
		)
	}
	bestAPI := 0
	bestJar := ""
	for _, root := range candidates {
		entries, err := os.ReadDir(filepath.Join(root, "platforms"))
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < 33 || api <= bestAPI {
				continue
			}
			jar := filepath.Join(root, "platforms", entry.Name(), "android.jar")
			if info, err := os.Stat(jar); err == nil && !info.IsDir() {
				bestAPI = api
				bestJar = jar
			}
		}
	}
	return bestJar
}
