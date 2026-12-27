package maps_test

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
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

func valid() maps.Content {
	return maps.Content{Pins: []maps.Pin{{ID: "one", Title: "<Plain text>", Latitude: 90, Longitude: -180, Destination: "/detail"}}}
}

func TestValidation(t *testing.T) {
	for _, length := range []int{64, 65} {
		content := valid()
		content.Pins[0].ID = strings.Repeat("p", length)
		block, err := maps.Block("map", content)
		if length == 65 {
			mustErrIf(t, err == nil, "overlong pin ID accepted")
			continue
		}
		mustErr(t, err)
		registry, err := extension.New(maps.Definition())
		mustErr(t, err)
		mustErr(t, registry.ValidateComponent(block))
	}
	for name, change := range map[string]func(*maps.Content){
		"empty":                func(c *maps.Content) { c.Pins = nil },
		"latitude":             func(c *maps.Content) { c.Pins[0].Latitude = 91 },
		"longitude":            func(c *maps.Content) { c.Pins[0].Longitude = -181 },
		"nan":                  func(c *maps.Content) { c.Pins[0].Latitude = math.NaN() },
		"infinity":             func(c *maps.Content) { c.Pins[0].Longitude = math.Inf(1) },
		"id":                   func(c *maps.Content) { c.Pins[0].ID = "../bad" },
		"duplicate":            func(c *maps.Content) { c.Pins = append(c.Pins, c.Pins[0]) },
		"title":                func(c *maps.Content) { c.Pins[0].Title = strings.Repeat("x", 257) },
		"untitled-destination": func(c *maps.Content) { c.Pins[0].Title = "" },
		"subtitle":             func(c *maps.Content) { c.Pins[0].Subtitle = "bad\x00text" },
		"region":               func(c *maps.Content) { c.Region = &maps.Region{LatitudeDelta: 0, LongitudeDelta: 1} },
		"delta":                func(c *maps.Content) { c.Region = &maps.Region{LatitudeDelta: 181, LongitudeDelta: 361} },
		"region-coordinate":    func(c *maps.Content) { c.Region = &maps.Region{Latitude: 91, LatitudeDelta: 1, LongitudeDelta: 1} },
		"too-many":             func(c *maps.Content) { c.Pins = make([]maps.Pin, 201) },
	} {
		t.Run(name, func(t *testing.T) {
			c := valid()
			change(&c)
			if _, err := maps.Block("map", c); err == nil {
				t.Fatal("invalid content accepted")
			}
		})
	}
	if _, err := maps.Block("map", maps.Content{Region: &maps.Region{Latitude: -90, Longitude: 180, LatitudeDelta: 180, LongitudeDelta: 360}}); err != nil {
		t.Fatal(err)
	}
	registry, err := extension.New(maps.Definition())
	mustErr(t, err)
	c := valid()
	c.Pins = nil
	for i := 0; i < 200; i++ {
		c.Pins = append(c.Pins, maps.Pin{ID: fmt.Sprintf("p%d", i), Title: "Place", Destination: "/detail"})
	}
	block, err := maps.Block("map", c)
	mustErr(t, err)
	mustErr(t, registry.ValidateComponent(block))
	block.Destinations["pin.p0"] = "/forged"
	if err := registry.ValidateComponent(block); err == nil {
		t.Fatal("forged destination accepted")
	}
	c = valid()
	c.Pins[0].Title = ""
	c.Pins[0].Destination = ""
	if _, err := maps.Block("map", c); err != nil {
		t.Fatal("untitled non-navigable pin rejected:", err)
	}
}

func TestRouteValidation(t *testing.T) {
	for name, change := range map[string]func(*maps.Content){
		"no region or pins": func(c *maps.Content) { c.Pins = nil },
		"empty ID":          func(c *maps.Content) { c.Route.ID = "" },
		"unsafe ID":         func(c *maps.Content) { c.Route.ID = "../bad" },
		"long ID":           func(c *maps.Content) { c.Route.ID = strings.Repeat("r", 65) },
		"no points":         func(c *maps.Content) { c.Route.Points = nil },
		"one point":         func(c *maps.Content) { c.Route.Points = c.Route.Points[:1] },
		"too many points":   func(c *maps.Content) { c.Route.Points = make([]maps.Coordinate, maps.MaxRoutePoints+1) },
		"latitude":          func(c *maps.Content) { c.Route.Points[0].Latitude = -90.1 },
		"longitude":         func(c *maps.Content) { c.Route.Points[1].Longitude = 180.1 },
		"nan":               func(c *maps.Content) { c.Route.Points[0].Latitude = math.NaN() },
		"infinity":          func(c *maps.Content) { c.Route.Points[1].Longitude = math.Inf(1) },
	} {
		t.Run(name, func(t *testing.T) {
			c := valid()
			c.Route = &maps.Route{ID: "route", Points: []maps.Coordinate{{}, {}}}
			change(&c)
			if _, err := maps.Block("places", c); err == nil {
				t.Fatal("invalid route accepted")
			}
		})
	}
	registry, err := extension.New(maps.Definition())
	mustErr(t, err)
	c := valid()
	c.Route = &maps.Route{ID: strings.Repeat("r", 64), Points: make([]maps.Coordinate, maps.MaxRoutePoints)}
	c.Route.Points[0] = maps.Coordinate{Latitude: -90, Longitude: -180}
	c.Route.Points[1] = maps.Coordinate{Latitude: 90, Longitude: 180}
	block, err := maps.Block("places", c)
	mustErr(t, err)
	c.Route.Points[1].Latitude = 100
	mustErrf(t, registry.ValidateComponent(block), "maximum-size route was rejected or mutated")
	mustErrIf(t, len(block.Destinations) != 1 || block.Destinations["pin.one"] != "/detail", "route affected pin events: %v", block.Destinations)
	for _, point := range []string{
		`null`, `{}`, `{"latitude":0}`, `{"longitude":0}`,
		`{"latitude":null,"longitude":0}`, `{"latitude":"0","longitude":0}`,
		`{"latitude":0,"longitude":0,"altitude":4}`, `{"latitude":91,"longitude":0}`,
	} {
		raw := block
		raw.Payload = `{"region":{"latitudeDelta":1,"longitudeDelta":1},"route":{"id":"route","points":[{"latitude":0,"longitude":0},` + point + `]}}`
		raw.Destinations = nil
		if err := registry.ValidateComponent(raw); err == nil {
			t.Errorf("accepted invalid wire point %s", point)
		}
	}
}

func TestMapNegotiation(t *testing.T) {
	definition := maps.Definition()
	mustErr(t, definition.Manifest.Validate())
	mustErrIf(t, !definition.Manifest.HasIOS() || !definition.Manifest.HasWebView() || definition.Manifest.Android == nil, "unexpected adapter")
	content := valid()
	content.Route = &maps.Route{ID: "one", Points: []maps.Coordinate{{Latitude: 89}, {Latitude: 90}}}
	block, err := maps.Block("map", content)
	mustErr(t, err)
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{definition}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Map", Components: []extension.Component{block}}, nil
	}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail"}, nil
	}})
	mustErr(t, err)
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	mustErr(t, err)
	for _, test := range []struct {
		name, renderer string
		available      bool
		routeOverlay   bool
	}{
		{"android with route overlay", "android", true, true},
		{"android with map only", "android", true, false},
		{"android without provider", "android", false, false},
		{"ios with map only", "uikit", true, false},
		{"webview", "webview", false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			capabilities := map[nativeui.Capability]nativeui.Support{nativeui.CapabilityNavigation: nativeui.SupportAvailable, nativeui.CapabilityEditor: nativeui.SupportAvailable}
			if test.available {
				capabilities[maps.Name] = nativeui.SupportAvailable
			}
			var operations map[nativeui.Capability][]string
			if test.routeOverlay {
				operations = map[nativeui.Capability][]string{maps.Name: {maps.RouteOverlayOperation}}
			}
			hello := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "hello", Hello: &nativeui.Hello{
				Minimum: 1, Maximum: 1, Renderer: test.renderer, Capabilities: capabilities, Operations: operations,
			}})
			if hello.Error != nil {
				t.Fatal(hello.Error)
			}
			if got := hello.Contract.OperationSupport(maps.Name, maps.RouteOverlayOperation); (got == nativeui.SupportAvailable) != test.routeOverlay {
				t.Fatalf("route overlay support = %q", got)
			}
			opened := runtime.Handle(context.Background(), nativeui.Command{Version: 1, Kind: "open", Connection: hello.Connection, Route: "/"})
			if !test.available {
				mustErrIf(t, opened.Error == nil, "unsupported map opened")
				return
			}
			mustErrIf(t, opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1, "configured map failed to open: %+v", opened)
			if got := opened.Screen.Components[0].Destinations["pin.one"]; got != "/detail" {
				t.Fatalf("pin.one routes to %q", got)
			}
		})
	}
}

func TestAndroidRasterTileFetchPolicy(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	source, err := os.ReadFile("RasterMap.java")
	mustErr(t, err)
	section := func(start, end string) string {
		t.Helper()
		_, after, found := strings.Cut(string(source), start)
		body, _, ended := strings.Cut(after, end)
		mustErrIf(t, !found || !ended, "raster policy section missing: %s", start)
		return start + body
	}
	constants := section("    private static final int TILE_SIZE", "    private static final int WORKERS")
	load := section("    private Bitmap load(", "    private final class TileCanvas")
	fixture, err := os.ReadFile(filepath.Join("testdata", "RasterTileTest.java"))
	mustErr(t, err)
	path := filepath.Join(t.TempDir(), "RasterTileTest.java")
	program := strings.Replace(string(fixture), "    // Production policy", constants+load, 1)
	mustErr(t, os.WriteFile(path, []byte(program), 0o600))
	if output, err := exec.Command(java, path).CombinedOutput(); err != nil {
		t.Fatalf("raster tile fixture: %v\n%s", err, output)
	}
}

func TestAndroidMapPresentation(t *testing.T) {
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
	if output, err := exec.Command(javac, "--release", "11", "-d", classes, "MapPresentation.java", "MapViewport.java", filepath.Join("testdata", "MapPresentationTest.java")).CombinedOutput(); err != nil {
		t.Fatalf("compile map and doubles: %v\n%s", err, output)
	}
	output, err := exec.Command(java, "-cp", classes, "dev.gofastr.maps.MapPresentationTest").CombinedOutput()
	mustErrIf(t, err != nil, "run map against doubles: %v\n%s", err, output)
	t.Logf("%s", output)
}

func TestGalleryMapUI(t *testing.T) {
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
	run("go", "run", "./cmd/gofastr-native", "build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "./examples/gallery/gallerynative", "--location", "--location-usage", "Show your position on the map.", "--out", output)
	run("xcrun", "simctl", "install", device, filepath.Join(output, "Gallerynative.app"))
	run("xcrun", "simctl", "privacy", device, "grant", "location", "dev.gofastr.gallerynative")
	run("xcrun", "simctl", "location", device, "set", "37.765,-122.435")
	run("xcodebuild", "test", "-project", "extension/maps/uitest/MapsUITests.xcodeproj", "-scheme", "MapsUITests", "-destination", "platform=iOS Simulator,id="+device, "-parallel-testing-enabled", "NO", "-collect-test-diagnostics", "never", "-derivedDataPath", filepath.Join(output, "DerivedData"), "-resultBundlePath", filepath.Join(output, "Maps.xcresult"), "CODE_SIGNING_ALLOWED=NO")
	run("xcrun", "simctl", "io", device, "screenshot", filepath.Join(output, "map-screen.png"))
}
