package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidNFCBuildGating(t *testing.T) {
	const (
		permission = `<uses-permission android:name="android.permission.NFC" />`
		feature    = `<uses-feature android:name="android.hardware.nfc" android:required="false" />`
		minSDK     = `android:minSdkVersion="24"`
	)
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidNFC = enabled
		if err := validateDeviceFeatures(a, "android-emu"); err != nil {
			t.Fatal(err)
		}
		manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		wellFormed(t, "Android NFC manifest", manifest)
		if bytes.Contains(manifest, []byte(permission)) != enabled ||
			bytes.Contains(manifest, []byte(feature)) != enabled ||
			bytes.Contains(manifest, []byte("android.permission.NFC")) != enabled ||
			!bytes.Contains(manifest, []byte(minSDK)) {
			t.Fatalf("opt-in=%t: unexpected NFC manifest or minimum SDK", enabled)
		}
		host, err := render("templates/android/NativeActivity.java.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		if want := "boolean nfcEnabled() { return " + strconv.FormatBool(enabled) + "; }"; !bytes.Contains(host, []byte(want)) {
			t.Errorf("generated host is missing %q", want)
		}
		if enabled {
			if validateDeviceFeatures(a, "ios-device") == nil {
				t.Fatal("iOS accepted --android-nfc")
			}
			a.Renderer = "webview"
			if validateDeviceFeatures(a, "android-emu") == nil {
				t.Fatal("WebView accepted --android-nfc")
			}
		}
	}

	// Verify CLI flag parsing and dry-run acceptance/rejection.
	var stdout, stderr bytes.Buffer
	outDir := filepath.Join(t.TempDir(), "nfc-out")
	args := []string{"build", "--platform", "android-emu", "--renderer", "native", "--android-nfc", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run"}
	if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("CLI dry-run with --android-nfc failed (%d): %s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	badArgs := []string{"build", "--platform", "android-emu", "--renderer", "webview", "--android-nfc", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run"}
	if code := run(context.Background(), badArgs, &stdout, &stderr); code == 0 {
		t.Fatal("CLI accepted --android-nfc with --renderer webview")
	}
}

func TestAndroidNFCHostOwnership(t *testing.T) {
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
		{"dispatch", string(services), `else if(request.has("bluetoothLE"))`, `else if(request.has("secureStorage"))`, `else if(request.has("nfc")) nfc.perform(request.getJSONObject("nfc"),admittedAction,owner,taskCallback(this::finish));`},
		{"Back", string(services), "boolean back()", "void resume()", "nfc.cancel()"},
		{"pause", string(services), "void pause()", "void stopped()", "nfc.pause()"},
		{"stop", string(services), "void stopped()", "void ownerLost(", "nfc.cancel()"},
		{"owner loss", string(services), "void ownerLost(", "void save(", "nfc.ownerLost(owner)"},
		{"dispose", string(services), "void dispose()", "void activityResult(", "nfc.dispose()"},
		{"hello caps", string(activity), "Map<String,String> caps =", "Map<String,List<String>> operations =", `caps.put(NfcReader.CAPABILITY, nfc ? "available" : "unavailable")`},
		{"hello ops", string(activity), "Map<String,List<String>> operations =", "JSONObject reply = connect(", `operations.put(NfcReader.CAPABILITY, Collections.singletonList(NfcReader.READ_NDEF))`},
		{"legacy connect", string(activity), "private JSONObject connect(", "private JSONObject request(", `omitUnknownCapability(hello, NfcReader.CAPABILITY, message)`},
		{"frame disposal", string(activity), "void dispose() {", "}", "services.ownerLost(this)"},
		{"current frame", string(activity), "private void apply(Frame ", "private void ack(", `services.run(service,admittedAction,f==current?f:null,`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := androidJavaSection(t, tc.source, tc.start, tc.end)
			if !strings.Contains(section, tc.call) {
				t.Errorf("missing %q in %s", tc.call, section)
			}
		})
	}
}

func TestAndroidNFCLegacyHello(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "NfcLegacyHelloChecks", `
import java.util.*;

class NfcLegacyHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class NfcReader { static final String CAPABILITY = "nfc/v1"; }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { return getJSONObject(key); }
        String optString(String key) { return (String) get(key); }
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

    final int mode;
    int calls;
    NfcLegacyHelloChecks(int mode) { this.mode = mode; }

    JSONObject command(JSONObject request) throws Exception {
        calls++;
        JSONObject hello = request.getJSONObject("hello");
        if (mode == 3 && hello.has("operations")) throw new Exception("nativeui: invalid command");
        JSONObject caps = hello.getJSONObject("capabilities");
        if (mode == 2) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"nfc/v1\""));
        if (mode == 1 && caps.has("nfc/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"nfc/v1\""));
        return hello;
    }

    public static void main(String[] args) throws Exception {
        // Older Go runtime that does not know nfc/v1 succeeds on retry after omitting nfc/v1 from caps & operations.
        NfcLegacyHelloChecks older = new NfcLegacyHelloChecks(1);
        JSONObject accepted = older.connect(
                Map.of("navigation/v1", "available", "nfc/v1", "available"),
                Map.of("nfc/v1", List.of("read-ndef"), "deviceinfo/v1", List.of("info")));
        if (older.calls != 2 || accepted.getJSONObject("capabilities").has("nfc/v1") || accepted.getJSONObject("operations").has("nfc/v1")) {
            throw new AssertionError("legacy retry did not cleanly omit nfc/v1: " + accepted);
        }

        // Loop must terminate cleanly even if a broken peer keeps returning invalid capability "nfc/v1".
        NfcLegacyHelloChecks broken = new NfcLegacyHelloChecks(2);
        JSONObject errorReply = broken.connect(
                Map.of("navigation/v1", "available", "nfc/v1", "unavailable"),
                Map.of("deviceinfo/v1", List.of("info")));
        if (broken.calls != 2 || !errorReply.has("error")) {
            throw new AssertionError("legacy retry did not terminate: calls=" + broken.calls + " reply=" + errorReply);
        }

        // Oldest runtime rejecting operations field omits nfc/v1 too.
        NfcLegacyHelloChecks oldest = new NfcLegacyHelloChecks(3);
        JSONObject minimal = oldest.connect(
                Map.of("navigation/v1", "available", "nfc/v1", "available"),
                Map.of("nfc/v1", List.of("read-ndef")));
        if (oldest.calls != 2 || minimal.getJSONObject("capabilities").has("nfc/v1") || minimal.has("operations")) {
            throw new AssertionError("oldest fallback kept nfc/v1 or operations: " + minimal);
        }
    }
    `+connect+"\n}")
}

func TestAndroidNFCProvider(t *testing.T) {
	fixture, err := os.ReadFile("testdata/NfcReaderFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	production, err := renderandroid.Sources.ReadFile("NfcReader.java")
	if err != nil {
		t.Fatal(err)
	}
	var imports strings.Builder
	for _, line := range strings.Split(string(production), "\n") {
		if strings.HasPrefix(line, "import java.") || strings.HasPrefix(line, "import javax.") {
			imports.WriteString(line + "\n")
		}
	}
	imports.WriteString("import java.util.ArrayList;\nimport java.util.List;\n")
	_, body, ok := strings.Cut(string(production), "final class NfcReader")
	if !ok {
		t.Fatal("missing NfcReader adapter")
	}
	runAndroidJavaFixture(t, "NfcReaderFixture", imports.String()+string(fixture)+"\nfinal class NfcReader"+body)
}
