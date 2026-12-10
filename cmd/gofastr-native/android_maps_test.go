package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/maps"
)

const testMapProvider = `{"tiles":"https://tiles.example.org/{z}/{x}/{y}.png","maxZoom":20,"attribution":"Example tiles","attributionURL":"https://tiles.example.org/credits"}`

func TestAndroidMapProviderConfig(t *testing.T) {
	if _, err := parseAndroidTileProvider([]byte(testMapProvider)); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ from, to string }{
		{"https://tiles.example.org/{z}", "http://tiles.example.org/{z}"},
		{"https://tiles.example.org/{z}", "https://{z}.example.org"},
		{"https://tiles.example.org/{z}", "https://user@tiles.example.org/{z}"},
		{"{y}.png", "0.png?y={y}"},
		{"{y}.png", "{y}.png#part"},
		{"{y}.png", "{y}.png?again={y}"},
		{`"maxZoom":20`, `"maxZoom":23`},
		{`"maxZoom":20`, `"maxZoom":20,"maxSize":10`},
		{"Example tiles", ""},
		{"https://tiles.example.org/credits", "http://tiles.example.org/credits"},
	} {
		if _, err := parseAndroidTileProvider([]byte(strings.Replace(testMapProvider, test.from, test.to, 1))); err == nil {
			t.Errorf("accepted replacement %q", test.to)
		}
	}
	if _, err := configureAndroidMaps(app{AndroidMapConfig: "provider.json"}); err == nil {
		t.Error("allowed a provider with no Go map extension")
	}
	for _, test := range []struct{ platform, renderer string }{{"ios-sim", "native"}, {"android-emu", "webview"}} {
		if err := validateDeviceFeatures(app{AndroidMapConfig: "provider.json", Renderer: test.renderer}, test.platform); err == nil {
			t.Errorf("allowed maps configuration for %s/%s", test.platform, test.renderer)
		}
	}
}

func TestAndroidMapsCompileAgainstSDKAndGeneratedBindings(t *testing.T) {
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	const pkg = "github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	application, err := newApp(pkg, "gallerynative", "dev.gofastr.galleryqa", "Gallery", "")
	if err != nil {
		t.Fatal(err)
	}
	application.Renderer = "native"
	a := application.forAndroid(sdk.api)
	r := &runner{ctx: context.Background(), out: io.Discard}
	a.Extensions, err = discoverPlatformExtensions(r, pkg, "android")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	defaultSources, err := prepareAndroidHost(r, a, dir)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := os.ReadFile(defaultSources[len(defaultSources)-1])
	if err != nil || bytes.Contains(catalog, []byte(maps.Name)) {
		t.Fatalf("default catalog includes maps: %s, %v", catalog, err)
	}
	for _, source := range defaultSources {
		if filepath.Base(source) == "GofastrMaps.java" {
			t.Fatal("default host copied the maps adapter")
		}
	}

	a.AndroidMapConfig = filepath.Join(dir, "provider.json")
	if err := os.WriteFile(a.AndroidMapConfig, []byte(testMapProvider), 0600); err != nil {
		t.Fatal(err)
	}
	dir, sources := androidHostSources(t, &a)
	classes := filepath.Join(dir, "classes")
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", sdk.androidJar, "-d", classes}, sources...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile maps with generated bindings: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(classes, "dev", "gofastr", "maps", "GofastrMaps.class")); err != nil {
		t.Fatalf("maps adapter was not compiled: %v", err)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil || bytes.Contains(manifest, []byte("ACCESS_COARSE_LOCATION")) || bytes.Contains(manifest, []byte("ACCESS_FINE_LOCATION")) {
		t.Fatal("maps alone added location permissions", err)
	}
}
