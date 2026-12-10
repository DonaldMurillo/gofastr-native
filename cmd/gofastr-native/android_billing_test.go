package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAndroidPlayBillingFakeClient(t *testing.T) {
	javac, java := jdkTool("javac"), jdkTool("java")
	if javac == "" || java == "" {
		t.Skip("JDK unavailable")
	}
	build := t.TempDir()
	src := filepath.Join("..", "..", "render", "android", "billing")
	run := func(executable string, args ...string) {
		t.Helper()
		if output, err := exec.Command(executable, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, output)
		}
	}
	run(javac, "--release", "11", "-encoding", "UTF-8", "-d", build, filepath.Join(src, "PlayPurchaseFlow.java"),
		filepath.Join(src, "PlayPurchaseVerifier.java"), filepath.Join("testdata", "PlayPurchaseFlowTest.java"))
	run(java, "-classpath", build, "dev.gofastr.nativeui.PlayPurchaseFlowTest")
}

func TestAndroidPlayBillingOptIn(t *testing.T) {
	base := app{ID: "dev.test.billing", Name: "Billing test", Renderer: "native", JavaPkg: "app", JavaClass: "App", MinSDK: minSDK}.forAndroid(36)
	render := func(a app) (string, string, []string) {
		t.Helper()
		dir := t.TempDir()
		manifest := filepath.Join(dir, "AndroidManifest.xml")
		if err := writeRendered("templates/android/AndroidManifest.xml.tmpl", manifest, a); err != nil {
			t.Fatal(err)
		}
		sources, err := prepareAndroidHost(&runner{ctx: context.Background(), out: io.Discard}, a, dir)
		if err != nil {
			t.Fatal(err)
		}
		return readBillingTestFile(t, manifest), readBillingTestFile(t, sources[0]), sources
	}
	manifest, activity, sources := render(base)
	if strings.Contains(manifest, "com.android.vending.BILLING") || strings.Contains(activity, "PlayBilling") || len(androidLibraryInputs(base)) != 0 {
		t.Fatal("default native build includes Play Billing")
	}
	for _, source := range sources {
		if filepath.Base(source) == "PlayBilling.java" {
			t.Fatal("default native build compiles the Play SDK adapter")
		}
	}
	base.PlayBillingConfig = "catalog.json"
	base.PlayBillingLibs = "play-libs"
	base.PlayBilling.Products = []string{"demo.unlock"}
	_, activity, sources = render(base)
	if !strings.Contains(activity, "PlayBilling.create") || !strings.Contains(activity, `"demo.unlock"`) {
		t.Fatal("opt-in activity did not wire the configured adapter")
	}
	found := false
	for _, source := range sources {
		found = found || filepath.Base(source) == "PlayBilling.java"
	}
	if !found || base.MinSDK != 24 {
		t.Fatal("opt-in build did not preserve API 24 and include the provider")
	}
	if validateDeviceFeatures(base, "ios-sim") == nil {
		t.Fatal("accepted Play Billing on iOS")
	}
	base.PushConfig, base.PushLibraries = "firebase.json", "push-libs"
	seen := map[string]bool{}
	for _, input := range androidLibraryInputs(base) {
		coord := input.group + ":" + input.name
		if seen[coord] || coord == "androidx.collection:collection" {
			t.Fatalf("duplicate dependency in combined build: %s", coord)
		}
		seen[coord] = true
	}
	if !seen["com.android.billingclient:billing"] || !seen["com.google.firebase:firebase-messaging"] {
		t.Fatal("combined build lost a provider")
	}
}

func readBillingTestFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestAndroidPlayBillingDownloadRequiresLicenseAcceptance(t *testing.T) {
	var stdout, stderr bytes.Buffer
	out := filepath.Join(t.TempDir(), "libraries")
	code := playBillingLibrariesCommand(context.Background(), []string{"--out", out}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "Android SDK License") || stdout.Len() != 0 {
		t.Fatalf("unexpected license prompt: exit %d stderr %q", code, stderr.String())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("created download directory before license acceptance")
	}
}
