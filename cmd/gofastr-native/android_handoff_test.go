package main

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidHandoffManifest(t *testing.T) {
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			var parsed struct {
				Queries []struct {
					Action struct {
						Name string `xml:"name,attr"`
					} `xml:"action"`
					Data struct {
						Scheme string `xml:"scheme,attr"`
					} `xml:"data"`
				} `xml:"queries>intent"`
			}
			if err := xml.Unmarshal(manifest, &parsed); err != nil {
				t.Fatal(err)
			}
			for scheme, action := range map[string]string{
				"mailto": "android.intent.action.SENDTO",
				"smsto":  "android.intent.action.SENDTO",
				"tel":    "android.intent.action.DIAL",
			} {
				count := 0
				for _, query := range parsed.Queries {
					if query.Data.Scheme == scheme {
						count++
						if query.Action.Name != action {
							t.Errorf("%s query uses %s, want %s", scheme, query.Action.Name, action)
						}
					}
				}
				if (renderer == "native" && count != 1) || (renderer == "webview" && count != 0) {
					t.Errorf("%s query count = %d", scheme, count)
				}
			}
			for _, forbidden := range []string{"SEND_SMS", "CALL_PHONE", "CALL_PRIVILEGED", "QUERY_ALL_PACKAGES", `android.intent.action.CALL"`} {
				if bytes.Contains(manifest, []byte(forbidden)) {
					t.Errorf("manifest contains %s", forbidden)
				}
			}
		})
	}
}

func TestAndroidHandoffIntentsAndOutcomes(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "androidhandoff.java"))
	if err != nil {
		t.Fatal(err)
	}
	source, err := renderandroid.Sources.ReadFile("SystemHandoff.java")
	if err != nil {
		t.Fatal(err)
	}
	const prefix = "final class SystemHandoff"
	_, body, found := strings.Cut(string(source), prefix)
	if !found {
		t.Fatal("SystemHandoff class not found")
	}
	host, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(host), "private JSONObject connect(", "private JSONObject request(")
	admit := androidJavaSection(t, string(host), "private void applyMutation(", "private void settleService(")
	runAndroidJavaFixture(t, "AndroidHandoffFixture", string(fixture)+"\n"+prefix+body+
		"\nclass HandoffHost extends HandoffHostFixture {\n"+
		strings.Replace(connect, "private ", "", 1)+strings.Replace(admit, "private ", "", 1)+"\n}")
}
