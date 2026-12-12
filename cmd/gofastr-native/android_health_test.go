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

	"github.com/DonaldMurillo/gofastr-native/extension/health"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

const healthRationaleTestSource = `package dev.gofastr.nativeui;
public final class HealthPermissionsRationaleActivity extends android.app.Activity {}
`

func TestAndroidHealthManifest(t *testing.T) {
	a := nativeApp(t).forAndroid(34)
	plain, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(plain, []byte("VIEW_PERMISSION_USAGE")) {
		t.Fatal("plain app declares a Health Connect rationale")
	}
	a.Extensions = []compiledExtension{{manifest: health.Definition().Manifest}}
	if _, err := configureAndroidHealthRationale(a); err == nil {
		t.Fatal("Health Connect build accepted without a privacy policy activity")
	}
	a.HealthRationale = filepath.Join(t.TempDir(), "HealthPermissionsRationaleActivity.java")
	if err := os.WriteFile(a.HealthRationale, []byte(healthRationaleTestSource), 0600); err != nil {
		t.Fatal(err)
	}
	a.healthRationaleJava, err = configureAndroidHealthRationale(a)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "Health Connect manifest", manifest)
	for _, want := range []string{
		`<uses-permission android:name="android.permission.health.READ_HEART_RATE" />`,
		`<activity android:name="dev.gofastr.nativeui.HealthPermissionsRationaleActivity" android:exported="false" />`,
		`<activity-alias android:name=".ViewHealthPermissionUsage" android:targetActivity="dev.gofastr.nativeui.HealthPermissionsRationaleActivity"`,
		`android:exported="true" android:permission="android.permission.START_VIEW_PERMISSION_USAGE"`,
		`<action android:name="android.intent.action.VIEW_PERMISSION_USAGE" />`,
		`<category android:name="android.intent.category.HEALTH_PERMISSIONS" />`,
	} {
		if !bytes.Contains(manifest, []byte(want)) {
			t.Errorf("Health Connect manifest lacks %s", want)
		}
	}

	t.Run("SDK", func(t *testing.T) {
		sdk, err := findAndroidSDK(false)
		if err != nil || sdk.api < 34 {
			t.Skipf("Android SDK API 34+ and JDK required: %v", err)
		}
		dir := t.TempDir()
		a.Extensions[0].directory, err = filepath.Abs(filepath.Join("..", "..", "extension", "health"))
		if err != nil {
			t.Fatal(err)
		}
		r := &runner{ctx: context.Background(), out: io.Discard}
		sources, err := prepareAndroidHost(r, a, dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range sources {
			if filepath.Base(path) != "HealthPermissionsRationaleActivity.java" {
				continue
			}
			if output, err := exec.Command(sdk.javac, "--release", "11", "-classpath", sdk.androidJar, "-d", dir, path).CombinedOutput(); err != nil {
				t.Fatalf("compile privacy policy activity: %v\n%s", err, output)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "dev", "gofastr", "nativeui", "HealthPermissionsRationaleActivity.class")); err != nil {
			t.Fatal(err)
		}
		manifestPath := filepath.Join(dir, "AndroidManifest.xml")
		if err := os.WriteFile(manifestPath, manifest, 0600); err != nil {
			t.Fatal(err)
		}
		args := aapt2LinkArgs(sdk, a, manifestPath, filepath.Join(dir, "base.apk"), nil, false)
		if output, err := exec.Command(sdk.tool("aapt2"), args...).CombinedOutput(); err != nil {
			t.Fatalf("link Health Connect manifest: %v\n%s", err, output)
		}
	})
}

func TestAndroidHealthAuthorizationActionDispatch(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	deferred := androidJavaSection(t, string(activity), "private void applyDeferred(", "private void apply(Frame f,")
	if !strings.Contains(deferred, "apply(frame,response,reply,-1,") {
		t.Fatal("deferred responses must discard their action generation")
	}
	apply := androidJavaSection(t, string(activity), "private void apply(Frame f,", "private void applyMutation(")
	if !strings.Contains(apply, "actionGeneration==foregroundGeneration") ||
		!strings.Contains(apply, "services.run(service,admittedAction,") {
		t.Fatal("service dispatch must use the action generation of the current screen")
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	dispatch := androidJavaSection(t, string(services), `else if(request.has("extension"))`, `else if(request.has("scan"))`)
	if !strings.Contains(dispatch, "boolean admitted = admittedAction && foreground && !disposed;") ||
		!strings.Contains(dispatch, "activeExtension.perform(host, payload, admitted, owner, completion);") {
		t.Fatal("compiled services must receive the foreground action decision")
	}
}
