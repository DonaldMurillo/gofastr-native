package extension_test

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/photos"
)

func TestRegistryCopiesAssetsAndMetadata(t *testing.T) {
	definition := photos.Definition()
	registry, err := extension.New(definition)
	if err != nil {
		t.Fatal(err)
	}
	definition.Manifest.Capabilities[0] = "changed/v1"
	returned := registry.Definitions()
	returned[0].Manifest.IOS.Sources[0] = "changed.swift"
	content, _ := returned[0].Assets.ReadFile("photos.js")
	content[0] = 0
	current, _ := registry.Definitions()[0].Assets.ReadFile("photos.js")
	opened, err := returned[0].Assets.Open("photos.js")
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	read, err := io.ReadAll(opened)
	if err != nil || string(read) != string(current) {
		t.Fatal("copied assets do not implement the read-only FS contract", err)
	}
	if !registry.Allows("photos/v1") || registry.Allows("changed/v1") || current[0] == 0 || registry.Definitions()[0].Manifest.IOS.Sources[0] == "changed.swift" {
		t.Fatal("registry exposes mutable compiled registration")
	}
}

func TestRegistryRejectsInvalidRegistrationsAndOperations(t *testing.T) {
	definition := photos.Definition()
	if _, err := extension.New(definition, definition); err == nil {
		t.Fatal("duplicate accepted")
	}
	for _, mutate := range []func(*extension.Definition){
		func(value *extension.Definition) { value.Manifest.Name = "../injected/v1" },
		func(value *extension.Definition) { value.Manifest.IOS.Factory = "Injected.self);exit(0)//" },
		func(value *extension.Definition) { value.Manifest.IOS.Sources = []string{"../escape.swift"} },
		func(value *extension.Definition) { value.Manifest.IOS.Sources = []string{"photos.js"} },
		func(value *extension.Definition) { value.Manifest.WebView.Script = "https://remote/script.js" },
		func(value *extension.Definition) { value.Manifest.Capabilities = []string{"photos/v1", "photos/v1"} },
		func(value *extension.Definition) { value.Validate = nil },
		func(value *extension.Definition) { value.Assets = fstest.MapFS{} },
	} {
		candidate := photos.Definition()
		mutate(&candidate)
		if _, err := extension.New(candidate); err == nil {
			t.Fatal("invalid definition accepted")
		}
	}
	registry, _ := extension.New(photos.Definition())
	valid, _ := photos.Acquire(photos.Request{Title: "Photo", Source: photos.Library, MaxBytes: files.MaxBytes, MaxDimension: 2048})
	if capability, err := registry.Validate(*valid); err != nil || capability != "photos/v1" {
		t.Fatal(capability, err)
	}
	for _, operation := range []extension.FileOperation{
		{Name: "unregistered/v1", Payload: valid.Payload},
		{Name: valid.Name, Payload: strings.Repeat(" ", extension.MaxPayload+1)},
		{Name: valid.Name, Payload: valid.Payload + " {}"},
		{Name: valid.Name, Payload: `{"title":"Photo","source":"library","maxBytes":100,"maxDimension":20,"arbitrary":true}`},
	} {
		if _, err := registry.Validate(operation); err == nil {
			t.Fatal("invalid operation accepted")
		}
	}
	if err := registry.Accept(*valid, files.Document{Name: "fake.jpg", MediaType: "image/jpeg", Data: []byte("fake")}); err == nil {
		t.Fatal("extension result validator bypassed")
	}
}

func TestManifestCannotDisagreeWithEmbeddedRegistration(t *testing.T) {
	definition := photos.Definition()
	definition.Manifest.Capabilities = []string{"invented/v1"}
	if _, err := extension.New(definition); err == nil {
		t.Fatal("manifest disagreement accepted")
	}
	content, _ := json.Marshal(photos.Definition().Manifest)
	if _, err := extension.ParseManifest(append(content, []byte(` {}`)...)); err == nil {
		t.Fatal("trailing manifest content accepted")
	}
}

func TestAndroidOnlyManifestFields(t *testing.T) {
	const base = `{"name":"example.camera/v1","api":2,"kind":"component","capabilities":["example.camera/v1"],"android":{"factory":"Camera","sources":["Camera.java"]%s}}`
	cases := []struct {
		name, extra string
		ok          bool
	}{
		{"android only", ``, true},
		{"bind, permissions and services", `,"bind":["camerabind"],"permissions":["android.permission.CAMERA"],"services":[{"class":"CameraService","foregroundServiceType":"camera|location"}]`, true},
		{"health connect permissions", `,"permissions":["android.permission.health.READ_STEPS","android.permission.health.WRITE_SLEEP"]`, true},
		{"background service", `,"services":[{"class":"CameraService"}]`, true},
		{"bind outside the package", `,"bind":["../other"]`, false},
		{"bind with a path separator style", `,"bind":["Camera/Bind"]`, false},
		{"permission outside android", `,"permissions":["com.example.SECRET"]`, false},
		{"permission in unknown android namespace", `,"permissions":["android.permission.other.READ_STEPS"]`, false},
		{"health permission lowercase suffix", `,"permissions":["android.permission.health.read_steps"]`, false},
		{"duplicate permission", `,"permissions":["android.permission.CAMERA","android.permission.CAMERA"]`, false},
		{"service class in the library's package", `,"services":[{"class":"com.example.camera.CameraService"}]`, true},
		{"factory class in the library's package", `,"services":[{"class":"com.example.Service"}]`, true},
		{"service class in a platform package", `,"services":[{"class":"android.app.Service"}]`, false},
		{"service class with an uppercase package", `,"services":[{"class":"Com.example.Service"}]`, false},
		{"unknown service type", `,"services":[{"class":"CameraService","foregroundServiceType":"camera|phoneCall"}]`, false},
	}
	for _, c := range cases {
		manifest, err := extension.ParseManifest([]byte(strings.Replace(base, "%s", c.extra, 1)))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
			continue
		}
		if c.ok && (manifest.HasIOS() || manifest.HasWebView()) {
			t.Errorf("%s: an Android-only manifest reports other adapters", c.name)
		}
	}
	if _, err := extension.ParseManifest([]byte(`{"name":"example.none/v1","capabilities":["example.none/v1"]}`)); err == nil {
		t.Error("a manifest without any adapter was accepted")
	}
}

func TestIOSManifestBindPackages(t *testing.T) {
	const manifest = `{"name":"example.camera/v1","api":2,"kind":"component","capabilities":["example.camera/v1"],"ios":{"factory":"Camera","sources":["Camera.swift"],"bind":%s}}`
	for _, test := range []struct {
		name, bind, wantError string
	}{
		{"valid", `["camerabind","b","c","d"]`, ""},
		{"package traversal", `["../other"]`, "extension: invalid iOS bind package"},
		{"duplicate package", `["b","b"]`, "extension: invalid iOS bind package"},
		{"too many packages", `["a","b","c","d","e"]`, "extension: too many iOS bind packages"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := extension.ParseManifest([]byte(fmt.Sprintf(manifest, test.bind)))
			if test.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || err.Error() != test.wantError {
				t.Fatalf("parse error = %v, want %q", err, test.wantError)
			}
		})
	}
}

func TestReviewRegressions(t *testing.T) {
	for _, name := range []string{"javax.crypto.Bad", "androidx.core.Bad", "kotlin.io.Bad", "dev.gofastr.nativeui.Bad"} {
		if extension.ValidJavaClass(name) {
			t.Errorf("%s accepted", name)
		}
	}
	if !extension.ValidJavaClass("com.example.Good") || !extension.ValidJavaClass("Good") {
		t.Error("valid Java class rejected")
	}
	registry, err := extension.New(photos.Definition())
	if err != nil {
		t.Fatal(err)
	}
	first := registry.Definitions()
	first[0].Manifest.Android.Sources[0] = "evil.java"
	first[0].Manifest.WebView.Permissions = append(first[0].Manifest.WebView.Permissions, "camera")
	if again := registry.Definitions(); again[0].Manifest.Android.Sources[0] == "evil.java" || len(again[0].Manifest.WebView.Permissions) != 0 {
		t.Error("Definitions exposes mutable Android or WebView metadata")
	}
}
