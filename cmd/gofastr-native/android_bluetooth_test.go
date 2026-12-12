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
		connect = `<uses-permission android:name="android.permission.BLUETOOTH_CONNECT" />`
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
		if bytes.Contains(manifest, []byte(scan)) != enabled ||
			bytes.Contains(manifest, []byte(connect)) != enabled ||
			bytes.Contains(manifest, []byte(feature)) != enabled ||
			bytes.Contains(manifest, []byte("android.permission.BLUETOOTH_SCAN")) != enabled ||
			bytes.Contains(manifest, []byte("android.permission.BLUETOOTH_CONNECT")) != enabled ||
			!bytes.Contains(manifest, []byte(minSDK)) {
			t.Fatalf("opt-in=%t: unexpected BLE manifest or minimum SDK", enabled)
		}
		for _, permission := range []string{"ACCESS_FINE_LOCATION", "ACCESS_COARSE_LOCATION", "BLUETOOTH_ADVERTISE", "BLUETOOTH_ADMIN"} {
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
		{"stop cancel", string(services), "void stopped()", "void ownerLost(", "bluetoothLE.cancel()"},
		{"stop sessions", string(services), "void stopped()", "void ownerLost(", "bluetoothLE.closeSessions()"},
		{"owner loss", string(services), "void ownerLost(", "void save(", "bluetoothLE.ownerLost(owner)"},
		{"frame disposal", string(activity), "void dispose() {", "}", "services.ownerLost(this)"},
		{"current frame", string(activity), "private void apply(Frame ", "private void ack(", `services.run(service,admittedAction,f==current?f:null,`},
		{"hello operations", string(activity), "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", "BluetoothLE.operations()"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := androidJavaSection(t, tc.source, tc.start, tc.end)
			if !strings.Contains(section, tc.call) {
				t.Errorf("missing %q in %s", tc.call, section)
			}
		})
	}
}

func TestAndroidBluetoothLELegacyHelloDowngrade(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "    private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "BluetoothLEHelloDowngrade", `
import java.util.*;

public class BluetoothLEHelloDowngrade {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class BluetoothLE {
        static final String CAPABILITY = "bluetooth-le/v1";
        static final String GATT_CAPABILITY = "bluetooth-le-gatt/v1";
        static final String SCAN = "scan";
        static final String CONNECT = "connect";
    }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { Object v = get(key); return v == null ? "" : v.toString(); }
    }
    static class JSONArray extends ArrayList<String> {
        JSONArray(List<String> values) { super(values); }
    }
    static class JSON {
        static JSONObject object(Object... fields) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
            return result;
        }
    }

    final int mode; // 0 = modern, 1 = scan-only bluetooth-le/v1, 2 = rejects bluetooth-le/v1 capability, 3 = rejects operations field
    int calls;
    BluetoothLEHelloDowngrade(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 3 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (mode == 2 && caps.has("bluetooth-le/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"bluetooth-le/v1\""));
        }
        // The scan-only runtime at d7fc656c rejects unknown capabilities.
        // It echoes all valid operation names, including GATT names.
        if (mode == 1 && caps.has("bluetooth-le-gatt/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"bluetooth-le-gatt/v1\""));
        }
        return hello;
    }

    public static void main(String[] args) throws Exception {
        List<String> allOps = List.of("scan", "connect", "disconnect", "read", "write", "read-notifications");
        Map<String, String> caps = Map.of("bluetooth-le/v1", "available", "lifecycle/v1", "available");
        Map<String, List<String>> ops = Map.of("bluetooth-le/v1", allOps);

        BluetoothLEHelloDowngrade modern = new BluetoothLEHelloDowngrade(0);
        JSONObject modernAccepted = modern.connect(caps, ops);
        if (modern.calls != 1 || !modernAccepted.getJSONObject("capabilities").has("bluetooth-le-gatt/v1")
                || !allOps.equals(modernAccepted.getJSONObject("operations").get("bluetooth-le/v1"))) {
            throw new AssertionError("modern connect failed: " + modernAccepted);
        }

        BluetoothLEHelloDowngrade scanOnly = new BluetoothLEHelloDowngrade(1);
        JSONObject scanOnlyAccepted = scanOnly.connect(caps, ops);
        if (scanOnly.calls != 2 || !List.of("scan").equals(scanOnlyAccepted.getJSONObject("operations").get("bluetooth-le/v1"))) {
            throw new AssertionError("scan-only downgrade failed: " + scanOnlyAccepted);
        }

        BluetoothLEHelloDowngrade noBle = new BluetoothLEHelloDowngrade(2);
        JSONObject noBleAccepted = noBle.connect(caps, ops);
        if (noBle.calls != 2 || noBleAccepted.getJSONObject("capabilities").has("bluetooth-le/v1")
                || noBleAccepted.getJSONObject("capabilities").has("bluetooth-le-gatt/v1")
                || noBleAccepted.getJSONObject("operations").has("bluetooth-le/v1")) {
            throw new AssertionError("unknown bluetooth-le capability was not omitted: " + noBleAccepted);
        }

        BluetoothLEHelloDowngrade ancient = new BluetoothLEHelloDowngrade(3);
        JSONObject ancientAccepted = ancient.connect(caps, ops);
        if (ancient.calls != 2 || ancientAccepted.has("operations")
                || ancientAccepted.getJSONObject("capabilities").has("bluetooth-le-gatt/v1")
                || ancientAccepted.getJSONObject("capabilities").has("bluetooth-le/v1")) {
            throw new AssertionError("ancient hello downgrade failed: " + ancientAccepted);
        }
    }
`+connect+"\n}")
}

func TestAndroidBluetoothLEProvider(t *testing.T) {
	fixture, err := os.ReadFile("testdata/BluetoothLEFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	scanSource, err := renderandroid.Sources.ReadFile("BluetoothLE.java")
	if err != nil {
		t.Fatal(err)
	}
	gattSource, err := renderandroid.Sources.ReadFile("BluetoothLEGatt.java")
	if err != nil {
		t.Fatal(err)
	}
	seenImports := map[string]bool{}
	var imports strings.Builder
	for _, src := range []string{string(scanSource), string(gattSource)} {
		for _, line := range strings.Split(src, "\n") {
			if (strings.HasPrefix(line, "import java.") || strings.HasPrefix(line, "import javax.")) && !seenImports[line] {
				seenImports[line] = true
				imports.WriteString(line + "\n")
			}
		}
	}
	_, scanBody, ok := strings.Cut(string(scanSource), "final class BluetoothLE")
	if !ok {
		t.Fatal("missing BluetoothLE adapter")
	}
	_, gattBody, ok := strings.Cut(string(gattSource), "final class BluetoothLEGatt")
	if !ok {
		t.Fatal("missing BluetoothLEGatt adapter")
	}
	activitySource, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	serviceSource, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	activity, services := string(activitySource), string(serviceSource)
	mutate := androidJavaSection(t, activity, "    private void mutate(Frame f,String kind,JSONObject extras,Map<String,String> extra,Runnable accepted,Runnable rejected,Long brightnessReceipt,Long orientationReceipt) {", "    private void fenceNavigation")
	apply := androidJavaSection(t, activity, "    private void apply(Frame f,", "    private void settleService(")
	lifecycle := androidJavaSection(t, activity, "    private void endForegroundScreen()", "    private boolean orientationForeground(") +
		androidJavaSection(t, activity, "    @Override protected void onPause()", "    @Override protected void onSaveInstanceState(") +
		androidJavaSection(t, activity, "    @Override protected void onResume()", "    @Override public void onConfigurationChanged(") +
		"    long actionGeneration(String kind) {\n" +
		strings.ReplaceAll(androidJavaSection(t, mutate, "        boolean activeWindow", "        KeepAwake.Scope scope"), "android.os.Build", "Build") +
		"        return actionGeneration;\n    }\n" +
		"    boolean admitted(Frame f, long actionGeneration) {\n" +
		androidJavaSection(t, apply, "        boolean admittedAction", "        if(response.has(\"files\"))") +
		"        return admittedAction;\n    }\n"
	admission := androidJavaSection(t, services,
		"long orientationLease,Consumer<JSONObject> callback) {\n", "        try {\n            if(request.has(\"calendar\"))")
	admission = strings.TrimPrefix(admission, "long orientationLease,Consumer<JSONObject> callback) {\n")
	dispatch := androidJavaSection(t, services, "            else if(request.has(\"bluetoothLE\"))", "            else if(request.has(\"secureStorage\"))")
	body := strings.NewReplacer(
		"    // Production activity lifecycle and action lease\n", lifecycle,
		"        // Production service admission\n", admission,
		"        // Production BLE dispatch\n", dispatch,
	).Replace(string(fixture))
	source := imports.String() + body + "\nfinal class BluetoothLE" + scanBody + "\nfinal class BluetoothLEGatt" + gattBody
	t.Run("provider", func(t *testing.T) { runAndroidJavaFixture(t, "BluetoothLEFixture", source) })
	for _, scenario := range []string{"read-retry", "write-retry", "notification-cleanup", "stale-action"} {
		t.Run(scenario, func(t *testing.T) { runAndroidJavaFixture(t, "BluetoothLEFixture", source, scenario) })
	}
}
