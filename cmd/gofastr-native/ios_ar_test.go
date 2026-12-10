package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestIOSCameraPurposeInGeneratedHost(t *testing.T) {
	r := &runner{ctx: context.Background(), out: io.Discard}
	captureExtensions, err := discoverExtensions(r, captureApp)
	if err != nil {
		t.Fatal(err)
	}
	customHost := filepath.Join(t.TempDir(), "App.swift")
	if err := os.WriteFile(customHost, []byte("import UIKit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, renderer, host, usage, want string
		capture                           bool
	}{
		{name: "UIKit default", renderer: "native", usage: defaultCameraUsage, want: "Use the camera when you choose to take a photo, scan a code, or place an AR anchor."},
		{name: "capture binding", renderer: "native", usage: defaultCameraUsage, capture: true, want: "Use the camera when you choose to take a photo, record video, scan a code, or place an AR anchor."},
		{name: "explicit usage", renderer: "native", usage: "Scan your ticket.", want: "Scan your ticket.", capture: true},
		{name: "empty usage", renderer: "native", capture: true},
		{name: "custom host", renderer: "native", host: customHost, usage: defaultCameraUsage, want: defaultCameraUsage},
		{name: "WebView", renderer: "webview", usage: defaultCameraUsage, want: defaultCameraUsage},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := notesApp(t).forIOS()
			a.Renderer, a.HostTemplate, a.CameraUsage = test.renderer, test.host, test.usage
			if test.capture {
				a.Extensions = captureExtensions
			}
			out := t.TempDir()
			if _, err := prepareIOSHost(r, a, out); err != nil {
				t.Fatal(err)
			}
			const cameraKey = "<key>NSCameraUsageDescription</key>"
			plist := readCaptureFile(t, filepath.Join(out, "Info.plist"))
			_, value, present := strings.Cut(string(plist), cameraKey)
			if test.want == "" {
				if present {
					t.Fatal("empty camera usage must omit the purpose key")
				}
			} else if !present || !strings.HasPrefix(strings.TrimSpace(value), "<string>"+test.want+"</string>") {
				t.Fatalf("camera purpose does not match %q:\n%s", test.want, plist)
			}
		})
	}
}

func TestIOSARCompilesAgainstDeviceSDKAndGoBindings(t *testing.T) {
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
	a, err := newApp("github.com/DonaldMurillo/gofastr-native/examples/ar/arnative", "arnative", "dev.gofastr.arnative", "Local AR", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Renderer = "native"
	bundle, err := buildIOSFor(r, a, t.TempDir(), deviceTarget(a.MinOS), nil, false)
	if err != nil {
		t.Fatalf("build UIKit AR bundle: %v\n%s", err, &output)
	}
	plist, err := os.ReadFile(filepath.Join(bundle, "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(plist), "<key>NSCameraUsageDescription</key>") || !strings.Contains(string(plist), "place an AR anchor") {
		t.Fatal("the default purpose text must explain camera use for AR")
	}
}
