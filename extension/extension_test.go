package extension_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/photos"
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

func TestRegistryCopiesAssetsAndMetadata(t *testing.T) {
	definition := photos.Definition()
	registry, err := extension.New(definition)
	mustErr(t, err)
	definition.Manifest.Capabilities[0] = "changed/v1"
	returned := registry.Definitions()
	returned[0].Manifest.IOS.Sources[0] = "changed.swift"
	content, _ := returned[0].Assets.ReadFile("photos.js")
	content[0] = 0
	current, _ := registry.Definitions()[0].Assets.ReadFile("photos.js")
	opened, err := returned[0].Assets.Open("photos.js")
	mustErr(t, err)
	defer opened.Close()
	read, err := io.ReadAll(opened)
	if err != nil || string(read) != string(current) {
		t.Fatal("copied assets do not implement the read-only FS contract", err)
	}
	mustErrIf(t, !registry.Allows("photos/v1") || registry.Allows("changed/v1") || current[0] == 0 || registry.Definitions()[0].Manifest.IOS.Sources[0] == "changed.swift",
		"registry exposes mutable compiled registration")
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
		mustErrLogIf(t, c.ok && (manifest.HasIOS() || manifest.HasWebView()), "%s: an Android-only manifest reports other adapters", c.name)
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
				mustErr(t, err)
			} else if err == nil || err.Error() != test.wantError {
				t.Fatalf("parse error = %v, want %q", err, test.wantError)
			}
		})
	}
}

func TestReviewRegressions(t *testing.T) {
	for _, name := range []string{"javax.crypto.Bad", "androidx.core.Bad", "kotlin.io.Bad", "dev.gofastr.nativeui.Bad"} {
		mustErrLogIf(t, extension.ValidJavaClass(name), "%s accepted", name)
	}
	mustErrLogIf(t, !extension.ValidJavaClass("com.example.Good") || !extension.ValidJavaClass("Good"), "valid Java class rejected")
	registry, err := extension.New(photos.Definition())
	mustErr(t, err)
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
				mustErr(t, err)
				mustErrIf(t, !parsed.HasIOS(), "HasIOS = false for an adapter with Info.plist requirements")
			} else if err == nil || err.Error() != test.wantError {
				t.Fatalf("parse error = %v, want %q", err, test.wantError)
			}
		})
	}
	mustErrIf(t, !(extension.Manifest{IOS: extension.IOS{BonjourServices: []string{"_a._tcp"}}}).HasIOS() ||
		!(extension.Manifest{IOS: extension.IOS{UsageDescriptions: map[string]string{"NSCameraUsageDescription": "x"}}}).HasIOS() ||
		!(extension.Manifest{IOS: extension.IOS{Frameworks: []string{"CoreNFC"}}}).HasIOS() || !(extension.Manifest{IOS: extension.IOS{WeakFrameworks: []string{"CoreNFC"}}}).HasIOS(),
		"HasIOS ignores Info.plist requirements")
}

func TestRegistryCopiesIOSPlistRequirements(t *testing.T) {
	const content = `{"name":"example.nearby/v1","api":2,"kind":"component","capabilities":["example.nearby/v1"],"ios":{"factory":"Nearby","sources":["Nearby.swift"],"bonjourServices":["_nearby._tcp"],"usageDescriptions":{"NSLocalNetworkUsageDescription":"Find players."}}}`
	manifest, err := extension.ParseManifest([]byte(content))
	mustErr(t, err)
	definition := extension.Definition{
		Manifest:          manifest,
		Assets:            fstest.MapFS{extension.ManifestName: {Data: []byte(content)}, "Nearby.swift": {Data: []byte("enum Nearby {}\n")}},
		ValidateComponent: func(extension.Component) error { return nil },
	}
	registry, err := extension.New(definition)
	mustErr(t, err)
	manifest.IOS.BonjourServices[0] = "_changed._tcp"
	manifest.IOS.UsageDescriptions["NSLocalNetworkUsageDescription"] = "changed"
	returned := registry.Definitions()
	returned[0].Manifest.IOS.BonjourServices[0] = "_changed._tcp"
	returned[0].Manifest.IOS.UsageDescriptions["NSLocalNetworkUsageDescription"] = "changed"
	current := registry.Definitions()[0].Manifest.IOS
	mustErrIf(t, current.BonjourServices[0] != "_nearby._tcp" || current.UsageDescriptions["NSLocalNetworkUsageDescription"] != "Find players.",
		"registry exposes mutable Info.plist requirements: %+v", current)
}

func TestAndroidKotlinSourcesQueriesAndFeatures(t *testing.T) {
	const base = `{"name":"example.wallet/v1","api":2,"kind":"service","capabilities":["example.wallet/v1"],"android":{"factory":"com.example.wallet.WalletFactory","sources":%s%s}}`
	for _, test := range []struct {
		name, sources, extra string
		ok, kotlin           bool
	}{
		{"java only", `["WalletFactory.java"]`, ``, true, false},
		{"kotlin only", `["WalletFactory.kt"]`, ``, true, true},
		{"mixed java and kotlin", `["WalletFactory.kt","android/Helper.java"]`, ``, true, true},
		{"other language", `["WalletFactory.scala"]`, ``, false, false},
		{"kotlin script", `["WalletFactory.kts"]`, ``, false, false},
		{"duplicate kotlin source", `["WalletFactory.kt","WalletFactory.kt"]`, ``, false, false},
		{"kotlin outside the package", `["../WalletFactory.kt"]`, ``, false, false},
		{"queries", `["WalletFactory.kt"]`, `,"queries":["com.example.wallet","android.intent.action.SEND","android.media.action.IMAGE_CAPTURE"]`, true, true},
		{"query with markup", `["WalletFactory.kt"]`, `,"queries":["com.example\"/><evil"]`, false, false},
		{"query single segment", `["WalletFactory.kt"]`, `,"queries":["wallet"]`, false, false},
		{"duplicate query", `["WalletFactory.kt"]`, `,"queries":["com.example.wallet","com.example.wallet"]`, false, false},
		{"too many queries", `["WalletFactory.kt"]`, `,"queries":[` + strings.TrimSuffix(strings.Repeat(`"com.example.a",`, 17), ",") + `]`, false, false},
		{"features", `["WalletFactory.kt"]`, `,"features":[{"name":"android.hardware.nfc","required":true},{"name":"android.software.leanback"}]`, true, true},
		{"feature outside android", `["WalletFactory.kt"]`, `,"features":[{"name":"com.example.feature"}]`, false, false},
		{"feature upper case", `["WalletFactory.kt"]`, `,"features":[{"name":"android.hardware.NFC"}]`, false, false},
		{"duplicate feature", `["WalletFactory.kt"]`, `,"features":[{"name":"android.hardware.nfc"},{"name":"android.hardware.nfc","required":true}]`, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			manifest, err := extension.ParseManifest([]byte(strings.Replace(strings.Replace(base, "%s", test.sources, 1), "%s", test.extra, 1)))
			mustErrIf(t, (err == nil) != test.ok, "err = %v, want ok %v", err, test.ok)
			if test.ok && manifest.Android.HasKotlin() != test.kotlin {
				t.Fatalf("HasKotlin = %v, want %v", manifest.Android.HasKotlin(), test.kotlin)
			}
		})
	}
	for query, action := range map[string]bool{"android.intent.action.VIEW": true, "com.example.app": false, "com.example.ACTION_SCAN": true} {
		if !extension.ValidAndroidQuery(query) || extension.AndroidQueryIsAction(query) != action {
			t.Errorf("%s: valid %v action %v, want action %v", query, extension.ValidAndroidQuery(query), extension.AndroidQueryIsAction(query), action)
		}
	}
}

func TestRegistryCopiesNewManifestLists(t *testing.T) {
	const content = `{"name":"example.tags/v1","api":2,"kind":"component","capabilities":["example.tags/v1"],"ios":{"factory":"Tags","sources":["Tags.swift"],"frameworks":["CoreNFC"],"weakFrameworks":["ActivityKit"]},"android":{"factory":"Tags","sources":["Tags.kt"],"queries":["com.example.reader"],"features":[{"name":"android.hardware.nfc"}]}}`
	manifest, err := extension.ParseManifest([]byte(content))
	mustErr(t, err)
	registry, err := extension.New(extension.Definition{
		Manifest:          manifest,
		Assets:            fstest.MapFS{extension.ManifestName: {Data: []byte(content)}, "Tags.swift": {Data: []byte("enum Tags {}\n")}, "Tags.kt": {Data: []byte("class Tags\n")}},
		ValidateComponent: func(extension.Component) error { return nil },
	})
	mustErr(t, err)
	manifest.IOS.Frameworks[0] = "Changed"
	manifest.Android.Queries[0] = "com.example.changed"
	first := registry.Definitions()
	first[0].Manifest.IOS.WeakFrameworks[0] = "Changed"
	first[0].Manifest.Android.Features[0].Name = "android.hardware.changed"
	again := registry.Definitions()[0].Manifest
	if again.IOS.Frameworks[0] != "CoreNFC" || again.IOS.WeakFrameworks[0] != "ActivityKit" ||
		again.Android.Queries[0] != "com.example.reader" || again.Android.Features[0].Name != "android.hardware.nfc" {
		t.Fatalf("Definitions exposes mutable manifest lists: %+v %+v", again.IOS, again.Android)
	}
	mustErrIf(t, !registry.Registered("example.tags/v1") || registry.Registered("example.other/v1") || (*extension.Registry)(nil).Registered("example.tags/v1"),
		"Registered does not match the registered definitions")
}

func componentDefinition() extension.Definition {
	manifest := extension.Manifest{Name: "example.text/v1", API: extension.APIVersion, Kind: extension.ComponentKind, Capabilities: []string{"example.text/v1"}, IOS: extension.IOS{Factory: "ExampleTextComponent", Sources: []string{"Text.swift"}}, WebView: extension.WebView{Script: "text.js"}}
	encoded, _ := json.Marshal(manifest)
	return extension.Definition{Manifest: manifest, Assets: fstest.MapFS{
		extension.ManifestName: {Data: encoded}, "Text.swift": {Data: []byte("import UIKit")}, "text.js": {Data: []byte("/* compiled test fixture */")},
	}, ValidateComponent: func(component extension.Component) error {
		var payload struct {
			Text string `json:"text"`
		}
		return extension.DecodeComponent(component.Payload, &payload)
	}}
}

func TestRenderingRegistrationAndBounds(t *testing.T) {
	definition := componentDefinition()
	registry, err := extension.New(definition)
	mustErr(t, err)
	valid := extension.Component{
		ID:           "message",
		Name:         definition.Manifest.Name,
		Payload:      `{"text":"Hello"}`,
		Destinations: map[string]string{"detail": "/detail"},
		Actions:      map[string]string{"leave": "leave_call"},
	}
	mustErr(t, registry.ValidateComponent(valid))
	exactActions := make(map[string]string, 200)
	for i := range 200 {
		exactActions["act."+strings.Repeat("a", i%5+1)+"_"+string(rune('a'+(i/26)%26))+string(rune('a'+i%26))] = "run"
	}
	exactActions = make(map[string]string, 200)
	for i := range 200 {
		exactActions[strings.Join([]string{"act", string(rune('0' + i/100)), string(rune('0' + (i/10)%10)), string(rune('0' + i%10))}, ".")] = "run"
	}
	atLimit := valid
	atLimit.Destinations = nil
	atLimit.Actions = exactActions
	mustErrf(t, registry.ValidateComponent(atLimit), "200 actions rejected")
	tooManyActions := make(map[string]string, 201)
	for k, v := range exactActions {
		tooManyActions[k] = v
	}
	tooManyActions["act.extra"] = "run"
	for _, change := range []func(*extension.Component){
		func(component *extension.Component) { component.ID = "../bad" },
		func(component *extension.Component) { component.Name = "missing/v1" },
		func(component *extension.Component) { component.Payload = `{"text":"ok","html":"<script>"}` },
		func(component *extension.Component) { component.Payload += ` {}` },
		func(component *extension.Component) {
			component.Payload = strings.Repeat("x", extension.MaxComponentPayload+1)
		},
		func(component *extension.Component) { component.Destinations = map[string]string{"../bad": "/detail"} },
		func(component *extension.Component) { component.Actions = map[string]string{"../bad": "leave_call"} },
		func(component *extension.Component) { component.Actions = map[string]string{"leave": ""} },
		func(component *extension.Component) { component.Actions = map[string]string{"leave": "../bad"} },
		func(component *extension.Component) { component.Actions = map[string]string{"leave": "bad action"} },
		func(component *extension.Component) {
			component.Actions = map[string]string{"leave": strings.Repeat("a", 129)}
		},
		func(component *extension.Component) { component.Actions = map[string]string{"detail": "leave_call"} },
		func(component *extension.Component) { component.Actions = tooManyActions },
	} {
		candidate := valid
		change(&candidate)
		if err := registry.ValidateComponent(candidate); err == nil {
			t.Fatal("invalid rendering component accepted")
		}
	}
	if _, err := registry.Validate(extension.FileOperation{Name: valid.Name, Payload: valid.Payload}); err == nil {
		t.Fatal("component dispatched as file acquisition")
	}
	definition.ValidateComponent = nil
	if _, err := extension.New(definition); err == nil {
		t.Fatal("component without validator accepted")
	}
}

func TestRenderingManifestRequiresDistinctCapabilityAndKind(t *testing.T) {
	for _, change := range []func(*extension.Manifest){
		func(manifest *extension.Manifest) { manifest.Kind = "unknown" },
		func(manifest *extension.Manifest) { manifest.Capabilities = []string{"files/v1"} },
		func(manifest *extension.Manifest) { manifest.Capabilities = append(manifest.Capabilities, "other/v1") },
	} {
		manifest := componentDefinition().Manifest
		change(&manifest)
		if err := manifest.Validate(); err == nil {
			t.Fatal("invalid rendering manifest accepted")
		}
	}
}

type scanRequest struct {
	Prompt string `json:"prompt"`
	Retry  bool   `json:"retry,omitempty"`
}

func (request scanRequest) Validate() error {
	if request.Prompt == "" {
		return errors.New("scan: prompt is required")
	}
	return nil
}

type scanResult struct {
	Code string `json:"code"`
}

func (result *scanResult) Validate() error {
	if result.Code == "" {
		return errors.New("scan: code is required")
	}
	return nil
}

const scanManifest = `{"name":"example.scan/v1","api":2,"kind":"service","capabilities":["example.scan/v1"],"android":{"factory":"com.example.scan.ScanFactory","sources":["ScanFactory.kt"]}}`

func scanAssets(manifest string) fstest.MapFS {
	return fstest.MapFS{extension.ManifestName: {Data: []byte(manifest)}, "ScanFactory.kt": {Data: []byte("class ScanFactory\n")}}
}

func TestTypedServiceRoundTripAndRegistration(t *testing.T) {
	service := extension.MustTypedService[scanRequest, scanResult](scanAssets(scanManifest))
	service.ExplicitAction = func(request scanRequest) bool { return !request.Retry }
	service.Accept = func(request scanRequest, result scanResult) error {
		if request.Retry && result.Code == "stale" {
			return errors.New("scan: stale retry")
		}
		return nil
	}
	if service.Name() != "example.scan/v1" {
		t.Fatalf("Name = %q", service.Name())
	}
	operation, err := service.Operation(scanRequest{Prompt: "Scan the label"})
	mustErr(t, err)
	mustErrIf(t, operation.Name != "example.scan/v1" || operation.Payload != `{"prompt":"Scan the label"}`, "operation = %+v", operation)
	if _, err := service.Operation(scanRequest{}); err == nil || !strings.Contains(err.Error(), "prompt is required") {
		t.Fatalf("Operation accepted an invalid request: %v", err)
	}
	registry, err := extension.New(service.Definition())
	mustErr(t, err)
	mustErr(t, registry.ValidateService(*operation))
	if err := registry.ValidateService(extension.ServiceOperation{Name: "example.scan/v1", Payload: `{"prompt":"x","extra":1}`}); err == nil {
		t.Fatal("ValidateService accepted an unknown field")
	}
	if err := registry.ValidateService(extension.ServiceOperation{Name: "example.scan/v1", Payload: `{"prompt":""}`}); err == nil {
		t.Fatal("ValidateService skipped Validate")
	}
	mustErr(t, registry.AcceptService(*operation, `{"code":"A1"}`))
	if err := registry.AcceptService(*operation, `{"code":""}`); err == nil {
		t.Fatal("AcceptService skipped the pointer-receiver Validate")
	}
	retry, _ := service.Operation(scanRequest{Prompt: "again", Retry: true})
	if err := registry.AcceptService(*retry, `{"code":"stale"}`); err == nil {
		t.Fatal("AcceptService skipped the Accept hook")
	}
	mustErrIf(t, !registry.RequiresExplicitAction(*operation) || registry.RequiresExplicitAction(*retry), "RequiresExplicitAction does not follow the typed hook")
	result, err := service.DecodeResult(`{"code":"B2"}`)
	mustErrIf(t, err != nil || result.Code != "B2", "DecodeResult = %+v, %v", result, err)
	if _, err := service.DecodeResult(`{"code":"B2"} {}`); err == nil {
		t.Fatal("DecodeResult accepted trailing JSON")
	}
	if _, err := service.DecodeRequest(extension.ServiceOperation{Name: "example.other/v1", Payload: operation.Payload}); err == nil {
		t.Fatal("DecodeRequest accepted another extension's operation")
	}
	big := scanRequest{Prompt: strings.Repeat("x", extension.MaxPayload)}
	if _, err := service.Operation(big); err == nil {
		t.Fatal("Operation accepted an oversized payload")
	}
}

func TestTypedServiceRejectsWrongManifests(t *testing.T) {
	for name, assets := range map[string]fstest.MapFS{
		"missing manifest":   {},
		"component manifest": scanAssets(strings.Replace(scanManifest, `"service"`, `"component"`, 1)),
		"replacement only":   scanAssets(strings.Replace(scanManifest, `"capabilities":["example.scan/v1"]`, `"capabilities":["scanner/v1"],"replaces":["scanner/v1"]`, 1)),
		"invalid manifest":   scanAssets(`{"name":"bad"}`),
	} {
		if _, err := extension.NewTypedService[scanRequest, scanResult](assets); err == nil {
			t.Errorf("%s: NewTypedService succeeded", name)
		}
	}
	if _, err := extension.NewTypedService[scanRequest, scanResult](nil); err == nil {
		t.Error("NewTypedService accepted nil assets")
	}
	defer func() {
		mustErrLogIf(t, recover() == nil, "MustTypedService did not panic")
	}()
	extension.MustTypedService[scanRequest, scanResult](fstest.MapFS{})
}

type badgeProps struct {
	Count int    `json:"count"`
	Label string `json:"label,omitempty"`
}

func (props badgeProps) Validate() error {
	if props.Count < 0 {
		return errors.New("badge: count must not be negative")
	}
	return nil
}

func TestTypedComponentBuildsAndValidatesSnapshots(t *testing.T) {
	const manifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"Badge","sources":["Badge.swift"]}}`
	badge := extension.MustTypedComponent[badgeProps](fstest.MapFS{extension.ManifestName: {Data: []byte(manifest)}, "Badge.swift": {Data: []byte("enum Badge {}\n")}})
	destinations := map[string]string{"open": "/inbox"}
	component, err := badge.Component("badge", badgeProps{Count: 3}, destinations)
	mustErr(t, err)
	destinations["open"] = "/changed"
	mustErrIf(t, component.Name != "example.badge/v1" || component.Payload != `{"count":3}` || component.Destinations["open"] != "/inbox", "component = %+v", component)
	if _, err := badge.Component("badge", badgeProps{Count: -1}, nil); err == nil {
		t.Fatal("Component accepted invalid props")
	}
	registry, err := extension.New(badge.Definition())
	mustErr(t, err)
	mustErr(t, registry.ValidateComponent(component))
	component.Payload = `{"count":-2}`
	if err := registry.ValidateComponent(component); err == nil {
		t.Fatal("ValidateComponent skipped Validate")
	}
	component.Payload = `{"count":1,"unknown":true}`
	if err := registry.ValidateComponent(component); err == nil {
		t.Fatal("ValidateComponent accepted an unknown field")
	}
	props, err := badge.DecodeProps(extension.Component{ID: "b", Name: "example.badge/v1", Payload: `{"count":2,"label":"New"}`})
	mustErrIf(t, err != nil || props.Count != 2 || props.Label != "New", "DecodeProps = %+v, %v", props, err)
	if _, err := extension.NewTypedComponent[badgeProps](scanAssets(scanManifest)); err == nil {
		t.Fatal("NewTypedComponent accepted a service manifest")
	}
}
