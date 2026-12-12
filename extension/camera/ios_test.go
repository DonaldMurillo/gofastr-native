package camera_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/camera"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSCameraManifest(t *testing.T) {
	def := camera.Definition()
	adapter := def.Manifest.IOS
	if adapter.Factory != "GofastrCamera" || len(adapter.Bind) != 0 ||
		!slices.Equal(adapter.Sources, []string{"GofastrCameraState.swift", "GofastrCameraSession.swift", "GofastrCamera.swift"}) {
		t.Fatalf("unexpected UIKit adapter: %+v", adapter)
	}
	for _, name := range adapter.Sources {
		if _, err := def.Assets.ReadFile(name); err != nil {
			t.Fatal(err)
		}
	}
	// Keep the executable Swift fixture on the same wire snapshot as Block.
	cfg := camera.DefaultConfig()
	cfg.Lens, cfg.Zoom, cfg.Torch = camera.LensFront, camera.MaxZoom, camera.TorchAuto
	cfg.Focus = camera.PointFocus(0, 1)
	cfg.Exposure = camera.Exposure{Mode: camera.ExposureLocked, CompensationEV: camera.MinExposureEV}
	cfg.Actions = []camera.Action{{ID: "album", Label: "Album", Destination: "/private"}}
	block, err := camera.Block("preview", cfg)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/ios-camera.json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(fixture)) != block.Payload {
		t.Fatalf("Swift fixture differs from camera.Block: %s", block.Payload)
	}
}

func TestIOSCameraState(t *testing.T) {
	swift, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler unavailable")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "camera-checks")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	host := filepath.Join(dir, "GofastrComponentExtensions.swift")
	data, err := renderios.Sources.ReadFile(filepath.Base(host))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(host, data, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"-parse-as-library", "-o", binary, host, "GofastrCameraState.swift", "testdata/CameraChecks.swift"}
	if out, err := exec.CommandContext(t.Context(), swift, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift camera state: %v\n%s", err, out)
	}
	cmd := exec.CommandContext(t.Context(), binary, "testdata/ios-camera.json")
	cmd.Env = append(os.Environ(), "TMPDIR="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run Swift camera state: %v\n%s", err, out)
	}
}

func TestIOSCameraCompilesAgainstSDK(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires macOS and Xcode")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").Output()
	if err != nil || len(strings.TrimSpace(string(sdk))) == 0 {
		t.Skip("iOS SDK unavailable")
	}
	dir := t.TempDir()
	args := []string{"--sdk", "iphoneos", "swiftc", "-parse-as-library", "-emit-library", "-module-name", "CameraChecks",
		"-target", "arm64-apple-ios16.0", "-sdk", strings.TrimSpace(string(sdk)),
		"-module-cache-path", filepath.Join(dir, "module-cache"), "-o", filepath.Join(dir, "libCameraChecks.dylib")}
	add := func(assets fs.ReadFileFS, names []string) {
		t.Helper()
		for _, name := range names {
			data, err := assets.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			args = append(args, path)
		}
	}
	sources, err := fs.Glob(renderios.Sources, "*.swift")
	if err != nil {
		t.Fatal(err)
	}
	add(renderios.Sources, sources)
	def := camera.Definition()
	add(def.Assets, def.Manifest.IOS.Sources)
	if out, err := exec.CommandContext(t.Context(), "xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile and link UIKit renderer with camera adapter: %v\n%s", err, out)
	}
}
