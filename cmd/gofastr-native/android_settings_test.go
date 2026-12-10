package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidAppSettingsWiring(t *testing.T) {
	for file, guards := range map[string][]string{
		"GofastrActivity.java": {
			`boolean appSettings = AppSettings.available(this);`,
			`caps.put("app-settings/v1", appSettings ? "available" : "unavailable");`,
			`if (appSettings) operations.put("app-settings/v1", Collections.singletonList(AppSettings.OPEN_APP));`,
		},
		"Services.java": {
			`else if(request.has("appSettings")) finish(AppSettings.perform(host, request.getJSONObject("appSettings"), admittedAction && foreground));`,
		},
	} {
		source, err := renderandroid.Sources.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, guard := range guards {
			if !bytes.Contains(source, []byte(guard)) {
				t.Errorf("%s is missing app settings wiring %q", file, guard)
			}
		}
	}
}

func TestAndroidAppSettingsManifest(t *testing.T) {
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, renderer+" Android manifest", manifest)
			_, afterQueries, _ := bytes.Cut(manifest, []byte("<queries>"))
			queries, _, _ := bytes.Cut(afterQueries, []byte("</queries>"))
			query := []byte(`<action android:name="android.settings.APPLICATION_DETAILS_SETTINGS" />
            <data android:scheme="package" />`)
			if got := bytes.Contains(bytes.ReplaceAll(queries, []byte("\r\n"), []byte("\n")), query); got != (renderer == "native") {
				t.Errorf("app settings query present = %t", got)
			}
			if bytes.Contains(manifest, []byte("QUERY_ALL_PACKAGES")) {
				t.Fatal("unexpected package visibility permission")
			}
		})
	}
}

func TestAndroidAppSettingsDiscoveryAndHandoff(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidAppSettingsFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := renderandroid.Sources.ReadFile("AppSettings.java")
	if err != nil {
		t.Fatal(err)
	}
	const class = "final class AppSettings"
	_, body, found := strings.Cut(string(data), class)
	if !found {
		t.Fatal("missing AppSettings class")
	}
	runAndroidJavaFixture(t, "AndroidAppSettingsFixture", string(fixture)+"\n"+class+body)
}
