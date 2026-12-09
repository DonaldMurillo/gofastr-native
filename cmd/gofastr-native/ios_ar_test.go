package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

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
