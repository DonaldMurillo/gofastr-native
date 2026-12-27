package chart_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/examples/customcomponent/chart"
	"github.com/DonaldMurillo/gofastr-native/extension"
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

func sample() chart.Series {
	return chart.Series{Unit: "km", Points: []chart.Point{
		{ID: "flat", Label: "Café loop", Value: 0}, {ID: "hill", Label: "Summit", Value: 22},
	}}
}

func TestContract(t *testing.T) {
	extensiontest.Check(t, chart.Definition())
	registry, err := extension.New(chart.Definition())
	mustErr(t, err)
	block, err := sample().Block("rides", "/week/1")
	mustErr(t, err)
	mustErr(t, registry.ValidateComponent(block))
	if strings.Contains(block.Payload, "/week") || block.Destinations["flat"] != "/week/1/flat" {
		t.Fatal(block)
	}
	for name, breakIt := range map[string]func(*extension.Component){
		"unknown field": func(c *extension.Component) {
			c.Payload = strings.Replace(c.Payload, `"value":0`, `"value":0,"url":"/"`, 1)
		},
		"missing zero": func(c *extension.Component) { c.Payload = strings.Replace(c.Payload, `,"value":0`, "", 1) },
		"trailing":     func(c *extension.Component) { c.Payload += "{}" },
		"extra key":    func(c *extension.Component) { c.Destinations["other"] = "/week/1/other" },
		"missing key":  func(c *extension.Component) { delete(c.Destinations, "flat") },
		"swapped":      func(c *extension.Component) { c.Destinations["hill"] = c.Destinations["flat"] },
		"mixed series": func(c *extension.Component) { c.Destinations["hill"] = "/week/2/hill" },
	} {
		t.Run(name, func(t *testing.T) {
			bad, _ := sample().Block("rides", "/week/1")
			breakIt(&bad)
			if err := registry.ValidateComponent(bad); err == nil {
				t.Fatal("accepted invalid component")
			}
		})
	}
}

func TestBounds(t *testing.T) {
	for _, prefix := range []string{"", "/", "https://example.com", "//host", "/a/../b", "/a?b"} {
		if _, err := sample().Block("rides", prefix); err == nil {
			t.Errorf("accepted %q", prefix)
		}
	}
	for name, edit := range map[string]func(*chart.Series){
		"empty": func(s *chart.Series) { s.Points = nil },
		"too many": func(s *chart.Series) {
			for i := range 23 {
				s.Points = append(s.Points, chart.Point{ID: fmt.Sprint(i), Label: "Walk"})
			}
		},
		"duplicate":     func(s *chart.Series) { s.Points[0].ID = "hill" },
		"route":         func(s *chart.Series) { s.Points[0].ID = "../hill" },
		"negative":      func(s *chart.Series) { s.Points[0].Value = -1 },
		"overflow":      func(s *chart.Series) { s.Points[0].Value = 1_000_001 },
		"invalid UTF-8": func(s *chart.Series) { s.Unit = "\xff" },
		"empty unit":    func(s *chart.Series) { s.Unit = " " },
		"empty label":   func(s *chart.Series) { s.Points[0].Label = " " },
		"control":       func(s *chart.Series) { s.Points[0].Label = "a\nb" },
		"long label":    func(s *chart.Series) { s.Points[0].Label = strings.Repeat("a", 129) },
	} {
		s := sample()
		edit(&s)
		if _, err := s.Block("rides", "/week"); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestIndependentInstancesAndTypedSelection(t *testing.T) {
	s := sample()
	a, err := s.Block("a", "/one")
	mustErr(t, err)
	calls := 0
	callback := s.OnSelect(func(_ context.Context, p chart.Point) (nativeui.Screen, error) {
		calls++
		if p != sample().Points[0] {
			t.Fatal(p)
		}
		return nativeui.Screen{Title: p.Label, Text: "First ride"}, nil
	})
	s.Points[0].Value = 75
	b, err := s.Block("b", "/two")
	mustErr(t, err)
	if a.Payload == b.Payload || a.Destinations["flat"] != "/one/flat" {
		t.Fatal(a, b)
	}
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{chart.Definition()},
		nativeui.Route{Path: "/", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Compare", Components: []extension.Component{a, b}}, nil
		}},
		nativeui.Route{Path: "/one/{point}", Screen: callback},
		nativeui.Route{Path: "/two/{point}", Screen: s.OnSelect(func(_ context.Context, p chart.Point) (nativeui.Screen, error) {
			return nativeui.Screen{Title: fmt.Sprint(p.Value), Text: "Second ride"}, nil
		})})
	mustErr(t, err)
	if _, err := app.Render(t.Context(), "/", nil); err != nil || calls != 0 {
		t.Fatal(err, calls)
	}
	for route, want := range map[string]string{a.Destinations["flat"]: "Café loop", b.Destinations["flat"]: "75"} {
		screen, err := app.Render(t.Context(), route, nil)
		if err != nil || screen.Title != want {
			t.Fatal(err, screen)
		}
	}
	if _, err := app.Render(t.Context(), "/one/unknown", nil); err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
	a.Destinations["flat"] = "/missing/flat"
	a.Destinations["hill"] = "/missing/hill"
	if _, err := app.Render(t.Context(), "/", nil); err == nil {
		t.Fatal("accepted unregistered destination")
	}
}

func BenchmarkFullChart(b *testing.B) {
	registry, err := extension.New(chart.Definition())
	mustErr(b, err)
	s := chart.Series{Unit: "km"}
	for i := range 24 {
		s.Points = append(s.Points, chart.Point{ID: fmt.Sprint(i), Label: strings.Repeat("a", 128), Value: i})
	}
	b.ReportAllocs()
	for b.Loop() {
		block, err := s.Block("rides", "/week")
		mustErr(b, err)
		mustErr(b, registry.ValidateComponent(block))
	}
}

func TestAndroidAdapter(t *testing.T) {
	for _, tool := range []string{"java", "javac"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("JDK unavailable")
		}
	}
	classes := t.TempDir()
	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", classes, "TrailChartFactory.java", "testdata/ChartTest.java"}
	files, err := os.ReadFile("testdata/android-stubs.txt")
	mustErr(t, err)
	for _, stub := range strings.Split(strings.ReplaceAll(string(files), "\r\n", "\n"), "\n--- ")[1:] {
		name, source, ok := strings.Cut(stub, "\n")
		mustErrIf(t, !ok || !filepath.IsLocal(name), "invalid stub %q", name)
		path := filepath.Join(classes, name)
		mustErr(t, os.WriteFile(path, []byte(source), 0600))
		args = append(args, path)
	}
	if out, err := exec.CommandContext(t.Context(), "javac", args...).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), "java", "-ea", "-cp", classes, "ChartTest").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
