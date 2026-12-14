package main

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

func TestIOSLocalNetworkInfoPlist(t *testing.T) {
	dir := t.TempDir()
	plist := filepath.Join(dir, "Info.plist")

	a := app{
		Name:                 "Obsidian Mana",
		Exe:                  "Commanderapp",
		ID:                   "dev.gofastr.commander",
		Version:              "0.1.0",
		Build:                "1",
		MinOS:                "16.0",
		IOSPlatform:          "iphonesimulator",
		IOSSupportedPlatform: "iPhoneSimulator",
		IOSLocalNetworkUsage: "Host and join nearby Commander pods over Bluetooth and local Wi-Fi.",
		IOSBonjourServices:   []string{"_obsidian-mana._tcp", "_obsidian-mana._udp"},
	}
	if err := writeRendered("templates/ios/Info.plist.tmpl", plist, a); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(plist)
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{
		"<key>NSLocalNetworkUsageDescription</key>",
		"Host and join nearby Commander pods over Bluetooth and local Wi-Fi.",
		"<key>NSBonjourServices</key>",
		"<string>_obsidian-mana._tcp</string>",
		"<string>_obsidian-mana._udp</string>",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Info.plist missing %q", want)
		}
	}

	// Default build omits local network keys.
	plain := filepath.Join(dir, "Plain.plist")
	a.IOSLocalNetworkUsage = ""
	a.IOSBonjourServices = nil
	if err := writeRendered("templates/ios/Info.plist.tmpl", plain, a); err != nil {
		t.Fatal(err)
	}
	plainRaw, err := os.ReadFile(plain)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plainRaw), "NSLocalNetworkUsageDescription") || strings.Contains(string(plainRaw), "NSBonjourServices") {
		t.Fatalf("default Info.plist should omit local network keys")
	}
}

func plistExtension(t *testing.T, name string, services []string, usage map[string]string) compiledExtension {
	t.Helper()
	manifest := extension.Manifest{
		Name: name, API: extension.APIVersion, Kind: extension.ComponentKind, Capabilities: []string{name},
		IOS: extension.IOS{Factory: "Factory", Sources: []string{"Factory.swift"}, BonjourServices: services, UsageDescriptions: usage},
	}
	if err := manifest.Validate(); err != nil {
		t.Fatal(err)
	}
	return compiledExtension{manifest: manifest, directory: name}
}

func plistApp() app {
	return app{
		Name: "Nearby", Exe: "Nearby", ID: "dev.gofastr.nearby", Version: "0.1.0", Build: "1", MinOS: "16.0",
		IOSPlatform: "iphonesimulator", IOSSupportedPlatform: "iPhoneSimulator",
	}
}

func TestIOSLocalNetworkExtensionMerge(t *testing.T) {
	a := plistApp()
	a.CameraUsage = "Scan tickets at the door."
	a.IOSBonjourServices = []string{"_cli._tcp", "_SHARED._udp"}
	// Discovery order must not matter: the merge sorts extensions by name.
	a.Extensions = []compiledExtension{
		plistExtension(t, "example.b/v1", []string{"_b._tcp", "_shared._udp"}, map[string]string{
			"NSBluetoothAlwaysUsageDescription": "B finds devices.",
			"NSLocalNetworkUsageDescription":    "B joins games on your network.",
		}),
		plistExtension(t, "example.a/v1", []string{"_shared._udp", "_a._tcp", "_b._tcp"}, map[string]string{
			"NSBluetoothAlwaysUsageDescription": "A finds <pods> & players.",
			"NSCameraUsageDescription":          "A replaces the app's camera text.",
			"NSMotionUsageDescription":          "A counts steps.",
		}),
	}
	merged, notes := mergeIOSExtensionPlist(a)
	if want := []string{"_SHARED._udp", "_a._tcp", "_b._tcp", "_cli._tcp"}; !reflect.DeepEqual(merged.IOSBonjourServices, want) {
		t.Fatalf("services = %q, want %q", merged.IOSBonjourServices, want)
	}
	want := []iosPlistString{
		{"NSBluetoothAlwaysUsageDescription", "A finds <pods> & players."},
		{"NSLocalNetworkUsageDescription", "B joins games on your network."},
		{"NSMotionUsageDescription", "A counts steps."},
	}
	if !reflect.DeepEqual(merged.IOSExtensionUsage, want) {
		t.Fatalf("usage = %q, want %q", merged.IOSExtensionUsage, want)
	}
	wantNotes := []string{
		"example.a/v1 adds _a._tcp to NSBonjourServices",
		"example.a/v1 adds _b._tcp to NSBonjourServices",
		"example.a/v1 adds NSBluetoothAlwaysUsageDescription to Info.plist",
		"example.a/v1 adds NSMotionUsageDescription to Info.plist",
		"example.b/v1 also declares NSBluetoothAlwaysUsageDescription; Info.plist uses the text from example.a/v1",
		"example.b/v1 adds NSLocalNetworkUsageDescription to Info.plist",
	}
	if !reflect.DeepEqual(notes, wantNotes) {
		t.Fatalf("notes = %q, want %q", notes, wantNotes)
	}
	if merged.CameraUsage != a.CameraUsage || !reflect.DeepEqual(a.IOSBonjourServices, []string{"_cli._tcp", "_SHARED._udp"}) {
		t.Fatal("merge changed the app's own values")
	}

	// Explicit app strings win over every extension, without a note.
	a.IOSLocalNetworkUsage = "Host games on your Wi-Fi."
	a.MicrophoneUsage = "Record voice chat."
	a.Extensions = append(a.Extensions, plistExtension(t, "example.c/v1", nil, map[string]string{"NSMicrophoneUsageDescription": "C records."}))
	merged, notes = mergeIOSExtensionPlist(a)
	for _, entry := range merged.IOSExtensionUsage {
		if entry.Key == "NSLocalNetworkUsageDescription" || entry.Key == "NSMicrophoneUsageDescription" || entry.Key == "NSCameraUsageDescription" {
			t.Fatalf("extension overrode the app's %s", entry.Key)
		}
	}
	if !reflect.DeepEqual(notes, wantNotes[:len(wantNotes)-1]) {
		t.Fatalf("notes = %q", notes)
	}

	plist := renderIOSPlist(t, merged)
	for _, want := range []string{
		"<key>NSLocalNetworkUsageDescription</key>\n\t<string>Host games on your Wi-Fi.</string>",
		"<key>NSMicrophoneUsageDescription</key>\n\t<string>Record voice chat.</string>",
		"<key>NSCameraUsageDescription</key>\n\t<string>Scan tickets at the door.</string>",
		"<key>NSBluetoothAlwaysUsageDescription</key>\n\t<string>A finds &lt;pods&gt; &amp; players.</string>",
		"<key>NSMotionUsageDescription</key>\n\t<string>A counts steps.</string>",
		"<array>\n\t\t<string>_SHARED._udp</string>\n\t\t<string>_a._tcp</string>\n\t\t<string>_b._tcp</string>\n\t\t<string>_cli._tcp</string>\n\t</array>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("Info.plist missing %q", want)
		}
	}
	for _, key := range extension.IOSUsageKeys {
		if key == "NSBluetoothAlwaysUsageDescription" || key == "NSMotionUsageDescription" || key == "NSCameraUsageDescription" ||
			key == "NSLocalNetworkUsageDescription" || key == "NSMicrophoneUsageDescription" {
			if count := strings.Count(plist, "<key>"+key+"</key>"); count != 1 {
				t.Errorf("%s appears %d times", key, count)
			}
		}
	}
	if strings.Contains(plist, "C records.") || strings.Contains(plist, "B joins") || strings.Contains(plist, "replaces the app") {
		t.Error("Info.plist uses an extension string the app overrides")
	}
}

func TestIOSLocalNetworkExtensionOnlyPlist(t *testing.T) {
	a := plistApp()
	a.Extensions = []compiledExtension{plistExtension(t, "example.nearby/v1", []string{"_nearby._udp", "_nearby._tcp"}, map[string]string{
		"NSLocalNetworkUsageDescription": `Find "friends" on this network.`,
	})}
	merged, notes := mergeIOSExtensionPlist(a)
	if want := []string{
		"example.nearby/v1 adds _nearby._udp to NSBonjourServices",
		"example.nearby/v1 adds _nearby._tcp to NSBonjourServices",
		"example.nearby/v1 adds NSLocalNetworkUsageDescription to Info.plist",
	}; !reflect.DeepEqual(notes, want) {
		t.Fatalf("notes = %q", notes)
	}
	plist := renderIOSPlist(t, merged)
	for _, want := range []string{
		"<key>NSLocalNetworkUsageDescription</key>\n\t<string>Find &#34;friends&#34; on this network.</string>",
		"<string>_nearby._tcp</string>\n\t\t<string>_nearby._udp</string>",
	} {
		if !strings.Contains(plist, want) {
			t.Errorf("Info.plist missing %q", want)
		}
	}

	// No extensions and no flags: no local network keys at all.
	merged, _ = mergeIOSExtensionPlist(plistApp())
	if plist := renderIOSPlist(t, merged); strings.Contains(plist, "NSLocalNetworkUsageDescription") || strings.Contains(plist, "NSBonjourServices") {
		t.Fatal("default Info.plist has local network keys")
	}
}

func TestIOSExtensionCannotEnableDisabledCameraOrMicrophone(t *testing.T) {
	a := plistApp()
	a.Extensions = []compiledExtension{plistExtension(t, "example.capture/v1", nil, map[string]string{
		"NSCameraUsageDescription":     "Capture a photo.",
		"NSMicrophoneUsageDescription": "Record a voice note.",
	})}
	merged, notes := mergeIOSExtensionPlist(a)
	plist := renderIOSPlist(t, merged)
	for _, key := range []string{"NSCameraUsageDescription", "NSMicrophoneUsageDescription"} {
		if strings.Contains(plist, key) {
			t.Errorf("Info.plist unexpectedly enables %s", key)
		}
		if !strings.Contains(strings.Join(notes, "\n"), key) {
			t.Errorf("missing build note for ignored %s", key)
		}
	}
}

// renderIOSPlist renders Info.plist for a and checks it is well-formed XML.
func renderIOSPlist(t *testing.T, a app) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "Info.plist")
	if err := writeRendered("templates/ios/Info.plist.tmpl", path, a); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	decoder.Strict = true
	for {
		if _, err := decoder.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("Info.plist is not well-formed XML: %v\n%s", err, raw)
		}
	}
	return string(raw)
}

func TestIOSLocalNetworkBonjourFlag(t *testing.T) {
	services, err := parseIOSBonjourServices(" _app._tcp, ,_app._udp ")
	if err != nil || !reflect.DeepEqual(services, []string{"_app._tcp", "_app._udp"}) {
		t.Fatalf("services = %q, %v", services, err)
	}
	if services, err := parseIOSBonjourServices(""); err != nil || services != nil {
		t.Fatalf("empty flag = %q, %v", services, err)
	}
	for _, bad := range []string{"app._tcp", "_app._sctp", "_app._tcp</string>", "_toolongservicename._tcp"} {
		if _, err := parseIOSBonjourServices(bad); err == nil || !strings.Contains(err.Error(), "--ios-bonjour-services") {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
}

func TestExtensionReportListsIOSPlistRequirements(t *testing.T) {
	var report bytes.Buffer
	printExtensionReport(&report, []compiledExtension{plistExtension(t, "example.nearby/v1", []string{"_nearby._tcp"}, map[string]string{
		"NSMotionUsageDescription":          "Count steps.",
		"NSBluetoothAlwaysUsageDescription": "Find devices.",
	})})
	if !strings.Contains(report.String(), "  ios bonjour _nearby._tcp\n  ios usage NSBluetoothAlwaysUsageDescription\n  ios usage NSMotionUsageDescription\n") {
		t.Fatalf("report:\n%s", report.String())
	}
}
