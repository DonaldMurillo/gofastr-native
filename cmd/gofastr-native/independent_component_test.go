package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

// Resolve from the consuming module. A root-module import or a hand-built
// compiledExtension would skip the boundary this fixture is meant to test.
func TestIndependentComponent(t *testing.T) {
	const module = "github.com/DonaldMurillo/gofastr-native/examples/customcomponent"
	t.Chdir(filepath.Join("..", "..", "examples", "customcomponent"))
	t.Setenv("GOWORK", "off")
	t.Run("imports", func(t *testing.T) {
		imports, err := exec.CommandContext(t.Context(), "go", "list", "-f", "{{range .Imports}}{{println .}}{{end}}", "./chart", "./demo").CombinedOutput()
		if err != nil {
			t.Fatalf("list imports: %v\n%s", err, imports)
		}
		for _, path := range strings.Fields(string(imports)) {
			if strings.Contains(path, "/internal/") || strings.Contains(path, "/render/") || strings.Contains(path, "/cmd/") {
				t.Errorf("component or demo depends on implementation package %s", path)
			}
		}
	})
	t.Run("check", func(t *testing.T) {
		var out bytes.Buffer
		if code := extensionCommand(t.Context(), []string{"check", "--pkg", "./demo", "--java"}, &out, &out); code != 0 || !strings.Contains(out.String(), "PASS: 1 compiled extension(s)") {
			t.Fatalf("extension check: %d\n%s", code, out.String())
		}
		t.Log(out.String())
	})
	for _, target := range []string{"ios", "android"} {
		t.Run(target, func(t *testing.T) {
			r := &runner{ctx: t.Context(), out: io.Discard}
			definitions, err := discoverPlatformExtensions(r, "./demo", target)
			if err != nil {
				t.Fatal(err)
			}
			if len(definitions) != 1 || definitions[0].importPath != module+"/chart" || definitions[0].manifest.Kind != extension.ComponentKind {
				t.Fatalf("discovered %+v", definitions)
			}
			app, err := newApp(module+"/demo", "demo", "com.example.trailrides", "Trail rides", "")
			if err != nil {
				t.Fatal(err)
			}
			app.Renderer = "native"
			app.Extensions = definitions
			dir := t.TempDir()
			var sources []string
			var asset, install string
			switch target {
			case "ios":
				sources, err = prepareIOSHost(r, app.forIOS(), dir)
				asset = "TrailChart.swift"
				install = "MobileComponentExtensions.install([TrailChartFactory.self])"
			case "android":
				sources, err = prepareAndroidHost(r, app.forAndroid(36), dir)
				asset = "TrailChartFactory.java"
				install = `Extensions.install("com.example.trailchart/v1", new com.example.trailchart.TrailChartFactory());`
			}
			if err != nil {
				t.Fatal(err)
			}
			original, err := os.ReadFile(filepath.Join("chart", asset))
			if err != nil {
				t.Fatal(err)
			}
			var copied, registered int
			for _, path := range sources {
				content, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Equal(content, original) {
					copied++
				}
				registered += bytes.Count(content, []byte(install))
			}
			if copied != 1 || registered != 1 {
				t.Fatalf("%s: %d verbatim copies, %d registrations", asset, copied, registered)
			}
			if target == "ios" {
				t.Run("compile", func(t *testing.T) {
					if runtime.GOOS != "darwin" {
						t.Skip("UIKit requires macOS with Xcode")
					}
					if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
						t.Fatal(err)
					}
					baseSources := swiftcheck.SourcesFromFS(t, renderios.Sources)
					baseMap := make(map[string][]byte, len(baseSources))
					for _, s := range baseSources {
						baseMap[s.Name] = s.Data
					}
					// Only App.swift depends on generated Go bindings.
					var extras []string
					matched := 0
					for _, p := range sources[1:] {
						data, err := os.ReadFile(p)
						if err != nil {
							t.Fatal(err)
						}
						if want, ok := baseMap[filepath.Base(p)]; ok && bytes.Equal(data, want) {
							matched++
							continue
						}
						extras = append(extras, p)
					}
					if matched == len(baseSources) && len(extras) > 0 {
						pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpecWithMinIOS(minIOS, baseSources))
						if err != nil {
							t.Fatalf("compile UIKit renderer, catalog and chart: %v", err)
						}
						if err := pre.LinkLibrary(t.Context(), dir, filepath.Join(dir, "libTrailChecks.dylib"), nil, nil, extras...); err != nil {
							t.Fatalf("compile UIKit renderer, catalog and chart: %v", err)
						}
						return
					}
					sdk, err := swiftcheck.SDKPath("iphonesimulator")
					if err != nil {
						t.Fatal(err)
					}
					args := []string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-emit-library", "-module-name", "TrailChecks",
						"-target", simArch() + "-apple-ios" + minIOS + "-simulator", "-sdk", sdk,
						"-module-cache-path", swiftcheck.ModuleCache(t, "iphonesimulator"), "-o", filepath.Join(dir, "libTrailChecks.dylib")}
					if output, err := exec.CommandContext(t.Context(), "xcrun", append(args, sources[1:]...)...).CombinedOutput(); err != nil {
						t.Fatalf("compile UIKit renderer, catalog and chart: %v\n%s", err, output)
					}
				})
			}
		})
	}
}
