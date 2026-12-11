package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const captureApp = "github.com/DonaldMurillo/gofastr-native/examples/capture/capturenative"
const iosFileBinding = "github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
const captureBinding = "github.com/DonaldMurillo/gofastr-native/extension/capture/capturebind"

func TestIOSCaptureExtensionPackaging(t *testing.T) {
	r := &runner{ctx: context.Background(), out: io.Discard}
	a, err := newApp(captureApp, "capturenative", "dev.gofastr.capturenative", "Capture", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Renderer = "native"
	a.Extensions, err = discoverExtensions(r, a.PkgPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.iosBindPackages(); !slices.Equal(got, []string{captureApp, iosFileBinding, captureBinding}) {
		t.Fatalf("bindings = %v", got)
	}
	dir := filepath.Join(t.TempDir(), "host")
	sources, err := prepareIOSHost(r, a.forIOS(), dir)
	if err != nil {
		t.Fatal(err)
	}
	host := readCaptureFile(t, sources[0])
	for _, call := range []string{"CapturebindAttach(", "CapturebindIOSPending(", "CapturebindIOSRecordingPath(", "CapturebindIOSEvent("} {
		if !bytes.Contains(host, []byte(call)) {
			t.Errorf("native entry point omitted %s", call)
		}
	}
	catalog := readCaptureFile(t, filepath.Join(dir, "renderer", "GofastrCompiledExtensions.swift"))
	if !bytes.Contains(catalog, []byte("MobileComponentExtensions.install([GofastrCaptureComponent.self])")) {
		t.Fatal("capture factory missing from the catalog")
	}
	a.Renderer = "webview"
	if got := a.iosBindPackages(); !slices.Equal(got, []string{captureApp}) || a.IOSCaptureBinding() {
		t.Fatalf("WebView bindings = %v", got)
	}
}

func TestIOSCaptureGomobileBindCommand(t *testing.T) {
	a, err := newApp(captureApp, "capturenative", "dev.gofastr.capturenative", "Capture", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Renderer = "native"
	var output bytes.Buffer
	r := &runner{ctx: context.Background(), out: &output}
	a.Extensions, err = discoverExtensions(r, a.PkgPath)
	if err != nil {
		t.Fatal(err)
	}
	r.dryRun = true
	out := t.TempDir()
	if _, err := assembleIOSBundle(r, a.forIOS(), out, simulatorTarget(a.MinOS), nil, false, nil); err != nil {
		t.Fatalf("plan iOS build: %v\n%s", err, &output)
	}
	command := "    $ " + shellQuote(filepath.Join(out, "work", "bin", "gomobile")) + " bind "
	packages := captureApp + " " + iosFileBinding + " " + captureBinding
	for line := range strings.SplitSeq(output.String(), "\n") {
		if strings.HasPrefix(line, command) {
			if !strings.HasSuffix(line, " "+packages) {
				t.Fatalf("bind command = %q, want package arguments %q", line, packages)
			}
			return
		}
	}
	t.Fatalf("gomobile bind command missing from build plan:\n%s", &output)
}

func TestIOSCaptureCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	if testing.Short() || runtime.GOOS != "darwin" {
		t.Skip("requires macOS with Xcode and the iOS device SDK")
	}
	if output, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").CombinedOutput(); err != nil {
		t.Skipf("iOS device SDK unavailable: %v\n%s", err, output)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var output bytes.Buffer
	r := &runner{ctx: ctx, out: &output}
	a, err := newApp(captureApp, "capturenative", "dev.gofastr.capturenative", "Capture", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Renderer = "native"
	a.CameraUsage = "Record video when you tap Start."
	a.MicrophoneUsage = "Record sound with your video."
	a.Location, a.LocationUsage = true, "Attach location to your recording."
	// Compile the real camera branch and link gomobile, without provisioning
	// or running anything on a simulator or a phone.
	bundle, err := buildIOSFor(r, a, t.TempDir(), deviceTarget(a.MinOS), nil, false)
	if err != nil {
		t.Fatalf("build UIKit capture bundle: %v\n%s", err, &output)
	}
	plist := string(readCaptureFile(t, filepath.Join(bundle, "Info.plist")))
	for _, key := range []string{"NSCameraUsageDescription", "NSMicrophoneUsageDescription", "NSLocationWhenInUseUsageDescription"} {
		if !strings.Contains(plist, "<key>"+key+"</key>") {
			t.Errorf("missing %s", key)
		}
	}
	if strings.Contains(plist, "NSLocationAlways") || strings.Contains(plist, "UIBackgroundModes") {
		t.Fatal("capture requested a background permission")
	}
}

func readCaptureFile(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}
