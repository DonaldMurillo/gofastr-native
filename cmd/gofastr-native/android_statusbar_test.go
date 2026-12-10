package main

import (
	"os"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidStatusBarLifecycleWiring(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	if !strings.Contains(hello, `caps.put(StatusBar.CAPABILITY, "available");`) ||
		!strings.Contains(hello, `operations.put(StatusBar.CAPABILITY, StatusBar.operations());`) ||
		strings.Contains(hello, "statusBar.") {
		t.Fatal("discovery must advertise operations without changing the window")
	}
	for _, section := range []struct{ start, end, want string }{
		{"private void show(Frame frame)", "private void toolbar()", "if(current != frame) endForegroundScreen();"},
		{"public void onTopResumedActivityChanged", "private void endForegroundScreen", "if (!topResumed) endForegroundScreen();"},
		{"private void endForegroundScreen", "protected void onPause", "foregroundGeneration++;"},
		{"private void endForegroundScreen", "protected void onPause", "statusBar.clearOverride();"},
		{"protected void onPause", "protected void onSaveInstanceState", "endForegroundScreen();"},
		{"protected void onDestroy", "JSONObject command(JSONObject request)", "statusBar.clearOverride();"},
		{"private void mutate(", "private void fenceNavigation", `activeWindow && "action".equals(kind) ? foregroundGeneration : -1;`},
		{"private void apply(", "private void ack(", "f==current && actionGeneration==foregroundGeneration"},
		{"protected void onResume", "public void onConfigurationChanged", "applyDeferred(frame);"},
		{"private void applyDeferred(", "private void apply(Frame f,", "apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false);"},
	} {
		if !strings.Contains(androidJavaSection(t, activity, section.start, section.end), section.want) {
			t.Errorf("%s must include %q", section.start, section.want)
		}
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(services), `host.statusBarAppearance(operation, admittedAction && foreground)`) {
		t.Fatal("a status-bar service without a current foreground action can reach the window")
	}
}

func TestAndroidStatusBarMasksAndReset(t *testing.T) {
	raw, err := renderandroid.Sources.ReadFile("StatusBar.java")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/androidstatusbar.java")
	if err != nil {
		t.Fatal(err)
	}
	var imports, body strings.Builder
	for _, line := range strings.Split(string(raw), "\n") {
		switch {
		case strings.HasPrefix(line, "package "), strings.HasPrefix(line, "import android."):
		case strings.HasPrefix(line, "import "):
			imports.WriteString(line + "\n")
		default:
			body.WriteString(line + "\n")
		}
	}
	runAndroidJavaFixture(t, "AndroidStatusBarFixture", imports.String()+string(fixture)+"\n"+body.String())
}
