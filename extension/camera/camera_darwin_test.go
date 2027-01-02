package camera_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/camera"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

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
	mustErr(t, err)
	mustErr(t, os.WriteFile(host, data, 0600))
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
		mustErr(t, err)
		path := filepath.Join(dir, name)
		mustErr(t, os.WriteFile(path, data, 0o600))
		extraFiles = append(extraFiles, path)
	}
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile and link UIKit renderer with camera adapter")
	mustErrf(t, pre.LinkLibrary(t.Context(), dir, filepath.Join(dir, "libCameraChecks.dylib"), nil, nil, extraFiles...), "compile and link UIKit renderer with camera adapter")
}
