package camera_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/camera"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSCameraManifest(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires macOS and Xcode")
	}
	if _, err := swiftcheck.SDKPath("iphoneos"); err != nil {
		t.Skip("iOS SDK unavailable")
	}
	dir := t.TempDir()
	def := camera.Definition()
	extraFiles := make([]string, 0, len(def.Manifest.IOS.Sources))
	for _, name := range def.Manifest.IOS.Sources {
		data, err := def.Assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		extraFiles = append(extraFiles, path)
	}
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	if err != nil {
		t.Fatalf("compile and link UIKit renderer with camera adapter: %v", err)
	}
	if err := pre.LinkLibrary(t.Context(), dir, filepath.Join(dir, "libCameraChecks.dylib"), nil, nil, extraFiles...); err != nil {
		t.Fatalf("compile and link UIKit renderer with camera adapter: %v", err)
	}
}
