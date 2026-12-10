package main

import (
	"bytes"
	"os"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidBluetoothLEBuildGating(t *testing.T) {
	const (
		scan    = `<uses-permission android:name="android.permission.BLUETOOTH_SCAN" android:usesPermissionFlags="neverForLocation" />`
		feature = `<uses-feature android:name="android.hardware.bluetooth_le" android:required="false" />`
		minSDK  = `android:minSdkVersion="24"`
	)
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.BluetoothLE = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatal(err)
		}
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, "Android Bluetooth LE manifest", manifest)
		if bytes.Contains(manifest, []byte(scan)) != enabled || bytes.Contains(manifest, []byte(feature)) != enabled ||
			bytes.Contains(manifest, []byte("android.permission.BLUETOOTH_SCAN")) != enabled || !bytes.Contains(manifest, []byte(minSDK)) {
			t.Fatalf("opt-in=%t: unexpected BLE manifest or minimum SDK", enabled)
		}
		for _, permission := range []string{"ACCESS_FINE_LOCATION", "ACCESS_COARSE_LOCATION", "BLUETOOTH_CONNECT", "BLUETOOTH_ADVERTISE", "BLUETOOTH_ADMIN"} {
			if bytes.Contains(manifest, []byte(permission)) {
				t.Errorf("unexpected permission %q", permission)
			}
		}
		host, err := render("templates/android/NativeActivity.java.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		if want := "boolean bluetoothLEEnabled() { return " + strconv.FormatBool(enabled) + "; }"; !bytes.Contains(host, []byte(want)) {
			t.Errorf("generated host is missing %q", want)
		}
		if enabled {
			if validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted the Android BLE opt-in")
			}
			a.Renderer = "webview"
			if validateDeviceFeatures(a, "android-emu") == nil {
				t.Fatal("WebView accepted the Android BLE opt-in")
			}
		}
	}
}

func TestAndroidBluetoothLEHostOwnership(t *testing.T) {
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source, start, end, call string
	}{
		{"Back", string(services), "boolean back()", "void resume()", "bluetoothLE.cancel()"},
		{"pause", string(services), "void pause()", "void stopped()", "bluetoothLE.pause()"},
		{"stop", string(services), "void stopped()", "void ownerLost(", "bluetoothLE.cancel()"},
		{"owner loss", string(services), "void ownerLost(", "void save(", "bluetoothLE.ownerLost(owner)"},
		{"frame disposal", string(activity), "void dispose() {", "}", "services.ownerLost(this)"},
		{"current frame", string(activity), "private void apply(Frame ", "private void ack(", `services.run(response.optJSONObject("service"),admittedAction,f==current?f:null,`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := androidJavaSection(t, tc.source, tc.start, tc.end)
			if !strings.Contains(section, tc.call) {
				t.Errorf("missing %q in %s", tc.call, section)
			}
		})
	}
}

func TestAndroidBluetoothLEProvider(t *testing.T) {
	fixture, err := os.ReadFile("testdata/BluetoothLEFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	production, err := renderandroid.Sources.ReadFile("BluetoothLE.java")
	if err != nil {
		t.Fatal(err)
	}
	var imports strings.Builder
	for _, line := range strings.Split(string(production), "\n") {
		if strings.HasPrefix(line, "import java.") || strings.HasPrefix(line, "import javax.") {
			imports.WriteString(line + "\n")
		}
	}
	_, body, ok := strings.Cut(string(production), "final class BluetoothLE")
	if !ok {
		t.Fatal("missing BluetoothLE adapter")
	}
	runAndroidJavaFixture(t, "BluetoothLEFixture", imports.String()+string(fixture)+"\nfinal class BluetoothLE"+body)
}
