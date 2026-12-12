package main

import (
	"strings"
	"testing"
)

func TestCalendarBuildGating(t *testing.T) {
	a := app{Renderer: "native", Calendar: true, CalendarUsage: "Read & add selected events"}
	if err := validateDeviceFeatures(a, "ios-sim"); err != nil {
		t.Fatal(err)
	}
	out, err := render("templates/ios/Info.plist.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"GofastrCalendar", "NSCalendarsFullAccessUsageDescription", "NSCalendarsWriteOnlyAccessUsageDescription", "NSCalendarsUsageDescription", "Read &amp; add selected events"} {
		if !strings.Contains(string(out), key) {
			t.Fatalf("missing %s", key)
		}
	}
	a.Calendar = false
	out, err = render("templates/ios/Info.plist.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "NSCalendars") {
		t.Fatal("calendar enabled by default")
	}
	a.Calendar = true
	a.CalendarUsage = ""
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("accepted empty purpose")
	}
	a.CalendarUsage = "Read"
	a.Renderer = "webview"
	if err := validateDeviceFeatures(a, "ios-sim"); err != nil {
		t.Fatalf("iOS WebView calendar opt-in refused: %v", err)
	}
	if err := validateDeviceFeatures(a, "ios-device"); err != nil {
		t.Fatalf("iOS device WebView calendar opt-in refused: %v", err)
	}
	webPlist, err := render("templates/ios/Info.plist.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"GofastrCalendar", "NSCalendarsFullAccessUsageDescription", "NSCalendarsWriteOnlyAccessUsageDescription", "NSCalendarsUsageDescription"} {
		if !strings.Contains(string(webPlist), key) {
			t.Fatalf("iOS WebView Info.plist missing %s", key)
		}
	}
	webAppSwift, err := render("templates/ios/App.swift.tmpl", a.forIOS())
	if err != nil {
		t.Fatal(err)
	}
	for _, wire := range []string{"bridge.services = services", "generation == services.currentGeneration", "observeGoReply(raw, generation: generation)", "services.navigationStarted()"} {
		if !strings.Contains(string(webAppSwift), wire) {
			t.Fatalf("iOS WebView App.swift missing %s", wire)
		}
	}
	a.CalendarUsage = ""
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("accepted iOS WebView calendar without usage")
	}
	a.CalendarUsage = "Read"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("accepted Android WebView calendar")
	}
}
