package arkit_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/arkit"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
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

func valid() arkit.Content {
	return arkit.Content{
		Planes:      []arkit.Plane{arkit.Horizontal},
		ShowsPlanes: true,
		Objects: []arkit.Object{
			{ID: "cube", Title: "<Cube>", Shape: arkit.Box, Size: 0.2, Color: "#1a2B3c", Position: &arkit.Vector{Z: -1}, Destination: "/detail"},
			{ID: "ball", Title: "Ball", Shape: arkit.Sphere, Size: 0.1, Color: "#ffffff"},
		},
	}
}

func TestValidation(t *testing.T) {
	registry, err := extension.New(arkit.Definition())
	mustErr(t, err)
	block, err := arkit.Block("scene", valid())
	mustErr(t, err)
	mustErr(t, registry.ValidateComponent(block))
	mustErrIf(t, len(block.Destinations) != 1 || block.Destinations["object.cube"] != "/detail", "destinations = %v", block.Destinations)
	for name, change := range map[string]func(*arkit.Content){
		"duplicate-plane":    func(c *arkit.Content) { c.Planes = append(c.Planes, arkit.Horizontal) },
		"unknown-plane":      func(c *arkit.Content) { c.Planes = []arkit.Plane{"diagonal"} },
		"planes-hidden-none": func(c *arkit.Content) { c.Planes = nil; c.Objects = c.Objects[:1] },
		"unplaced-no-planes": func(c *arkit.Content) { c.Planes = nil; c.ShowsPlanes = false },
		"id":                 func(c *arkit.Content) { c.Objects[0].ID = "../bad" },
		"long-id":            func(c *arkit.Content) { c.Objects[0].ID = strings.Repeat("a", 65) },
		"duplicate-id":       func(c *arkit.Content) { c.Objects[1].ID = "cube" },
		"empty-title":        func(c *arkit.Content) { c.Objects[0].Title = "" },
		"control-title":      func(c *arkit.Content) { c.Objects[0].Title = "a\nb" },
		"long-title":         func(c *arkit.Content) { c.Objects[0].Title = strings.Repeat("x", 257) },
		"shape":              func(c *arkit.Content) { c.Objects[0].Shape = "torus" },
		"color":              func(c *arkit.Content) { c.Objects[0].Color = "#12345g" },
		"short-color":        func(c *arkit.Content) { c.Objects[0].Color = "#fff" },
		"color-no-hash":      func(c *arkit.Content) { c.Objects[0].Color = "x123456" },
		"long-color":         func(c *arkit.Content) { c.Objects[0].Color = "#1234567" },
		"small":              func(c *arkit.Content) { c.Objects[0].Size = 0.001 },
		"large":              func(c *arkit.Content) { c.Objects[0].Size = 2.5 },
		"far":                func(c *arkit.Content) { c.Objects[0].Position = &arkit.Vector{X: 51} },
		"far-y":              func(c *arkit.Content) { c.Objects[0].Position = &arkit.Vector{Y: 51} },
		"far-z":              func(c *arkit.Content) { c.Objects[0].Position = &arkit.Vector{Z: -51} },
		"destination":        func(c *arkit.Content) { c.Objects[0].Destination = strings.Repeat("/", 4097) },
		"too-many": func(c *arkit.Content) {
			c.Objects = nil
			for i := 0; i <= arkit.MaxObjects; i++ {
				c.Objects = append(c.Objects, arkit.Object{ID: fmt.Sprintf("o%d", i), Title: "O", Shape: arkit.Cone, Size: 0.1, Color: "#000000"})
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := valid()
			change(&c)
			if _, err := arkit.Block("scene", c); err == nil {
				t.Fatal("invalid content accepted")
			}
		})
	}
	c := valid()
	c.Objects = nil
	for i := 0; i < arkit.MaxObjects; i++ {
		c.Objects = append(c.Objects, arkit.Object{ID: fmt.Sprintf("o%d", i), Title: "O", Shape: arkit.Pyramid, Size: 2, Color: "#000000", Position: &arkit.Vector{X: -50, Y: 50}, Destination: "/detail"})
	}
	block, err = arkit.Block("scene", c)
	mustErr(t, err)
	mustErr(t, registry.ValidateComponent(block))
	block.Destinations["object.o0"] = "/forged"
	if err := registry.ValidateComponent(block); err == nil {
		t.Fatal("forged destination accepted")
	}
	delete(block.Destinations, "object.o0")
	if err := registry.ValidateComponent(block); err == nil {
		t.Fatal("missing destination accepted")
	}
	if _, err := arkit.Block("scene", arkit.Content{LightEstimation: true}); err != nil {
		t.Fatal("empty tracking scene rejected:", err)
	}
	if _, err := arkit.Block("bad/id", valid()); err == nil {
		t.Fatal("invalid component ID accepted")
	}
	renamed, err := arkit.Block("scene", valid())
	mustErr(t, err)
	renamed.Name = "gofastr.maps/v1"
	if err := arkit.Definition().ValidateComponent(renamed); err == nil {
		t.Fatal("component with another name accepted")
	}
}

func TestIOSOnlyNegotiation(t *testing.T) {
	definition := arkit.Definition()
	mustErr(t, definition.Manifest.Validate())
	mustErrIf(t, definition.Manifest.Name != arkit.Name || !definition.Manifest.HasIOS() || definition.Manifest.HasWebView() || definition.Manifest.Android != nil,
		"unexpected adapter")
	block, _ := arkit.Block("scene", valid())
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{definition}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "AR", Components: []extension.Component{block}}, nil
	}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail"}, nil
	}})
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	base := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
	for _, renderer := range []string{"android", "webview"} {
		hello := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: renderer, Capabilities: base}})
		if hello.Error != nil {
			t.Fatal(hello.Error)
		}
		if opened := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"}); opened.Error == nil {
			t.Fatal("unsupported AR scene opened on", renderer)
		}
	}
	base[arkit.Name] = nativeui.SupportAvailable
	hello := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{Minimum: 1, Maximum: 1, Renderer: "uikit", Capabilities: base}})
	if hello.Error != nil {
		t.Fatal(hello.Error)
	}
	if opened := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"}); opened.Error != nil {
		t.Fatal(opened.Error)
	}
}

func TestLibraryContract(t *testing.T) {
	extensiontest.Check(t, arkit.Definition())
}

func TestGalleryARUI(t *testing.T) {
	if os.Getenv("GOFASTR_IOS_UITEST") != "1" {
		t.Skip("set GOFASTR_IOS_UITEST=1 for simulator UI acceptance")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS")
	}
	if _, err := exec.LookPath("xcodebuild"); err != nil {
		t.Skip("requires Xcode")
	}
	device := os.Getenv("GOFASTR_IOS_DEVICE")
	mustErrIf(t, device == "", "GOFASTR_IOS_DEVICE must name a booted simulator UDID")
	output := os.Getenv("GOFASTR_IOS_UITEST_OUT")
	mustErrIf(t, output == "", "GOFASTR_IOS_UITEST_OUT must name an output directory outside the repository")
	output, err := filepath.Abs(output)
	mustErr(t, err)
	root, err := filepath.Abs("../..")
	mustErr(t, err)
	if relative, err := filepath.Rel(root, output); err != nil || !(relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))) {
		t.Fatal("output must be outside the repository")
	}
	output = filepath.Join(output, "arkit")
	mustErr(t, os.MkdirAll(output, 0755))
	run := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOWORK=off")
		data, err := cmd.CombinedOutput()
		t.Logf("%s: %s", name, data)
		mustErrf(t, err, "%s", name)
	}
	run("go", "run", "./cmd/gofastr-native", "build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "./examples/gallery/gallerynative", "--out", output)
	run("xcrun", "simctl", "install", device, filepath.Join(output, "Gallerynative.app"))
	run("xcodebuild", "test", "-project", "extension/arkit/uitest/ARKitUITests.xcodeproj", "-scheme", "ARKitUITests", "-destination", "platform=iOS Simulator,id="+device, "-parallel-testing-enabled", "NO", "-collect-test-diagnostics", "never", "-derivedDataPath", filepath.Join(output, "DerivedData"), "-resultBundlePath", filepath.Join(output, "ARKit.xcresult"), "CODE_SIGNING_ALLOWED=NO")
	run("xcrun", "simctl", "io", device, "screenshot", filepath.Join(output, "ar-screen.png"))
}
