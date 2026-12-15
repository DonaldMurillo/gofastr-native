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

func TestIOSManifestPlistRequirements(t *testing.T) {
	const manifest = `{"name":"example.nearby/v1","api":2,"kind":"component","capabilities":["example.nearby/v1"],"ios":%s}`
	const adapter = `"factory":"Nearby","sources":["Nearby.swift"]`
	long := strings.Repeat("a", extension.MaxIOSUsageBytes+1)
	for _, test := range []struct {
		name, ios, wantError string
	}{
		{"services and usage", `{` + adapter + `,"bonjourServices":["_nearby._tcp","_nearby._udp","_x1._tcp"],"usageDescriptions":{"NSLocalNetworkUsageDescription":"Find players on this network & <join> them.","NSBluetoothAlwaysUsageDescription":"Find nearby players."}}`, ""},
		{"all usage keys", `{` + adapter + `,"usageDescriptions":{"NSBluetoothAlwaysUsageDescription":"a","NSCameraUsageDescription":"b","NSLocalNetworkUsageDescription":"c","NSMicrophoneUsageDescription":"d","NSMotionUsageDescription":"e"}}`, ""},
		{"fifteen character name", `{` + adapter + `,"bonjourServices":["_abcdefghijklmno._tcp"]}`, ""},
		{"plist without adapter", `{"bonjourServices":["_nearby._tcp"]}`, "extension: invalid manifest"},
		{"usage without adapter", `{"usageDescriptions":{"NSCameraUsageDescription":"Scan."}}`, "extension: invalid manifest"},
		{"missing underscore", `{` + adapter + `,"bonjourServices":["nearby._tcp"]}`, `extension: invalid or duplicate iOS Bonjour service "nearby._tcp"; use _name._tcp or _name._udp`},
		{"wrong protocol", `{` + adapter + `,"bonjourServices":["_nearby._sctp"]}`, `extension: invalid or duplicate iOS Bonjour service "_nearby._sctp"; use _name._tcp or _name._udp`},
		{"name too long", `{` + adapter + `,"bonjourServices":["_abcdefghijklmnop._tcp"]}`, `extension: invalid or duplicate iOS Bonjour service "_abcdefghijklmnop._tcp"; use _name._tcp or _name._udp`},
		{"hyphenated name too long", `{` + adapter + `,"bonjourServices":["_a-b-c-d-e-f-g-h-i._tcp"]}`, `extension: invalid or duplicate iOS Bonjour service "_a-b-c-d-e-f-g-h-i._tcp"; use _name._tcp or _name._udp`},
		{"digits only", `{` + adapter + `,"bonjourServices":["_123._tcp"]}`, `extension: invalid or duplicate iOS Bonjour service "_123._tcp"; use _name._tcp or _name._udp`},
		{"double hyphen", `{` + adapter + `,"bonjourServices":["_a--b._tcp"]}`, `extension: invalid or duplicate iOS Bonjour service "_a--b._tcp"; use _name._tcp or _name._udp`},
		{"markup", `{` + adapter + `,"bonjourServices":["_a<b._tcp"]}`, `extension: invalid or duplicate iOS Bonjour service "_a<b._tcp"; use _name._tcp or _name._udp`},
		{"duplicate service", `{` + adapter + `,"bonjourServices":["_nearby._tcp","_Nearby._tcp"]}`, `extension: invalid or duplicate iOS Bonjour service "_Nearby._tcp"; use _name._tcp or _name._udp`},
		{"too many services", `{` + adapter + `,"bonjourServices":["_a._tcp","_b._tcp","_c._tcp","_d._tcp","_e._tcp","_f._tcp","_g._tcp","_h._tcp","_i._tcp"]}`, "extension: at most 8 iOS Bonjour services"},
		{"unknown usage key", `{` + adapter + `,"usageDescriptions":{"NSDesktopFolderUsageDescription":"Read files."}}`, `extension: unsupported iOS usage description key "NSDesktopFolderUsageDescription"; use an iOS purpose key listed in extension.IOSUsageKeys, such as NSContactsUsageDescription`},
		{"expanded usage keys", `{` + adapter + `,"usageDescriptions":{"NSContactsUsageDescription":"Read contacts.","NSFaceIDUsageDescription":"Unlock.","NFCReaderUsageDescription":"Read tags.","NSHealthShareUsageDescription":"Read steps.","NSUserTrackingUsageDescription":"Measure ads.","NSPhotoLibraryAddUsageDescription":"Save images."}}`, ""},
		{"frameworks", `{` + adapter + `,"frameworks":["CoreNFC","HealthKit"],"weakFrameworks":["ActivityKit"]}`, ""},
		{"frameworks without adapter", `{"frameworks":["CoreNFC"]}`, "extension: invalid manifest"},
		{"framework path", `{` + adapter + `,"frameworks":["../Evil"]}`, `extension: invalid or duplicate iOS framework "../Evil"; use a system framework name such as CoreNFC, listed once in frameworks or weakFrameworks`},
		{"framework flag", `{` + adapter + `,"weakFrameworks":["-lc"]}`, `extension: invalid or duplicate iOS framework "-lc"; use a system framework name such as CoreNFC, listed once in frameworks or weakFrameworks`},
		{"framework both lists", `{` + adapter + `,"frameworks":["CoreNFC"],"weakFrameworks":["CoreNFC"]}`, `extension: invalid or duplicate iOS framework "CoreNFC"; use a system framework name such as CoreNFC, listed once in frameworks or weakFrameworks`},
		{"too many frameworks", `{` + adapter + `,"frameworks":["A1","A2","A3","A4","A5","A6","A7","A8","A9","B1","B2","B3","B4","B5","B6","B7","B8"]}`, "extension: at most 16 iOS frameworks and 16 weak frameworks"},
		{"blank usage", `{` + adapter + `,"usageDescriptions":{"NSCameraUsageDescription":"  "}}`, "extension: iOS usage description NSCameraUsageDescription must be 1 to 256 bytes of text without control characters"},
		{"long usage", `{` + adapter + `,"usageDescriptions":{"NSCameraUsageDescription":"` + long + `"}}`, "extension: iOS usage description NSCameraUsageDescription must be 1 to 256 bytes of text without control characters"},
		{"control character", `{` + adapter + `,"usageDescriptions":{"NSCameraUsageDescription":"Scan\u0000codes"}}`, "extension: iOS usage description NSCameraUsageDescription must be 1 to 256 bytes of text without control characters"},
		{"newline", `{` + adapter + `,"usageDescriptions":{"NSCameraUsageDescription":"Scan\ncodes"}}`, "extension: iOS usage description NSCameraUsageDescription must be 1 to 256 bytes of text without control characters"},
	} {
		t.Run(test.name, func(t *testing.T) {
			parsed, err := extension.ParseManifest([]byte(fmt.Sprintf(manifest, test.ios)))
			if test.wantError == "" {
				if err != nil {
					t.Fatal(err)
				}
				if !parsed.HasIOS() {
					t.Fatal("HasIOS = false for an adapter with Info.plist requirements")
				}
			} else if err == nil || err.Error() != test.wantError {
				t.Fatalf("parse error = %v, want %q", err, test.wantError)
			}
		})
	}
	if !(extension.Manifest{IOS: extension.IOS{BonjourServices: []string{"_a._tcp"}}}).HasIOS() ||
		!(extension.Manifest{IOS: extension.IOS{UsageDescriptions: map[string]string{"NSCameraUsageDescription": "x"}}}).HasIOS() ||
		!(extension.Manifest{IOS: extension.IOS{Frameworks: []string{"CoreNFC"}}}).HasIOS() ||
		!(extension.Manifest{IOS: extension.IOS{WeakFrameworks: []string{"CoreNFC"}}}).HasIOS() {
		t.Fatal("HasIOS ignores Info.plist requirements")
	}
}

func TestRegistryCopiesIOSPlistRequirements(t *testing.T) {
	const content = `{"name":"example.nearby/v1","api":2,"kind":"component","capabilities":["example.nearby/v1"],"ios":{"factory":"Nearby","sources":["Nearby.swift"],"bonjourServices":["_nearby._tcp"],"usageDescriptions":{"NSLocalNetworkUsageDescription":"Find players."}}}`
	manifest, err := extension.ParseManifest([]byte(content))
	if err != nil {
		t.Fatal(err)
	}
	definition := extension.Definition{
		Manifest:          manifest,
		Assets:            fstest.MapFS{extension.ManifestName: {Data: []byte(content)}, "Nearby.swift": {Data: []byte("enum Nearby {}\n")}},
		ValidateComponent: func(extension.Component) error { return nil },
	}
	registry, err := extension.New(definition)
	if err != nil {
		t.Fatal(err)
	}
	manifest.IOS.BonjourServices[0] = "_changed._tcp"
	manifest.IOS.UsageDescriptions["NSLocalNetworkUsageDescription"] = "changed"
	returned := registry.Definitions()
	returned[0].Manifest.IOS.BonjourServices[0] = "_changed._tcp"
	returned[0].Manifest.IOS.UsageDescriptions["NSLocalNetworkUsageDescription"] = "changed"
	current := registry.Definitions()[0].Manifest.IOS
	if current.BonjourServices[0] != "_nearby._tcp" || current.UsageDescriptions["NSLocalNetworkUsageDescription"] != "Find players." {
		t.Fatalf("registry exposes mutable Info.plist requirements: %+v", current)
	}
}
