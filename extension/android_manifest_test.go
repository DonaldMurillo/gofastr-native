package extension_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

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
			if (err == nil) != test.ok {
				t.Fatalf("err = %v, want ok %v", err, test.ok)
			}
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
	if err != nil {
		t.Fatal(err)
	}
	registry, err := extension.New(extension.Definition{
		Manifest:          manifest,
		Assets:            fstest.MapFS{extension.ManifestName: {Data: []byte(content)}, "Tags.swift": {Data: []byte("enum Tags {}\n")}, "Tags.kt": {Data: []byte("class Tags\n")}},
		ValidateComponent: func(extension.Component) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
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
	if !registry.Registered("example.tags/v1") || registry.Registered("example.other/v1") || (*extension.Registry)(nil).Registered("example.tags/v1") {
		t.Fatal("Registered does not match the registered definitions")
	}
}
