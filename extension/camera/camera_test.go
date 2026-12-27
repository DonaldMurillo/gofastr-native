package camera_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/camera"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestLibraryContract(t *testing.T) {
	def := camera.Definition()
	extensiontest.Check(t, def)
	problems := extensionlint.Errors(extensionlint.Static(def.Manifest, def.Assets))
	mustErrIf(t, len(problems) != 0, "extensionlint errors: %v", problems)
	if def.Manifest.Name != camera.Name || def.Manifest.Kind != extension.ComponentKind {
		t.Fatalf("unexpected manifest identity/kind: %+v", def.Manifest)
	}
	if def.Manifest.Android == nil || def.Manifest.Android.Factory != "GofastrCamera" {
		t.Fatalf("unexpected Android manifest: %+v", def.Manifest.Android)
	}
	if len(def.Manifest.Android.Permissions) != 1 || def.Manifest.Android.Permissions[0] != "android.permission.CAMERA" {
		t.Fatalf("unexpected Android permissions: %+v", def.Manifest.Android.Permissions)
	}
}

func TestConfigValidation(t *testing.T) {
	registry, err := extension.New(camera.Definition())
	mustErr(t, err)
	zeroBlock, err := camera.Block("preview", camera.Config{})
	mustErrf(t, err, "zero config rejected")
	mustErrf(t, registry.ValidateComponent(zeroBlock), "normalized zero config failed ValidateComponent")
	mustErrIf(t, zeroBlock.Destinations != nil, "expected nil destinations for config without actions, got %v", zeroBlock.Destinations)
	full := camera.DefaultConfig()
	full.Lens = camera.LensFront
	full.Zoom = camera.MaxZoom
	full.Torch = camera.TorchAuto
	full.Focus = camera.PointFocus(0.25, 0.75)
	full.Exposure = camera.Exposure{Mode: camera.ExposureLocked, CompensationEV: -2.5}
	full.HeightDP = camera.MaxHeightDP
	full.Label = strings.Repeat("a", camera.MaxLabelBytes)
	full.Actions = []camera.Action{{ID: "library", Label: "Library", Destination: "/photos"}, {ID: "done", Label: "Done", Destination: "/summary"}}
	fullBlock, err := camera.Block("cam-1", full)
	mustErrf(t, err, "valid full config rejected")
	*full.Focus.PointX = 99
	full.Actions[0].Destination = "/mutated"
	mustErrf(t, registry.ValidateComponent(fullBlock), "full config failed ValidateComponent")
	if got := fullBlock.Destinations["action.library"]; got != "/photos" {
		t.Fatalf("action.library destination = %q", got)
	}
	edge := camera.Config{
		Lens:     camera.LensBack,
		Zoom:     camera.MinZoom,
		Torch:    camera.TorchOn,
		Focus:    camera.PointFocus(0, 1),
		Exposure: camera.Exposure{Mode: camera.ExposureAuto, CompensationEV: camera.MinExposureEV},
		HeightDP: camera.MinHeightDP,
	}
	edgeBlock, err := camera.Block("edge", edge)
	mustErrIf(t, err != nil || registry.ValidateComponent(edgeBlock) != nil, "boundary config rejected: %v", err)
	for _, badID := range []string{"", "../bad", "has space", "a/b"} {
		if _, err := camera.Block(badID, camera.DefaultConfig()); err == nil {
			t.Errorf("accepted invalid component ID %q", badID)
		}
	}
	for name, mutate := range map[string]func(*camera.Config){
		"unknown lens":       func(c *camera.Config) { c.Lens = "wide" },
		"zoom below min":     func(c *camera.Config) { c.Zoom = 0.5 },
		"zoom negative":      func(c *camera.Config) { c.Zoom = -1 },
		"zoom negative zero": func(c *camera.Config) { c.Zoom = math.Copysign(0, -1) },
		"zoom above max":     func(c *camera.Config) { c.Zoom = 10.01 },
		"zoom nan":           func(c *camera.Config) { c.Zoom = math.NaN() },
		"zoom inf":           func(c *camera.Config) { c.Zoom = math.Inf(1) },
		"unknown torch":      func(c *camera.Config) { c.Torch = "strobe" },
		"unknown focus":      func(c *camera.Config) { c.Focus.Mode = "manual" },
		"point missing x": func(c *camera.Config) {
			y := 0.5
			c.Focus = camera.Focus{Mode: camera.FocusPoint, PointY: &y}
		},
		"point missing y": func(c *camera.Config) {
			x := 0.5
			c.Focus = camera.Focus{Mode: camera.FocusPoint, PointX: &x}
		},
		"point x negative":  func(c *camera.Config) { c.Focus = camera.PointFocus(-0.01, 0.5) },
		"point x above one": func(c *camera.Config) { c.Focus = camera.PointFocus(1.01, 0.5) },
		"point y nan":       func(c *camera.Config) { c.Focus = camera.PointFocus(0.5, math.NaN()) },
		"point y inf":       func(c *camera.Config) { c.Focus = camera.PointFocus(0.5, math.Inf(-1)) },
		"coords with auto": func(c *camera.Config) {
			x, y := 0.5, 0.5
			c.Focus = camera.Focus{Mode: camera.FocusContinuousAuto, PointX: &x, PointY: &y}
		},
		"coords with locked": func(c *camera.Config) {
			x := 0.5
			c.Focus = camera.Focus{Mode: camera.FocusLocked, PointX: &x}
		},
		"unknown exposure": func(c *camera.Config) { c.Exposure.Mode = "manual" },
		"ev below min":     func(c *camera.Config) { c.Exposure.CompensationEV = -4.01 },
		"ev above max":     func(c *camera.Config) { c.Exposure.CompensationEV = 4.01 },
		"ev nan":           func(c *camera.Config) { c.Exposure.CompensationEV = math.NaN() },
		"ev inf":           func(c *camera.Config) { c.Exposure.CompensationEV = math.Inf(1) },
		"height too small": func(c *camera.Config) { c.HeightDP = camera.MinHeightDP - 1 },
		"height too large": func(c *camera.Config) { c.HeightDP = camera.MaxHeightDP + 1 },
		"label too long":   func(c *camera.Config) { c.Label = strings.Repeat("a", camera.MaxLabelBytes+1) },
		"label control":    func(c *camera.Config) { c.Label = "Camera\npreview" },
		"label invalid utf8": func(c *camera.Config) {
			c.Label = string([]byte{0xff, 0xfe})
		},
		"too many actions": func(c *camera.Config) {
			c.Actions = []camera.Action{
				{ID: "a1", Label: "1", Destination: "/1"},
				{ID: "a2", Label: "2", Destination: "/2"},
				{ID: "a3", Label: "3", Destination: "/3"},
				{ID: "a4", Label: "4", Destination: "/4"},
				{ID: "a5", Label: "5", Destination: "/5"},
			}
		},
		"duplicate action id": func(c *camera.Config) {
			c.Actions = []camera.Action{{ID: "dup", Label: "One", Destination: "/1"}, {ID: "dup", Label: "Two", Destination: "/2"}}
		},
		"unsafe action id": func(c *camera.Config) {
			c.Actions = []camera.Action{{ID: "../bad", Label: "Bad", Destination: "/1"}}
		},
		"empty action label": func(c *camera.Config) {
			c.Actions = []camera.Action{{ID: "ok", Label: "", Destination: "/1"}}
		},
		"empty action dest": func(c *camera.Config) {
			c.Actions = []camera.Action{{ID: "ok", Label: "Ok", Destination: ""}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := camera.DefaultConfig()
			mutate(&cfg)
			if _, err := camera.Block("preview", cfg); err == nil {
				t.Fatalf("invalid config %q was accepted", name)
			}
		})
	}
}

func TestWirePayloadValidation(t *testing.T) {
	registry, err := extension.New(camera.Definition())
	mustErr(t, err)
	validBlock, err := camera.Block("cam", camera.DefaultConfig())
	mustErr(t, err)
	forged := validBlock
	forged.Destinations = map[string]string{"action.evil": "/secret"}
	if err := registry.ValidateComponent(forged); err == nil {
		t.Fatal("forged destination accepted")
	}
	for name, payload := range map[string]string{
		"empty object":        `{}`,
		"missing zoom":        `{"lens":"back","torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"zero zoom on wire":   `{"lens":"back","zoom":0,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"missing exposure":    `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"heightDp":320}`,
		"missing ev field":    `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto"},"heightDp":320}`,
		"unknown field":       `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320,"raw":true}`,
		"trailing json":       validBlock.Payload + `{}`,
		"oversized padding":   strings.Repeat(" ", extension.MaxComponentPayload+1),
		"point null x":        `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"point","pointX":null,"pointY":0.5},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"unknown focus key":   `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto","extra":1},"exposure":{"mode":"auto","compensationEV":0},"heightDp":320}`,
		"zero height on wire": `{"lens":"back","zoom":1,"torch":"off","focus":{"mode":"continuous-auto"},"exposure":{"mode":"auto","compensationEV":0},"heightDp":0}`,
	} {
		t.Run(name, func(t *testing.T) {
			comp := extension.Component{ID: "cam", Name: camera.Name, Payload: payload}
			if err := registry.ValidateComponent(comp); err == nil {
				t.Fatalf("accepted invalid wire payload %q", name)
			}
		})
	}
	// Ensure normalized JSON contains all expected fields.
	var decoded map[string]any
	mustErr(t, json.Unmarshal([]byte(validBlock.Payload), &decoded))
	if decoded["lens"] != "back" || decoded["torch"] != "off" || decoded["zoom"] != float64(1) {
		t.Fatalf("unexpected normalized payload: %s", validBlock.Payload)
	}
}

func TestCameraNegotiation(t *testing.T) {
	cfg := camera.DefaultConfig()
	cfg.Zoom = 2.0
	cfg.Torch = camera.TorchOn
	cfg.Focus = camera.PointFocus(0.5, 0.5)
	cfg.Exposure = camera.Exposure{Mode: camera.ExposureAuto, CompensationEV: 1.0}
	cfg.Actions = []camera.Action{{ID: "library", Label: "Library", Destination: "/library"}}
	block, err := camera.Block("camera", cfg)
	mustErr(t, err)
	app, err := nativeui.NewWithExtensions(
		"/",
		[]extension.Definition{camera.Definition()},
		nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:      "Camera",
					Components: []extension.Component{block},
				}, nil
			},
		},
		nativeui.Route{
			Path: "/library",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{Title: "Library"}, nil
			},
		},
	)
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	allOps := []string{camera.OperationZoom, camera.OperationTorch, camera.OperationFocus, camera.OperationExposure}
	for _, tc := range []struct {
		name      string
		renderer  string
		available bool
		ops       []string
	}{
		{"android with controls", "android", true, allOps},
		{"android without camera hardware", "android", false, nil},
		{"uikit with controls", "uikit", true, allOps},
		{"uikit without camera hardware or purpose", "uikit", false, nil},
		{"webview without adapter", "webview", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caps := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
			var operations map[nativeui.Capability][]string
			if tc.available {
				caps[camera.Name] = nativeui.SupportAvailable
				if len(tc.ops) > 0 {
					operations = map[nativeui.Capability][]string{camera.Name: tc.ops}
				}
			}
			hello := runtime.Handle(context.Background(), nativeui.Command{
				Version: 1,
				Kind:    "hello",
				Hello:   &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: tc.renderer, Capabilities: caps, Operations: operations},
			})
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			for _, op := range allOps {
				got := hello.Contract.OperationSupport(camera.Name, op)
				wantAvailable := tc.available && len(tc.ops) > 0
				mustErrIf(t, (got == nativeui.SupportAvailable) != wantAvailable, "operation %q support = %q, want available=%t", op, got, wantAvailable)
			}
			opened := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
			if !tc.available {
				mustErrIf(t, opened.Error == nil, "unsupported camera component opened")
				return
			}
			mustErrIf(t, opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1, "camera screen failed to open: %+v", opened)
			if got := opened.Screen.Components[0].Destinations["action.library"]; got != "/library" {
				t.Fatalf("action.library destination = %q", got)
			}
		})
	}
}

func TestAndroidCameraControlState(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	if output, err := exec.Command(
		javac, "--release", "11", "-encoding", "UTF-8", "-d", classes,
		"CameraControlState.java", filepath.Join("testdata", "CameraControlStateTest.java"),
	).CombinedOutput(); err != nil {
		t.Fatalf("compile camera control state and fixture: %v\n%s", err, output)
	}
	output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.CameraControlStateTest")...).CombinedOutput()
	mustErrIf(t, err != nil, "run camera control state fixture: %v\n%s", err, output)
	t.Logf("%s", strings.TrimSpace(string(output)))
}

func TestAndroidCameraAdapter(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	classes := t.TempDir()
	stubs, err := os.ReadFile(filepath.Join("testdata", "android-stubs.txt"))
	mustErr(t, err)
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", classes,
		"GofastrCamera.java", "CameraControlState.java", filepath.Join("testdata", "CameraAdapterTest.java")}
	for _, stub := range strings.Split(strings.ReplaceAll(string(stubs), "\r\n", "\n"), "\n--- ")[1:] {
		name, source, ok := strings.Cut(stub, "\n")
		mustErrIf(t, !ok, "missing source for %q", name)
		file := filepath.Join(classes, filepath.FromSlash(name))
		mustErr(t, os.MkdirAll(filepath.Dir(file), 0o700))
		mustErr(t, os.WriteFile(file, []byte(source), 0o600))
		args = append(args, file)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile camera adapter and platform doubles: %v\n%s", err, output)
	}
	for _, scenario := range []string{
		"pending-success", "pending-error", "stale-success", "stale-device-error", "stale-session-error",
		"stale-controls", "missing-front", "missing-back", "exact-back", "focus-lock", "fixed-focus",
		"focus-start-failed", "focus-start-aborted", "focus-start-rejected", "stale-focus-mode", "stale-focus-open",
		"crop-focus", "zoom-ratio-focus",
	} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			output, err := exec.Command(java, javacheck.JavaArgs("-cp", classes, "dev.gofastr.nativeui.CameraAdapterTest", scenario)...).CombinedOutput()
			mustErrIf(t, err != nil, "run camera adapter fixture: %v\n%s", err, output)
		})
	}
}

func TestAndroidCameraCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	androidJar := findAndroidJar()
	if androidJar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}
	dir := t.TempDir()
	classes := filepath.Join(dir, "classes")
	mustErr(t, os.MkdirAll(classes, 0o700))
	// Compile unmodified GofastrCamera.java and CameraControlState.java against
	// the real Android SDK and the bundled Extensions / ExtensionHost contracts.
	var sources []string
	for _, hostFile := range []string{"Extensions.java", "ExtensionHost.java"} {
		content, err := renderandroid.Sources.ReadFile(hostFile)
		mustErrf(t, err, "read bundled %s", hostFile)
		target := filepath.Join(dir, hostFile)
		mustErr(t, os.WriteFile(target, content, 0o600))
		sources = append(sources, target)
	}
	sources = append(sources, "CameraControlState.java", "GofastrCamera.java")
	args := append([]string{
		"--release", "11",
		"-encoding", "UTF-8",
		"-Xlint:all,-serial",
		"-classpath", androidJar,
		"-d", classes,
	}, sources...)
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android camera adapter against SDK (%s): %v\n%s", androidJar, err, output)
	}
	for _, classFile := range []string{
		"GofastrCamera.class",
		"GofastrCamera$Api30.class",
		"GofastrCamera$CameraView.class",
		"CameraControlState.class",
	} {
		if _, err := os.Stat(filepath.Join(classes, "dev", "gofastr", "nativeui", classFile)); err != nil {
			t.Fatalf("expected compiled class %s missing: %v", classFile, err)
		}
	}
}

func findAndroidJar() string {
	var roots []string
	for _, key := range []string{"ANDROID_SDK_ROOT", "ANDROID_HOME"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, filepath.Join(home, "Android", "Sdk"), filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "AppData", "Local", "Android", "Sdk"))
	}
	for _, root := range roots {
		platformsDir := filepath.Join(root, "platforms")
		entries, err := os.ReadDir(platformsDir)
		if err != nil {
			continue
		}
		type candidate struct {
			api int
			jar string
		}
		var found []candidate
		for _, entry := range entries {
			if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "android-") {
				continue
			}
			api, err := strconv.Atoi(strings.TrimPrefix(entry.Name(), "android-"))
			if err != nil || api < 30 {
				continue
			}
			jar := filepath.Join(platformsDir, entry.Name(), "android.jar")
			if _, err := os.Stat(jar); err == nil {
				found = append(found, candidate{api: api, jar: jar})
			}
		}
		if len(found) > 0 {
			sort.Slice(found, func(i, j int) bool { return found[i].api > found[j].api })
			return found[0].jar
		}
	}
	return ""
}

func TestIOSCameraManifest(t *testing.T) {
	t.Parallel()
	def := camera.Definition()
	adapter := def.Manifest.IOS
	mustErrIf(t, adapter.Factory != "GofastrCamera" || len(adapter.Bind) != 0 ||
		!slices.Equal(adapter.Sources, []string{"GofastrCameraState.swift", "GofastrCameraSession.swift", "GofastrCamera.swift"}),
		"unexpected UIKit adapter: %+v", adapter)
	for _, name := range adapter.Sources {
		if _, err := def.Assets.ReadFile(name); err != nil {
			t.Fatal(err)
		}
	}
	cfg := camera.DefaultConfig()
	cfg.Lens, cfg.Zoom, cfg.Torch = camera.LensFront, camera.MaxZoom, camera.TorchAuto
	cfg.Focus = camera.PointFocus(0, 1)
	cfg.Exposure = camera.Exposure{Mode: camera.ExposureLocked, CompensationEV: camera.MinExposureEV}
	cfg.Actions = []camera.Action{{ID: "album", Label: "Album", Destination: "/private"}}
	block, err := camera.Block("preview", cfg)
	mustErr(t, err)
	fixture, err := os.ReadFile("testdata/ios-camera.json")
	mustErr(t, err)
	mustErrIf(t, strings.TrimSpace(string(fixture)) != block.Payload, "Swift fixture differs from camera.Block: %s", block.Payload)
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
