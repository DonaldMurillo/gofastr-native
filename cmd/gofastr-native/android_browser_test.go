package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidBrowserManifest(t *testing.T) {
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, renderer+" Android manifest", manifest)
			query := []byte(`<intent><action android:name="android.support.customtabs.action.CustomTabsService" /></intent>`)
			_, afterQueries, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(afterQueries, []byte("</queries>"))
			if got := bytes.Contains(queries, query); got != (renderer == "native") {
				t.Errorf("Custom Tabs service query present = %t", got)
			}
			if bytes.Contains(manifest, []byte("QUERY_ALL_PACKAGES")) || !bytes.Contains(manifest, []byte(`android:minSdkVersion="24"`)) {
				t.Fatal("unexpected package visibility permission or minimum SDK")
			}
		})
	}
}

func TestAndroidBrowserProviderAndLifecycle(t *testing.T) {
	runAndroidJavaFixture(t, "AndroidBrowserFixture", androidBrowserFixture(t, "", "Browser.java", "WebLinks.java"))
}

func androidBrowserFixture(t *testing.T, source string, sources ...string) string {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("testdata", "androidbrowser.java"))
	if err != nil {
		t.Fatal(err)
	}
	if source == "" {
		source = string(fixture)
	} else {
		_, stubs, _ := strings.Cut(string(fixture), "\nclass Activity extends Context")
		source += "\nclass Activity extends Context" + stubs
	}
	for _, name := range sources {
		data, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		prefix := "final class " + strings.TrimSuffix(name, ".java")
		_, body, found := strings.Cut(string(data), prefix)
		if !found {
			t.Fatalf("missing class in %s", name)
		}
		source += "\n" + prefix + body
	}
	return source
}
