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

func TestAndroidHandoffWiring(t *testing.T) {
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	const dispatch = `else if(request.has("handoff")) finish(SystemHandoff.open(host, request.optJSONObject("handoff"), foreground && !disposed));`
	if !bytes.Contains(services, []byte(dispatch)) {
		t.Fatalf("Services.java is missing handoff dispatch %q", dispatch)
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	mutate := androidJavaSection(t, string(activity), "private void mutate(", "private void fenceNavigation(")
	const recoveryMarker = `JSONObject recovery=request(f,"complete");`
	_, afterRecovery, found := strings.Cut(mutate, recoveryMarker)
	if !found {
		t.Fatalf("GofastrActivity.java mutate() is missing %q", recoveryMarker)
	}
	recoveryBlock, normalBlock, found := strings.Cut(afterRecovery, "return;")
	if !found {
		t.Fatal("GofastrActivity.java mutate() recovery branch is missing return")
	}
	const call = "applyMutation(f,response,settled,req,"
	if !strings.Contains(recoveryBlock, call) {
		t.Fatalf("GofastrActivity.java recovery path does not call %q", call)
	}
	if !strings.Contains(normalBlock, call) {
		t.Fatalf("GofastrActivity.java normal reply path does not call %q", call)
	}
}
