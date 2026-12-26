//gofastr:test-reads render/android/ render/ios/

package canvas_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/canvas"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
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

func TestContract(t *testing.T) {
	definition := canvas.Definition()
	extensiontest.Check(t, definition)
	if problems := extensionlint.Errors(extensionlint.Static(definition.Manifest, definition.Assets)); len(problems) != 0 {
		t.Fatalf("extensionlint: %v", problems)
	}
	manifest := definition.Manifest
	mustErrIf(t, manifest.Name != canvas.Name || manifest.Kind != extension.ComponentKind || manifest.API != extension.APIVersion, "manifest = %+v", manifest)
	mustErrIf(t, !manifest.HasIOS() || manifest.Android == nil || !manifest.HasWebView(), "expected iOS, Android and WebView adapters")
}

func rich() canvas.Scene {
	return canvas.NewScene(200, 200).
		WithFit("contain").
		WithMinHeight(120).
		WithLabel("Speed 72 percent").
		WithBackground(canvas.LinearGradient(0, 0, 0, 200, canvas.At(0, "#0F172A"), canvas.At(1, "#1E293BCC"))).
		AddLayer(
			canvas.NewLayer("track", canvas.Circle(100, 100, 80).Stroked("#334155", 14),
				canvas.Ellipse(100, 186, 60, 6).FilledWith(canvas.RadialGradient(100, 186, 60, canvas.At(0, "#00000066"), canvas.At(1, "#00000000"))),
			),
			canvas.NewLayer("ring", canvas.Arc(100, 100, 80, -90, 270, true).Stroked("#38BDF8", 14).Cap("round").Trim(0, 0.72).
				WithShadow(canvas.Shadow{Color: "#38BDF8", Blur: 8, Opacity: canvas.Float(0.6)}),
			).Animated(canvas.Stroke(0, 0.72, 900)),
			canvas.NewLayer("needle", canvas.Polygon(canvas.Point{X: 98, Y: 100}, canvas.Point{X: 100, Y: 34}, canvas.Point{X: 102, Y: 100}).Filled("#F43F5E"),
				canvas.Circle(100, 100, 6).Filled("#F8FAFC"),
			).Rotated(40).Pivot(100, 100).Animated(canvas.Spring(0.5)),
			canvas.NewLayer("spinner",
				canvas.Path(canvas.MoveTo(170, 20), canvas.QuadTo(180, 10, 190, 20), canvas.CubicTo(195, 25, 185, 35, 180, 30), canvas.LineTo(170, 20), canvas.Close()).
					Filled("#FACC15").Stroked("#A16207", 1).Join("round"),
			).Pivot(180, 22).Animated(canvas.Spin(1200)),
			canvas.NewLayer("badge", canvas.RoundRect(10, 10, 48, 24, 8).Filled("#22C55E").WithOpacity(0.9),
				canvas.Text("LIVE", 34, 22, 11).Weighted("bold").Aligned("center").Filled("#FFFFFF"),
			).Animated(canvas.Pulse(1, 1.08, 900)),
			canvas.NewLayer("card", canvas.Rect(150, 150, 40, 40).Filled("#6366F1").Join("bevel")).Clipped(150, 150, 40, 30).Animated(canvas.FlipY(0, 180, 600)),
			canvas.NewLayer("label", canvas.Text("72", 100, 110, 36).Weighted("heavy").Aligned("center").TabularDigits(), canvas.Line(60, 140, 140, 140).Stroked("#64748B", 1).Cap("square"),
				canvas.Polyline(canvas.Point{X: 60, Y: 150}, canvas.Point{X: 100, Y: 145}, canvas.Point{X: 140, Y: 150}).Stroked("#64748B", 1),
			).Faded(0.95).Scaled(1, 1).Offset(0, 2),
		).
		AddHitRegion("details", 20, 20, 160, 160, "Open speed details").
		AddHitRegion("badge", 10, 10, 48, 24, "Live status")
}

func destinations() map[string]string {
	return map[string]string{"details": "/speed", "badge": "/status"}
}

func TestRichSceneRoundTrip(t *testing.T) {
	scene := rich()
	block, err := canvas.Block("meter", scene, destinations())
	mustErr(t, err)
	registry, err := extension.New(canvas.Definition())
	mustErr(t, err)
	mustErr(t, registry.ValidateComponent(block))
	var decoded canvas.Scene
	mustErr(t, extension.DecodeComponent(block.Payload, &decoded))
	mustErrIf(t, !reflect.DeepEqual(decoded, scene), "round trip changed the scene\nwant %+v\ngot  %+v", scene, decoded)
	mustErrIf(t, !reflect.DeepEqual(block.Destinations, destinations()), "destinations = %v", block.Destinations)
	unknown := block
	unknown.Payload = strings.Replace(block.Payload, `"width":200`, `"width":200,"script":"x"`, 1)
	if err := registry.ValidateComponent(unknown); err == nil {
		t.Fatal("unknown payload field accepted")
	}
	forged := block
	forged.Destinations = map[string]string{"details": "/speed", "badge": "/status", "extra": "/elsewhere"}
	if err := registry.ValidateComponent(forged); err == nil {
		t.Fatal("destination without a hit region accepted")
	}
	missing := block
	missing.Destinations = map[string]string{"details": "/speed"}
	if err := registry.ValidateComponent(missing); err == nil {
		t.Fatal("hit region without a destination accepted")
	}
	renamed := block
	renamed.Name = "gofastr.other/v1"
	if err := canvas.Definition().ValidateComponent(renamed); err == nil {
		t.Fatal("foreign component name accepted")
	}
}

func TestStaticSceneWithoutRegions(t *testing.T) {
	scene := canvas.NewScene(24, 24).WithLabel("Settings").AddLayer(canvas.NewLayer("icon", canvas.Circle(12, 12, 9).Stroked("#111827", 2)))
	block, err := canvas.Block("icon", scene, nil)
	mustErr(t, err)
	mustErrIf(t, len(block.Destinations) != 0, "destinations = %v", block.Destinations)
	scene.AccessibilityLabel = ""
	if _, err := canvas.Block("icon", scene, nil); err == nil {
		t.Fatal("unlabelled scene without hit regions accepted")
	}
}

func TestColor(t *testing.T) {
	for value, want := range map[string]bool{
		"#000000": true, "#abcdef": true, "#ABCDEF80": true,
		"": false, "#fff": false, "000000": false, "#00000": false, "#0000000": false,
		"#GGGGGG": false, "#12345678 ": false, "red": false, "#ffffff\x00": false,
	} {
		if got := canvas.Color(value); got != want {
			t.Errorf("Color(%q) = %v", value, got)
		}
	}
}

func TestValidation(t *testing.T) {
	for name, change := range map[string]func(*canvas.Scene){
		"zero width":      func(s *canvas.Scene) { s.Width = 0 },
		"huge height":     func(s *canvas.Scene) { s.Height = 10001 },
		"nan width":       func(s *canvas.Scene) { s.Width = math.NaN() },
		"fit":             func(s *canvas.Scene) { s.Fit = "fill" },
		"min height":      func(s *canvas.Scene) { s.MinHeight = -1 },
		"label control":   func(s *canvas.Scene) { s.AccessibilityLabel = "bad\x00label" },
		"no layers":       func(s *canvas.Scene) { s.Layers = nil },
		"too many layers": func(s *canvas.Scene) { s.Layers = layers(65, 1) },
		"too many shapes": func(s *canvas.Scene) { s.Layers = layers(2, 257) },
		"too many regions": func(s *canvas.Scene) {
			for len(s.HitRegions) < canvas.MaxHitRegions+1 {
				s.HitRegions = append(s.HitRegions, canvas.HitRegion{Key: "details", W: 1, H: 1, Label: "Details"})
			}
		},
		"duplicate layer":   func(s *canvas.Scene) { s.Layers[1].ID = s.Layers[0].ID },
		"unsafe layer ID":   func(s *canvas.Scene) { s.Layers[0].ID = "../track" },
		"long layer ID":     func(s *canvas.Scene) { s.Layers[0].ID = strings.Repeat("l", 65) },
		"background colour": func(s *canvas.Scene) { s.Background = &canvas.Fill{Color: "#12"} },
		"background both": func(s *canvas.Scene) {
			s.Background = &canvas.Fill{Color: "#000000", Gradient: &canvas.Gradient{Kind: "linear", X2: 1, Stops: []canvas.Stop{canvas.At(0, "#000000"), canvas.At(1, "#FFFFFF")}}}
		},
		"fill hex":       func(s *canvas.Scene) { s.Layers[2].Shapes[0].Fill.Color = "#F43F5Z" },
		"stroke hex":     func(s *canvas.Scene) { s.Layers[0].Shapes[0].Stroke = "rgb(0,0,0)" },
		"shadow hex":     func(s *canvas.Scene) { s.Layers[1].Shapes[0].Shadow.Color = "#38BDF" },
		"stop hex":       func(s *canvas.Scene) { s.Background.Gradient.Stops[0].Color = "#0F172" },
		"one stop":       func(s *canvas.Scene) { s.Background.Gradient.Stops = s.Background.Gradient.Stops[:1] },
		"too many stops": func(s *canvas.Scene) { s.Background.Gradient.Stops = make([]canvas.Stop, 9) },
		"falling stops": func(s *canvas.Scene) {
			s.Background.Gradient.Stops[0].Offset = 0.9
			s.Background.Gradient.Stops[1].Offset = 0.1
		},
		"gradient kind":       func(s *canvas.Scene) { s.Background.Gradient.Kind = "conic" },
		"degenerate linear":   func(s *canvas.Scene) { s.Background.Gradient.Y2 = 0 },
		"radial no radius":    func(s *canvas.Scene) { s.Layers[0].Shapes[1].Fill.Gradient.R = 0 },
		"shape kind":          func(s *canvas.Scene) { s.Layers[0].Shapes[0].Kind = "star" },
		"stray field":         func(s *canvas.Scene) { s.Layers[0].Shapes[0].W = 10 },
		"negative radius":     func(s *canvas.Scene) { s.Layers[0].Shapes[0].R = -1 },
		"infinite coordinate": func(s *canvas.Scene) { s.Layers[0].Shapes[0].CX = math.Inf(1) },
		"far coordinate":      func(s *canvas.Scene) { s.Layers[0].Shapes[0].CX = 1e6 },
		"no paint":            func(s *canvas.Scene) { s.Layers[2].Shapes[1].Fill = nil },
		"width without color": func(s *canvas.Scene) { s.Layers[0].Shapes[0].Stroke = "" },
		"line fill only": func(s *canvas.Scene) {
			s.Layers[6].Shapes[1].Stroke, s.Layers[6].Shapes[1].StrokeWidth = "", 0
			s.Layers[6].Shapes[1].Fill = &canvas.Fill{Color: "#000000"}
		},
		"line cap":         func(s *canvas.Scene) { s.Layers[1].Shapes[0].LineCap = "arrow" },
		"line join":        func(s *canvas.Scene) { s.Layers[3].Shapes[0].LineJoin = "sharp" },
		"stroke end":       func(s *canvas.Scene) { s.Layers[1].Shapes[0].StrokeEnd = canvas.Float(1.5) },
		"stroke order":     func(s *canvas.Scene) { s.Layers[1].Shapes[0].StrokeStart = canvas.Float(0.8) },
		"shape opacity":    func(s *canvas.Scene) { s.Layers[4].Shapes[0].Opacity = canvas.Float(-0.1) },
		"shadow opacity":   func(s *canvas.Scene) { s.Layers[1].Shapes[0].Shadow.Opacity = canvas.Float(2) },
		"roundrect radius": func(s *canvas.Scene) { s.Layers[4].Shapes[0].Radius = 0 },
		"one point":        func(s *canvas.Scene) { s.Layers[2].Shapes[0].Points = s.Layers[2].Shapes[0].Points[:1] },
		"too many points":  func(s *canvas.Scene) { s.Layers[2].Shapes[0].Points = make([]canvas.Point, 257) },
		"path start":       func(s *canvas.Scene) { s.Layers[3].Shapes[0].Commands[0].Op = "L" },
		"path op":          func(s *canvas.Scene) { s.Layers[3].Shapes[0].Commands[1].Op = "A" },
		"path stray":       func(s *canvas.Scene) { s.Layers[3].Shapes[0].Commands[0].X2 = 4 },
		"close stray":      func(s *canvas.Scene) { s.Layers[3].Shapes[0].Commands[4].X = 4 },
		"too many commands": func(s *canvas.Scene) {
			path := &s.Layers[3].Shapes[0]
			for len(path.Commands) <= canvas.MaxPathCommands {
				path.Commands = append(path.Commands, canvas.LineTo(1, 1))
			}
		},
		"too many gradient stops": func(s *canvas.Scene) {
			gradient := &canvas.Gradient{Kind: "linear", X2: 1}
			for i := 0; i <= canvas.MaxStops; i++ {
				gradient.Stops = append(gradient.Stops, canvas.At(float64(i)/canvas.MaxStops, "#000000"))
			}
			s.Layers[5].Shapes[0].Fill = &canvas.Fill{Gradient: gradient}
		},
		"empty text":   func(s *canvas.Scene) { s.Layers[6].Shapes[0].Text = "" },
		"long text":    func(s *canvas.Scene) { s.Layers[6].Shapes[0].Text = strings.Repeat("9", 257) },
		"text control": func(s *canvas.Scene) { s.Layers[6].Shapes[0].Text = "7\n2" },
		"font size":    func(s *canvas.Scene) { s.Layers[6].Shapes[0].FontSize = 0 },
		"weight":       func(s *canvas.Scene) { s.Layers[6].Shapes[0].Weight = "black" },
		"align":        func(s *canvas.Scene) { s.Layers[6].Shapes[0].Align = "justify" },
		"text gradient": func(s *canvas.Scene) {
			s.Layers[6].Shapes[0].Fill = &canvas.Fill{Gradient: &canvas.Gradient{Kind: "radial", R: 1, Stops: []canvas.Stop{canvas.At(0, "#000000"), canvas.At(1, "#FFFFFF")}}}
		},
		"text stroke":        func(s *canvas.Scene) { s.Layers[6].Shapes[0].Stroke, s.Layers[6].Shapes[0].StrokeWidth = "#000000", 1 },
		"text on rect":       func(s *canvas.Scene) { s.Layers[5].Shapes[0].Text = "x" },
		"clockwise on rect":  func(s *canvas.Scene) { s.Layers[5].Shapes[0].Clockwise = true },
		"layer opacity":      func(s *canvas.Scene) { s.Layers[6].Opacity = canvas.Float(1.1) },
		"layer scale":        func(s *canvas.Scene) { s.Layers[6].ScaleX = canvas.Float(101) },
		"layer rotation":     func(s *canvas.Scene) { s.Layers[6].RotationDeg = math.NaN() },
		"clip size":          func(s *canvas.Scene) { s.Layers[5].Clip.W = 0 },
		"animation kind":     func(s *canvas.Scene) { s.Layers[3].Animation.Kind = "wobble" },
		"animation duration": func(s *canvas.Scene) { s.Layers[3].Animation.DurationMs = 5 },
		"animation long":     func(s *canvas.Scene) { s.Layers[3].Animation.DurationMs = 60001 },
		"animation repeat":   func(s *canvas.Scene) { s.Layers[3].Animation.RepeatCount = -2 },
		"spin property":      func(s *canvas.Scene) { s.Layers[3].Animation.Property = "scale" },
		"spin damping":       func(s *canvas.Scene) { s.Layers[3].Animation.Damping = 0.5 },
		"pulse property":     func(s *canvas.Scene) { s.Layers[4].Animation.Property = "color" },
		"pulse opacity":      func(s *canvas.Scene) { s.Layers[4].Animation.Property = "opacity" },
		"spring to":          func(s *canvas.Scene) { s.Layers[2].Animation.To = 1 },
		"spring repeat":      func(s *canvas.Scene) { s.Layers[2].Animation.RepeatCount = -1 },
		"spring damping":     func(s *canvas.Scene) { s.Layers[2].Animation.Damping = 1.5 },
		"spring property":    func(s *canvas.Scene) { s.Layers[2].Animation.Property = "opacity" },
		"spring bare from":   func(s *canvas.Scene) { s.Layers[2].Animation.From = 0.5 },
		"stroke fraction":    func(s *canvas.Scene) { s.Layers[1].Animation.To = 2 },
		"region key":         func(s *canvas.Scene) { s.HitRegions[0].Key = "bad key" },
		"region size":        func(s *canvas.Scene) { s.HitRegions[0].W = 0 },
		"region label":       func(s *canvas.Scene) { s.HitRegions[0].Label = "" },
		"region nan":         func(s *canvas.Scene) { s.HitRegions[0].X = math.NaN() },
		"missing region":     func(s *canvas.Scene) { s.HitRegions = s.HitRegions[:1] },
		"undeclared region": func(s *canvas.Scene) {
			s.HitRegions = append(s.HitRegions, canvas.HitRegion{Key: "more", W: 1, H: 1, Label: "More"})
		},
	} {
		t.Run(name, func(t *testing.T) {
			scene := rich()
			change(&scene)
			_, err := canvas.Block("meter", scene, destinations())
			mustErrIf(t, err == nil, "invalid scene accepted")
			t.Log(err)
		})
	}
	if _, err := canvas.Block("../meter", rich(), destinations()); err == nil {
		t.Fatal("unsafe component ID accepted")
	}
	if _, err := canvas.Block("meter", rich(), map[string]string{"details": "/speed", "badge": strings.Repeat("x", 4097)}); err == nil {
		t.Fatal("overlong destination accepted")
	}
}

func layers(count, shapes int) []canvas.Layer {
	result := make([]canvas.Layer, count)
	for i := range result {
		result[i] = canvas.Layer{ID: fmt.Sprintf("l%d", i)}
		for j := 0; j < shapes; j++ {
			result[i].Shapes = append(result[i].Shapes, canvas.Rect(0, 0, 1, 1).Filled("#000000"))
		}
	}
	return result
}

func TestLimitsAreInclusive(t *testing.T) {
	scene := canvas.NewScene(100, 100).WithLabel("Grid")
	scene.Layers = layers(canvas.MaxLayers, canvas.MaxShapes/canvas.MaxLayers)
	points := make([]canvas.Point, canvas.MaxPoints)
	scene.Layers[0].Shapes[0] = canvas.Polygon(points...).Filled("#000000")
	commands := []canvas.PathCmd{canvas.MoveTo(0, 0)}
	for len(commands) < canvas.MaxPathCommands {
		commands = append(commands, canvas.LineTo(1, 1))
	}
	scene.Layers[1].Shapes[0] = canvas.Path(commands...).Stroked("#000000", 1)
	scene.Layers[2].Animation = &canvas.Animation{Kind: canvas.AnimationPulse, Property: "opacity", From: 1, To: 0.2, RepeatCount: -1, AutoReverse: true, DurationMs: 60000}
	scene.Layers[3].Animation = &canvas.Animation{Kind: canvas.AnimationSpring, Property: "scale", From: 0, Damping: 1, DurationMs: 16}
	scene.Layers[4].Animation = &canvas.Animation{Kind: canvas.AnimationSpin, RepeatCount: canvas.MaxRepeatCount}
	for i := 0; i < canvas.MaxHitRegions; i++ {
		scene = scene.AddHitRegion(fmt.Sprintf("r%d", i), 0, 0, 1, 1, "Cell")
	}
	routes := map[string]string{}
	for i := 0; i < canvas.MaxHitRegions; i++ {
		routes[fmt.Sprintf("r%d", i)] = "/cell"
	}
	block, err := canvas.Block("grid", scene, routes)
	mustErr(t, err)
	registry, err := extension.New(canvas.Definition())
	mustErr(t, err)
	mustErr(t, registry.ValidateComponent(block))
}

func TestBuildersDoNotShareSlices(t *testing.T) {
	base := canvas.NewScene(10, 10).WithLabel("Base").AddLayer(canvas.NewLayer("a", canvas.Rect(0, 0, 1, 1).Filled("#000000")))
	one := base.AddLayer(canvas.NewLayer("b", canvas.Rect(0, 0, 1, 1).Filled("#000000")))
	two := base.AddLayer(canvas.NewLayer("c", canvas.Rect(0, 0, 1, 1).Filled("#000000")))
	if one.Layers[1].ID != "b" || two.Layers[1].ID != "c" || len(base.Layers) != 1 {
		t.Fatalf("builder aliasing: %v %v %v", base.Layers, one.Layers, two.Layers)
	}
}

func TestWebViewAdapterRuns(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node unavailable")
	}
	first, err := canvas.Block("meter", rich(), destinations())
	mustErr(t, err)
	next := rich()
	next.Layers[2].RotationDeg = 120
	next.Layers[1].Animation = canvas.Stroke(0.72, 0.9, 600)
	second, err := canvas.Block("meter", next, destinations())
	mustErr(t, err)
	snapshot := func(component extension.Component) map[string]any {
		return map[string]any{"payload": component.Payload, "destinations": component.Destinations}
	}
	cycle := canvas.Cycle([]string{"First frame", "", "Final frame"}, 72, true, true)
	reduced, err := canvas.Block("still", canvas.NewScene(100, 100).WithLabel("Result").
		AddLayer(canvas.NewLayer("text", canvas.Text("Original text", 10, 20, 12).Filled("#FFFFFF")).Animated(cycle)), nil)
	mustErr(t, err)
	thinned := canvas.NewScene(200, 200).AddLayer(canvas.NewLayer("dot", canvas.Circle(100, 100, 10).Filled("#22C55E"))).
		AddHitRegion("badge", 10, 10, 48, 24, "Live status, updated")
	third, err := canvas.Block("meter", thinned, map[string]string{"badge": "/status"})
	mustErr(t, err)
	duplicateBase := canvas.NewScene(200, 200).
		AddLayer(canvas.NewLayer("dot", canvas.Circle(100, 100, 10).Filled("#22C55E")))
	duplicateScenes := []canvas.Scene{
		duplicateBase.
			AddHitRegion("badge", 10, 10, 48, 24, "First shortcut").
			AddHitRegion("badge", 80, 10, 48, 24, "Second shortcut").
			AddHitRegion("details", 10, 50, 48, 24, "Details"),
		duplicateBase.
			AddHitRegion("details", 10, 50, 48, 24, "Details").
			AddHitRegion("badge", 10, 10, 48, 24, "First shortcut").
			AddHitRegion("badge", 100, 10, 48, 24, "Updated second shortcut"),
	}
	var duplicateSnapshots []map[string]any
	for _, scene := range duplicateScenes {
		component, err := canvas.Block("meter", scene, destinations())
		mustErr(t, err)
		duplicateSnapshots = append(duplicateSnapshots, snapshot(component))
	}
	fixture, err := json.Marshal(map[string]any{
		"first": snapshot(first), "second": snapshot(second), "third": snapshot(third),
		"reduced": snapshot(reduced), "duplicates": duplicateSnapshots,
	})
	mustErr(t, err)
	path := filepath.Join(t.TempDir(), "fixture.json")
	mustErr(t, os.WriteFile(path, fixture, 0o600))
	output, err := exec.Command(node, filepath.Join("testdata", "mount.cjs"), "canvas.js", path).CombinedOutput()
	mustErrIf(t, err != nil, "run WebView adapter: %v\n%s", err, output)
	var result struct {
		Capability     string         `json:"capability"`
		Calls          map[string]int `json:"calls"`
		Opened         []string       `json:"opened"`
		RanFirst       int            `json:"ranFirst"`
		RanSecond      int            `json:"ranSecond"`
		StillAnimating bool           `json:"stillAnimating"`
		Buttons        []string       `json:"buttons"`
		Aspect         string         `json:"aspect"`
		Detached       bool           `json:"detached"`
		Backing        []int          `json:"backing"`
		ReducedText    []string       `json:"reducedText"`
		ReducedFrames  int            `json:"reducedFrames"`
		Native         bool           `json:"native"`
		Outline        string         `json:"outline"`
		KeptOnUpdate   bool           `json:"keptOnUpdate"`
		SurfaceLabeled struct {
			Role, Label, Hidden string
		} `json:"surfaceLabeled"`
		SurfaceUnlabeled struct {
			Role   *string
			Hidden string
		} `json:"surfaceUnlabeled"`
		Third struct {
			Labels   []string
			SameNode bool
			Removed  bool
			Focused  bool
		} `json:"third"`
		Duplicates struct {
			Counts  []int
			Labels  []string
			Reused  bool
			Focused bool
			Moved   bool
			Removed bool
			Opened  []string
		} `json:"duplicates"`
	}
	mustErrf(t, json.Unmarshal(output, &result), "decode %s", output)
	mustErrLogIf(t, result.Capability != "available", "capability = %q", result.Capability)
	for _, call := range []string{"fill", "stroke", "fillText", "clip", "createLinearGradient", "createRadialGradient", "rotate", "scale"} {
		if result.Calls[call] == 0 {
			t.Errorf("never called %s: %v", call, result.Calls)
		}
	}
	mustErrLogIf(t, !reflect.DeepEqual(result.Opened, []string{"details"}), "opened = %v", result.Opened)
	mustErrLogIf(t, !reflect.DeepEqual(result.Buttons, []string{"Open speed details", "Live status"}), "hit region labels = %v", result.Buttons)
	mustErrLogIf(t, result.RanFirst != 240 || result.RanSecond != 240 || !result.StillAnimating,
		"frames = %d, %d, animating = %v", result.RanFirst, result.RanSecond, result.StillAnimating)
	mustErrLogIf(t, result.Aspect != "200 / 200" || !result.Detached || !reflect.DeepEqual(result.Backing, []int{960, 720}),
		"layout = %q, detached = %v, backing = %v", result.Aspect, result.Detached, result.Backing)
	mustErrLogIf(t, !result.Native || result.Outline != "-3px", "hit regions native = %v, outline offset = %q", result.Native, result.Outline)
	mustErrLogIf(t, !result.KeptOnUpdate, "update replaced the focused hit region button")
	if !reflect.DeepEqual(result.Third.Labels, []string{"Live status, updated"}) || !result.Third.SameNode || !result.Third.Removed || !result.Third.Focused {
		t.Errorf("relabel and removal = %+v", result.Third)
	}
	duplicates := result.Duplicates
	mustErrLogIf(t, !slices.Equal(duplicates.Counts, []int{3, 3, 3, 1}) || !slices.Equal(duplicates.Labels, []string{"Details", "First shortcut", "Updated second shortcut"}) ||
		!duplicates.Reused || !duplicates.Focused || !duplicates.Moved || !duplicates.Removed || !slices.Equal(duplicates.Opened, []string{"badge", "badge"}),
		"duplicate hit region updates = %+v", duplicates)
	if result.SurfaceLabeled.Role != "img" || result.SurfaceLabeled.Label != "Speed 72 percent" || result.SurfaceLabeled.Hidden != "" {
		t.Errorf("labeled surface = %+v", result.SurfaceLabeled)
	}
	if result.SurfaceUnlabeled.Role != nil || result.SurfaceUnlabeled.Hidden != "true" {
		t.Errorf("unlabeled surface role = %v, aria-hidden = %q", result.SurfaceUnlabeled.Role, result.SurfaceUnlabeled.Hidden)
	}
	mustErrLogIf(t, len(result.ReducedText) == 0 || slices.ContainsFunc(result.ReducedText, func(s string) bool { return s != "Final frame" }) || result.ReducedFrames > 1,
		"reduced motion drew %q with %d frames, want only the final frame", result.ReducedText, result.ReducedFrames)
}

func TestDashedAndCycleAnimationsValidate(t *testing.T) {
	spin := &canvas.Animation{
		Kind:           canvas.AnimationSpin,
		From:           0,
		To:             720,
		DurationMs:     860,
		Easing:         "decelerate",
		ScalePeak:      1.18,
		IdleDurationMs: 28000,
		Trigger:        "roll-1",
	}
	cyc := canvas.Cycle([]string{"4", "17", "9", "20"}, 78, true, true)
	cyc.Trigger = "roll-1"
	cyc.TickHaptic = "light"
	cyc.EndHaptic = "success"
	scene := canvas.NewScene(200, 200).
		WithLabel("Animated die").
		AddLayer(canvas.NewLayer("ring", canvas.Circle(100, 100, 70).Stroked("#F59E0B", 4).Dashed(5, 5)).Animated(spin)).
		AddLayer(canvas.NewLayer("val", canvas.Text("20", 100, 100, 48).Weighted("heavy").Aligned("center").Filled("#FFFFFF")).Animated(cyc))
	if _, err := canvas.Block("die", scene, nil); err != nil {
		t.Fatalf("Block dashed+cycle: %v", err)
	}
	badDash := canvas.NewScene(100, 100).WithLabel("Bad").AddLayer(canvas.NewLayer("l", canvas.Circle(50, 50, 20).Stroked("#FFFFFF", 2).Dashed(-1, 5)))
	if _, err := canvas.Block("bad", badDash, nil); err == nil {
		t.Fatalf("expected error for negative dash segment")
	}
}

func TestCanvasDashAndAnimationBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		anim canvas.Animation
		want string
	}{
		{"negative delay", canvas.Animation{Kind: canvas.AnimationSpin, DelayMs: -1}, "delayMs"},
		{"oversized delay", canvas.Animation{Kind: canvas.AnimationSpin, DelayMs: 10001}, "delayMs"},
		{"trigger", canvas.Animation{Kind: canvas.AnimationSpin, Trigger: strings.Repeat("a", 65)}, "trigger"},
		{"easing", canvas.Animation{Kind: canvas.AnimationSpin, Easing: "bounce"}, "unknown easing"},
		{"scale peak", canvas.Animation{Kind: canvas.AnimationSpin, ScalePeak: 3.01}, "scalePeak"},
		{"idle time", canvas.Animation{Kind: canvas.AnimationSpin, IdleDurationMs: 499}, "idleDurationMs"},
		{"empty cycle", canvas.Animation{Kind: canvas.AnimationCycle}, "cycle requires"},
		{"cycle count", canvas.Animation{Kind: canvas.AnimationCycle, Frames: make([]string, 33)}, "cycle requires"},
		{"cycle frame", canvas.Animation{Kind: canvas.AnimationCycle, Frames: []string{strings.Repeat("a", 65)}}, "cycle frame exceeds"},
		{"cycle step", canvas.Animation{Kind: canvas.AnimationCycle, Frames: []string{"A"}, StepMs: 2001}, "stepMs"},
		{"opacity count", canvas.Animation{Kind: canvas.AnimationCycle, OpacityFrames: make([]float64, 33)}, "opacityFrames"},
		{"opacity value", canvas.Animation{Kind: canvas.AnimationCycle, OpacityFrames: []float64{1.01}}, "opacityFrames"},
		{"opacity step", canvas.Animation{Kind: canvas.AnimationCycle, OpacityFrames: []float64{1}, StepMs: 15}, "stepMs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layer := canvas.NewLayer("dial", canvas.Text("0", 50, 50, 12).Filled("#FFFFFF")).Animated(&tc.anim)
			scene := canvas.NewScene(100, 100).WithLabel("Dial").AddLayer(layer)
			if _, err := canvas.Block("dial", scene, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
		})
	}
	for name, pattern := range map[string][]float64{
		"dash count": {1, 1, 1, 1, 1, 1, 1, 1, 1, 1},
		"odd dash":   {1, 2, 3},
	} {
		t.Run(name, func(t *testing.T) {
			shape := canvas.Circle(50, 50, 20).Stroked("#FFFFFF", 2).Dashed(pattern...)
			scene := canvas.NewScene(100, 100).WithLabel("Ring").AddLayer(canvas.NewLayer("ring", shape))
			if _, err := canvas.Block("ring", scene, nil); err == nil || !strings.Contains(err.Error(), "lineDash") {
				t.Errorf("got %v, want lineDash error", err)
			}
		})
	}
}

func TestAndroidCanvasAnimationOnJVM(t *testing.T) {
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	body, err := os.ReadFile("GofastrCanvas.java")
	mustErr(t, err)
	methods := func(start, end string) string {
		_, tail, ok := strings.Cut(string(body), start)
		section, _, complete := strings.Cut(tail, end)
		mustErrIf(t, !ok || !complete, "missing Java source between %q and %q", start, end)
		return start + section
	}
	source := `import java.util.Map;

class CanvasAnimationFixture {
    static class JSONException extends Exception {
        JSONException(String message) { super(message); }
    }
    static class JSONObject {
        final Map<String, Object> values;
        JSONObject(Map<String, Object> values) { this.values = values; }
        String getString(String key) { return (String) values.get(key); }
        String optString(String key, String fallback) { return (String) values.getOrDefault(key, fallback); }
        int optInt(String key, int fallback) { return ((Number) values.getOrDefault(key, fallback)).intValue(); }
        double optDouble(String key, double fallback) { return ((Number) values.getOrDefault(key, fallback)).doubleValue(); }
        boolean optBoolean(String key) { return Boolean.TRUE.equals(values.get(key)); }
        JSONArray optJSONArray(String key) { return (JSONArray) values.get(key); }
    }
    static class JSONArray {
        final Object[] values;
        JSONArray(Object... values) { this.values = values; }
        int length() { return values.length; }
        String getString(int index) { return (String) values[index]; }
        double optDouble(int index, double fallback) { return ((Number) values[index]).doubleValue(); }
    }
    static void check(boolean result, String message) {
        if (!result) throw new AssertionError(message);
    }
    public static void main(String[] args) throws Exception {
        Animation cycle = new Animation(new JSONObject(Map.of("kind", "cycle", "delayMs", 50, "stepMs", 100,
            "frames", new JSONArray("START", "", "LAND"), "opacityFrames", new JSONArray(1.0, 0.5, 0.0))));
        boolean[] live = {false};
        check(cycle.cycleFrame(40, live).equals("START") && live[0], "delay must retain first text frame");
        check(cycle.cycleFrame(150, live).equals(""), "empty intermediate text frame was skipped");
        check(cycle.opacityFrame(150, live, false) == 0.5, "wrong intermediate opacity");
        check(cycle.finalCycleFrame().equals("LAND"), "reduce motion must use final text frame");
        check(cycle.opacityFrame(0, live, true) == 0.0, "reduce motion must use final opacity");
        live[0] = false;
        check(cycle.cycleFrame(350, live).equals("LAND") && !live[0], "completed text cycle must stop");
        check(cycle.opacityFrame(350, live, false) == 0.0 && !live[0], "completed opacity cycle must stop");

        Animation spin = new Animation(new JSONObject(Map.of("kind", "spin", "delayMs", 100,
            "durationMs", 1000, "scalePeak", 1.2, "idleDurationMs", 2000)));
        check(spin.value(99, live) == 0.0, "spin started before delay");
        check(Math.abs(spin.swellScale(500) - 1.2) < 0.000001, "spin did not reach peak scale");
        live[0] = false;
        check(spin.value(2100, live) == 540.0 && live[0] && spin.endless(), "idle spin stopped after the finite spin");
        check(spin.swellScale(2100) == 1.0, "idle spin retained the peak scale");
    }
` + methods("    static double finite(", "    static final class Fill") +
		methods("    static final class Animation", "    static final class Rest") + "}\n"
	path := filepath.Join(t.TempDir(), "CanvasAnimationFixture.java")
	mustErr(t, os.WriteFile(path, []byte(source), 0o600))
	if output, err := exec.Command(java, path).CombinedOutput(); err != nil {
		t.Fatalf("canvas animation JVM fixture: %v\n%s", err, output)
	}
}

func TestAndroidAdapterCompilesAgainstSDK(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	jar := androidJar()
	if jar == "" {
		t.Skip("Android SDK platform android.jar unavailable")
	}
	renderer := filepath.Join("..", "..", "render", "android")
	args := []string{"--release", "11", "-encoding", "UTF-8", "-Xlint:all", "-Xlint:-options", "-Werror",
		"-classpath", jar, "-d", t.TempDir(),
		filepath.Join(renderer, "ExtensionHost.java"), filepath.Join(renderer, "Extensions.java"), "GofastrCanvas.java"}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("javac against %s: %v\n%s", filepath.Base(filepath.Dir(jar)), err, output)
	}
}

func androidJar() string {
	var roots []string
	for _, name := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := os.Getenv(name); value != "" {
			roots = append(roots, value)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		roots = append(roots, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	for _, root := range roots {
		jars, _ := filepath.Glob(filepath.Join(root, "platforms", "android-*", "android.jar"))
		if len(jars) > 0 {
			return jars[len(jars)-1]
		}
	}
	return ""
}

func TestIOSAdapterCompilesAgainstSDK(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("slow: typechecks the UIKit renderer")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires macOS and Xcode")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "CanvasCatalog.swift")
	mustErr(t, os.WriteFile(catalog, []byte("func installCanvas() { MobileComponentExtensions.install([GofastrCanvasComponent.self]) }\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "prepare UIKit simulator renderer")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, catalog, "GofastrCanvas.swift"); err != nil {
		t.Fatalf("compile UIKit adapter with renderer: %v", err)
	}
}

func TestCanvasUIKitAccessibility(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("slow: compiles the UIKit renderer")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit checks require macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Xcode unavailable")
	}
	interactive, err := canvas.Block("meter", rich(), destinations())
	mustErr(t, err)
	static, err := canvas.Block("icon", canvas.NewScene(24, 24).WithLabel("Settings").
		AddLayer(canvas.NewLayer("icon", canvas.Circle(12, 12, 9).Stroked("#111827", 2))), nil)
	mustErr(t, err)
	dir := t.TempDir()
	fixture := filepath.Join(dir, "fixture.json")
	data, err := json.Marshal(map[string]string{"interactive": interactive.Payload, "static": static.Payload})
	mustErr(t, err)
	mustErr(t, os.WriteFile(fixture, data, 0o600))
	const program = `import UIKit

@main
enum CanvasAccessibilityChecks {
    static func animated(_ layer: CALayer) -> Bool {
        if !(layer.animationKeys() ?? []).isEmpty { return true }
        return (layer.sublayers ?? []).contains(where: animated)
    }

    static func main() throws {
        let fixture = try JSONDecoder().decode([String: String].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        var reduced = true
        var emitted: [String] = []
        let canvas = try GofastrCanvasView(payload: fixture["interactive"]!, emit: { emitted.append($0) })
        canvas.reducesMotion = { reduced }
        let host = canvas.view
        host.frame = CGRect(x: 0, y: 0, width: 200, height: 200)
        host.layoutIfNeeded()

        // A summary image, then one button per hit region in visual reading order
        // (matching Full Keyboard Access Tab order: badge at (10,10) precedes details at (20,20)).
        precondition(!host.isAccessibilityElement, "a scene with hit regions must be a container")
        guard let elements = host.accessibilityElements, elements.count == 3,
              let summary = elements[0] as? UIAccessibilityElement,
              let badge = elements[1] as? UIButton, let details = elements[2] as? UIButton else {
            fatalError("elements = \(String(describing: host.accessibilityElements))")
        }
        precondition(summary.accessibilityLabel == "Speed 72 percent" && summary.accessibilityTraits == .image, "summary image")
        precondition(summary.accessibilityFrameInContainerSpace == host.bounds, "summary frame")
        precondition(details.isAccessibilityElement && details.accessibilityTraits.contains(.button), "region traits")
        precondition(details.accessibilityLabel == "Open speed details" && badge.accessibilityLabel == "Live status", "region labels")
        precondition(details.accessibilityIdentifier == "native.canvas.region.details", "region id")
        precondition(badge.accessibilityIdentifier == "native.canvas.region.badge", "badge id")
        precondition(details.frame == CGRect(x: 20, y: 20, width: 160, height: 160), "details frame = \(details.frame)")
        precondition(badge.frame == CGRect(x: 10, y: 10, width: 48, height: 24), "badge frame = \(badge.frame)")
        // Subviews stay in declaration z-order so the later badge sits above details for touches.
        precondition(host.subviews.last === badge, "later overlapping region must stay on top in z-order")
        // Full Keyboard Access (Space/Return) sends .primaryActionTriggered; VoiceOver calls accessibilityActivate().
        details.sendActions(for: .primaryActionTriggered)
        precondition(emitted == ["details"], "primaryActionTriggered must emit the region key, got \(emitted)")
        precondition(badge.accessibilityActivate() && emitted == ["details", "badge"], "accessibilityActivate must emit the region key, got \(emitted)")

        // Updating with the same region keys reuses the UIButton instances so keyboard focus survives.
        try canvas.update(payload: fixture["interactive"]!, emit: { emitted.append($0) })
        guard let updatedElements = host.accessibilityElements, updatedElements.count == 3,
              let updatedBadge = updatedElements[1] as? UIButton, let updatedDetails = updatedElements[2] as? UIButton else {
            fatalError("updated elements = \(String(describing: host.accessibilityElements))")
        }
        precondition(updatedBadge === badge && updatedDetails === details, "region buttons must be reused across updates")

        // Region frames follow the fitted scene when the view resizes.
        host.frame = CGRect(x: 0, y: 0, width: 400, height: 400)
        host.layoutIfNeeded()
        precondition(details.frame == CGRect(x: 40, y: 40, width: 320, height: 320), "resized frame = \(details.frame)")
        precondition(summary.accessibilityFrameInContainerSpace == host.bounds, "resized summary frame")

        // Animations follow the Reduce Motion setting as it changes.
        precondition(!animated(host.layer), "no animation may run under Reduce Motion")
        reduced = false
        NotificationCenter.default.post(name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
        precondition(animated(host.layer), "animations must resume when Reduce Motion turns off")
        reduced = true
        NotificationCenter.default.post(name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)
        precondition(!animated(host.layer), "animations must stop when Reduce Motion turns on")

        canvas.dispose()
        details.sendActions(for: .primaryActionTriggered)
        _ = details.accessibilityActivate()
        precondition(emitted == ["details", "badge"] && host.accessibilityElements == nil, "a disposed canvas must not emit")
        NotificationCenter.default.post(name: UIAccessibility.reduceMotionStatusDidChangeNotification, object: nil)

        // A static scene is one labeled image.
        let still = try GofastrCanvasView(payload: fixture["static"]!, emit: { _ in })
        precondition(still.view.isAccessibilityElement && still.view.accessibilityLabel == "Settings", "static label")
        precondition(still.view.accessibilityTraits == .image && still.view.accessibilityElements == nil, "static traits")
        print("PASS: canvas accessibility")
    }
}
`
	runCanvasCatalyst(t, dir, program, fixture)
}

func runCanvasCatalyst(t *testing.T, dir, program string, arguments ...string) {
	t.Helper()
	spec, err := swiftcheck.MacCatalystSpec(t, swiftcheck.SourcesFromFS(t, renderios.Sources))
	if err != nil {
		t.Skipf("macOS SDK unavailable: %v", err)
	}
	contents := filepath.Join(dir, "CanvasChecks.app", "Contents")
	mustErr(t, os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700))
	const info = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>dev.gofastr.canvas-checks</string>
<key>CFBundleExecutable</key><string>CanvasChecks</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`
	mustErr(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0o600))
	checks := filepath.Join(dir, "CanvasChecks.swift")
	mustErr(t, os.WriteFile(checks, []byte(program), 0o600))
	executable := filepath.Join(contents, "MacOS", "CanvasChecks")
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	pre, err := swiftcheck.Prepare(ctx, t, spec)
	mustErrf(t, err, "compile canvas UIKit check")
	mustErrf(t, pre.LinkExecutable(ctx, dir, executable, true, nil, "GofastrCanvas.swift", checks), "compile canvas UIKit check")
	run, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	output, err := exec.CommandContext(run, executable, arguments...).CombinedOutput()
	mustErrIf(t, err != nil, "run canvas UIKit check: %v\n%s", err, output)
	mustErrIf(t, !strings.Contains(string(output), "PASS: canvas accessibility"), "unexpected output: %s", output)
}

func TestCanvasAccessibilitySourceContracts(t *testing.T) {
	t.Parallel()
	read := func(name string) string {
		data, err := os.ReadFile(name)
		mustErr(t, err)
		return string(data)
	}
	require := func(name, source string, tokens ...string) {
		for _, token := range tokens {
			mustErrLogIf(t, !strings.Contains(source, token), "%s no longer contains %q", name, token)
		}
	}
	java := read("GofastrCanvas.java")
	require("GofastrCanvas.java", java, `info.setClassName("android.widget.Button")`, `info.setClassName("android.widget.ImageView")`,
		"view.setImportantForAccessibility(IMPORTANT_FOR_ACCESSIBILITY_YES)",
		"view.setFocusable(true)",
		"view.setClickable(true)",
		`host.identifyView(view, "native.canvas.region." + key)`,
		"!ValueAnimator.areAnimatorsEnabled()",
		"ValueAnimator.registerDurationScaleChangeListener",
		"ValueAnimator.unregisterDurationScaleChangeListener",
	)
	require("GofastrCanvas.java animator scale lifecycle", strings.Join(strings.Fields(java), " "), "void dispose() { disposed = true; unwatchAnimatorScale();",
		"void onAttachedToWindow() { super.onAttachedToWindow(); watchAnimatorScale();",
		"void onDetachedFromWindow() { unwatchAnimatorScale();",
		"listener = scale -> post(() -> { if (disposed) return; if (!suspended) play(); invalidate();",
	)
	swift := read("GofastrCanvas.swift")
	if got := strings.Count(swift, "UIAccessibility.isReduceMotionEnabled"); got != 1 {
		t.Errorf("GofastrCanvas.swift must read Reduce Motion only through reducesMotion, found %d direct reads", got)
	}
	require("GofastrCanvas.swift", swift, "NotificationCenter.default.removeObserver(self, name: UIAccessibility.reduceMotionStatusDidChangeNotification",
		"button.accessibilityTraits = .button",
		".primaryActionTriggered",
		"override func accessibilityActivate() -> Bool",
	)
	require("GofastrCanvas.swift Reduce Motion observer", strings.Join(strings.Fields(swift), " "),
		"NotificationCenter.default.addObserver(self, selector: #selector(reduceMotionStatusDidChange), name: UIAccessibility.reduceMotionStatusDidChangeNotification",
	)
	js := read("canvas.js")
	require("canvas.js", js, "(prefers-reduced-motion: reduce)", "document.createElement('button')", "button.setAttribute('aria-label', region.label)",
		"surface.setAttribute('role', 'img')",
		"surface.setAttribute('aria-hidden', 'true')",
	)
}
