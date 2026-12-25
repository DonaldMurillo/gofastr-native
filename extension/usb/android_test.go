package usb_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidUSBAdapterJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK java unavailable")
	}
	read := func(name string) string {
		t.Helper()
		data, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(data), "\r\n", "\n")
	}
	section := func(source, start, end string) string {
		t.Helper()
		_, rest, ok := strings.Cut(source, start)
		if !ok {
			t.Fatalf("missing Java section start %q", start)
		}
		body, _, ok := strings.Cut(rest, end)
		if !ok {
			t.Fatalf("missing Java section end %q", end)
		}
		return start + body
	}
	services, activity := read("Services.java"), read("GofastrActivity.java")
	dispatch := section(services, `else if(request.has("extension")) {`, `else if(request.has("scan"))`)
	deferred := section(activity, "private void applyDeferred(Frame frame)", "    private void apply(Frame f,")
	admission := section(activity, "boolean admittedAction =", "\n")
	fixture, err := os.ReadFile(filepath.Join("testdata", "USBAdapterTest.java"))
	if err != nil {
		t.Fatal(err)
	}
	fixtureSource := strings.NewReplacer(
		"// Extension service dispatch", "if (false) {} "+dispatch,
		"// Deferred activity dispatch", deferred,
		"// Activity action admission", admission,
	).Replace(string(fixture))
	// Resolve Android and JSON imports to the fixture classes while compiling
	// the real adapter, host interface, factory registry and policy together.
	platformImports := regexp.MustCompile(`(?m)^import (android\.|org\.json\.).*;\r?\n`)
	adapter, err := os.ReadFile("GofastrUSB.java")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir, "USBPolicy.java"}
	for _, source := range []struct{ name, content string }{
		{"GofastrUSB.java", string(adapter)},
		{"ExtensionHost.java", read("ExtensionHost.java")},
		{"Extensions.java", read("Extensions.java")},
		{"USBAdapterTest.java", fixtureSource},
	} {
		path := filepath.Join(dir, source.name)
		if err := os.WriteFile(path, []byte(platformImports.ReplaceAllString(source.content, "")), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile USB adapter fixture: %v\n%s", err, output)
	}
	for _, name := range []string{"stalePermission", "deviceExtra", "verifiedGrant", "receiverProtection", "pendingIntentCleanup", "detachRebind", "grantWaitsForOwner", "pauseDuringOpen", "staleAdmission", "staleAdmissionWithGrant"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if output, err := exec.Command(java, javacheck.JavaArgs("-cp", dir, "dev.gofastr.nativeui.USBAdapterTest", name)...).CombinedOutput(); err != nil {
				t.Fatalf("USB adapter fixture: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidUSBPolicyJVM(t *testing.T) {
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
	if output, err := exec.Command(javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"USBPolicy.java", filepath.Join("testdata", "USBPolicyTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile USBPolicy and JVM fixture: %v\n%s", err, output)
	}
	for _, name := range []string{"policy", "pauseClosesSessions", "grantWaitsForResume", "cancelledWorker"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			args := javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.USBPolicyTest")
			if name != "policy" {
				args = append(args, name)
			}
			if output, err := exec.Command(java, args...).CombinedOutput(); err != nil {
				t.Fatalf("run USBPolicyTest: %v\n%s", err, output)
			}
		})
	}
}

func TestAndroidUSBCompileAgainstSDK(t *testing.T) {
	t.Parallel()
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
