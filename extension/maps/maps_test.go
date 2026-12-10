package maps_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func valid() maps.Content {
	return maps.Content{Pins: []maps.Pin{{ID: "one", Title: "<Plain text>", Latitude: 90, Longitude: -180, Destination: "/detail"}}}
}

func TestValidation(t *testing.T) {
	for _, length := range []int{64, 65} {
		content := valid()
		content.Pins[0].ID = strings.Repeat("p", length)
		block, err := maps.Block("map", content)
		if length == 65 {
			if err == nil {
				t.Fatal("overlong pin ID accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		registry, err := extension.New(maps.Definition())
		if err != nil {
			t.Fatal(err)
		}
		if err := registry.ValidateComponent(block); err != nil {
			t.Fatal(err)
		}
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
	if err != nil {
		t.Fatal(err)
	}
	c := valid()
	c.Pins = nil
	for i := 0; i < 200; i++ {
		c.Pins = append(c.Pins, maps.Pin{ID: fmt.Sprintf("p%d", i), Title: "Place", Destination: "/detail"})
	}
	block, err := maps.Block("map", c)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.ValidateComponent(block); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	c := valid()
	c.Route = &maps.Route{ID: strings.Repeat("r", 64), Points: make([]maps.Coordinate, maps.MaxRoutePoints)}
	c.Route.Points[0] = maps.Coordinate{Latitude: -90, Longitude: -180}
	c.Route.Points[1] = maps.Coordinate{Latitude: 90, Longitude: 180}
	block, err := maps.Block("places", c)
	if err != nil {
		t.Fatal(err)
	}
	c.Route.Points[1].Latitude = 100
	if err := registry.ValidateComponent(block); err != nil {
		t.Fatalf("maximum-size route was rejected or mutated: %v", err)
	}
	if len(block.Destinations) != 1 || block.Destinations["pin.one"] != "/detail" {
		t.Fatalf("route affected pin events: %v", block.Destinations)
	}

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
	if err := definition.Manifest.Validate(); err != nil {
		t.Fatal(err)
	}
	if !definition.Manifest.HasIOS() || !definition.Manifest.HasWebView() || definition.Manifest.Android == nil {
		t.Fatal("unexpected adapter")
	}
	content := valid()
	content.Route = &maps.Route{ID: "one", Points: []maps.Coordinate{{Latitude: 89}, {Latitude: 90}}}
	block, err := maps.Block("map", content)
	if err != nil {
		t.Fatal(err)
	}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{definition}, nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Map", Components: []extension.Component{block}}, nil
	}}, nativeui.Route{Path: "/detail", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
		return nativeui.Screen{Title: "Detail"}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	runtime, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}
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
			capabilities := map[nativeui.Capability]nativeui.Support{
				nativeui.CapabilityNavigation: nativeui.SupportAvailable,
				nativeui.CapabilityEditor:     nativeui.SupportAvailable,
			}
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
				if opened.Error == nil {
					t.Fatal("unsupported map opened")
				}
				return
			}
			if opened.Error != nil || opened.Screen == nil || len(opened.Screen.Components) != 1 {
				t.Fatalf("configured map failed to open: %+v", opened)
			}
			if got := opened.Screen.Components[0].Destinations["pin.one"]; got != "/detail" {
				t.Fatalf("pin.one routes to %q", got)
			}
		})
	}
}
