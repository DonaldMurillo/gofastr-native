package android

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestWebViewServicesWithControlledAndroid(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil || exec.Command(javac, "-version").Run() != nil {
		t.Skip("working javac unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	dir := t.TempDir()
	args := []string{"--release", "11", "-d", dir, filepath.Join("testdata", "SnapshotChecks.java")}
	write := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	for _, name := range []string{
		"WebViewServices.java",
		"AppSettings.java",
		"Browser.java",
		"ClipboardAccess.java",
		"DeviceInfo.java",
		"DeviceLocale.java",
		"JSON.java",
		"NetworkStatus.java",
		"ReminderReceiver.java",
		"Reminders.java",
		"ThermalStatus.java",
		"WebLinks.java",
	} {
		sources := renderandroid.Sources
		if name == "WebViewServices.java" {
			sources = Sources
		}
		data, err := sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		write(name, data)
	}
	stubs, err := os.ReadFile(filepath.Join("testdata", "android-stubs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range strings.Split(strings.ReplaceAll(string(stubs), "\r\n", "\n"), "\n--- ")[1:] {
		name, body, _ := strings.Cut(entry, "\n")
		write(name, []byte(body))
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile snapshot fixture: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.SnapshotChecks").CombinedOutput(); err != nil {
		t.Fatalf("snapshot fixture: %v\n%s", err, output)
	}
}
