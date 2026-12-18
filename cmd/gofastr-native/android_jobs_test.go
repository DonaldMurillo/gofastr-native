package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidNamedBackgroundJobsManifestAndHost(t *testing.T) {
	t.Parallel()
	a := nativeApp(t)
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(manifest, []byte("NamedBackgroundService")) {
		t.Fatal("named jobs enabled by default")
	}
	activity, err := render("templates/android/NativeActivity.java.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(activity, []byte("backgroundJobIDs()")) {
		t.Fatal("native activity overrides named job IDs without opt-in")
	}
	a.AndroidBackgroundJobs, err = parseAndroidBackgroundJobs("sync,upload")
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{"ios-sim", "go", "windows"} {
		if validateDeviceFeatures(a, wrong) == nil {
			t.Fatalf("named jobs accepted for %s", wrong)
		}
	}
	a.Renderer = "webview"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("named jobs accepted for WebView")
	}
	webviewManifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(webviewManifest, []byte("android.permission.ACCESS_NETWORK_STATE")) {
		t.Fatal("native named jobs granted network state permission to WebView")
	}
	a.Renderer = "native"
	if err := validateDeviceFeatures(a, "android-emu"); err != nil {
		t.Fatal(err)
	}
	activity, err = render("templates/android/NativeActivity.java.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(activity, []byte("backgroundJobIDs() { return NamedBackgroundService.JOB_IDS; }")) {
		t.Fatal("native activity does not expose the declared named job IDs")
	}
	for _, refresh := range []bool{false, true} {
		a.BackgroundRefresh = refresh
		a.NetworkStatus = refresh
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, "named background jobs manifest", manifest)
		for _, value := range []string{
			`android:name=".NamedBackgroundService" android:permission="android.permission.BIND_JOB_SERVICE" android:exported="false"`,
			"android.permission.RECEIVE_BOOT_COMPLETED",
			"android.permission.ACCESS_NETWORK_STATE",
		} {
			if bytes.Count(manifest, []byte(value)) != 1 {
				t.Fatalf("expected one %q in manifest", value)
			}
		}
		if bytes.Contains(manifest, []byte(`android:name=".BackgroundService"`)) != refresh {
			t.Fatal("named job opt-in changed legacy refresh registration")
		}
	}
	service, err := render("templates/android/NamedBackgroundService.java.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"ids.put(\"sync\"", "ids.put(\"upload\"", a.JavaClass + ".prepareBackgroundJob(name, timeoutMillis)"} {
		if !bytes.Contains(service, []byte(call)) {
			t.Fatalf("generated named job service lacks %q", call)
		}
	}
}

func TestAndroidNamedBackgroundJobIDs(t *testing.T) {
	t.Parallel()
	first, err := parseAndroidBackgroundJobs("sync, upload")
	if err != nil {
		t.Fatal(err)
	}
	second, err := parseAndroidBackgroundJobs("another,upload,sync")
	if err != nil {
		t.Fatal(err)
	}
	if first[0] != second[2] || first[1] != second[1] || first[0].ID == first[1].ID || first[0].ID < 0x40000000 || first[0].ID > 0x5fffffff {
		t.Fatalf("unstable or shared job IDs: %v and %v", first, second)
	}
	names := make([]string, 33)
	for i := range names {
		names[i] = fmt.Sprintf("job%d", i)
	}
	if got, err := parseAndroidBackgroundJobs(strings.Join(names[:32], ",")); err != nil || len(got) != 32 {
		t.Fatalf("expected 32 distinct job IDs, got %d: %v", len(got), err)
	}
	if _, err := parseAndroidBackgroundJobs(strings.Join(names, ",")); err == nil {
		t.Fatal("accepted 33 distinct job names")
	}
	for _, names := range []string{"a,a", "a,", "A", "a/../b"} {
		if _, err := parseAndroidBackgroundJobs(names); err == nil {
			t.Errorf("accepted %q", names)
		}
	}
}

func TestAndroidNamedBackgroundJobsCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	const pkg = "github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/testdata/namedjobs"
	application, err := newApp(pkg, "namedjobs", "dev.gofastr.namedjobs", "Named Jobs", "")
	if err != nil {
		t.Fatal(err)
	}
	application.Renderer = "native"
	application.AndroidBackgroundJobs, err = parseAndroidBackgroundJobs("sync,upload")
	if err != nil {
		t.Fatal(err)
	}
	a := application.forAndroid(sdk.api)
	directory, sources := androidHostSources(t, &a)
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", sdk.androidJar, "-d", filepath.Join(directory, "classes")}, sources...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("named background jobs Android SDK compile: %v\n%s", err, output)
	}
}

func TestAndroidNamedBackgroundJobsScheduler(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil || exec.Command(javac, "-version").Run() != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	dir := t.TempDir()
	stubs, err := os.ReadFile(filepath.Join("testdata", "named_jobs_android.txt"))
	if err != nil {
		t.Fatal(err)
	}
	sources := []string{filepath.Join("testdata", "NamedBackgroundJobsFixture.java")}
	for _, chunk := range strings.Split(string(stubs), "\n--- ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		path := filepath.Join(dir, filepath.FromSlash(strings.TrimSpace(name)))
		if err := writeSource(path, []byte(body)); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, path)
	}
	for _, name := range []string{"NamedBackgroundJobs.java", "BackgroundJobs.java", "BackendRuntime.java", "JSON.java"} {
		source, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := writeSource(path, source); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, path)
	}
	args := append([]string{"--release", "11", "-d", dir}, sources...)
	if output, err := exec.CommandContext(t.Context(), javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile scheduler fixture: %v\n%s", err, output)
	}
	filesDir := filepath.Join(t.TempDir(), "files")
	if err := os.MkdirAll(filesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, java, "-Dgofastr.test.filesDir="+filesDir, "-cp", dir, "dev.gofastr.nativeui.NamedBackgroundJobsFixture").CombinedOutput(); err != nil {
		t.Fatalf("run scheduler fixture: %v\n%s", err, output)
	}
}
