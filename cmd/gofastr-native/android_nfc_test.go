package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/nfc"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidNFCBuildGating(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
		{"hello ops", string(activity), "Map<String,List<String>> operations =", "JSONObject reply = connect(", `operations.put(NfcReader.CAPABILITY, NfcReader.operations())`},
		{"legacy connect capability", string(activity), "private JSONObject connect(", "private JSONObject request(", `omitUnknownCapability(hello, NfcReader.CAPABILITY, message)`},
		{"legacy connect write-ndef", string(activity), "private JSONObject connect(", "private JSONObject request(", `omitCapabilityOperation(hello, NfcReader.CAPABILITY, nfcOps, NfcReader.WRITE_NDEF)`},
		{"frame disposal", string(activity), "void dispose() {", "\n    }", "services.ownerLost(this)"},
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
	t.Parallel()
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "private JSONObject connect(", "    private JSONObject request(")
	runAndroidJavaFixture(t, "NfcLegacyHelloChecks", `
import java.util.*;

class NfcLegacyHelloChecks {
`+androidConnectCapabilities+`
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
        JSONObject ops = hello.optJSONObject("operations");
        if (mode == 7) return JSON.object("error", JSON.object("message", "nativeui: invalid operation \"write-ndef\" for capability \"nfc/v1\""));
        if (mode == 6 && ops != null && ops.has("nfc/v1") && ((List<?>) ops.get("nfc/v1")).contains("write-ndef")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid operation for capability \"nfc/v1\""));
        }
        if (mode == 5 && ops != null && ops.has("nfc/v1") && ((List<?>) ops.get("nfc/v1")).contains("write-ndef")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid operation \"write-ndef\" for capability \"nfc/v1\""));
        }
        if (mode == 4 && caps.has("lifecycle/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        if (mode == 2) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"nfc/v1\""));
        if (mode == 1 && caps.has("nfc/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"nfc/v1\""));
        return hello;
    }

    public static void main(String[] args) throws Exception {
        // Older Go runtime that does not know nfc/v1 succeeds on retry after omitting nfc/v1 from caps & operations.
        NfcLegacyHelloChecks older = new NfcLegacyHelloChecks(1);
        JSONObject accepted = older.connect(
                Map.of("navigation/v1", "available", "nfc/v1", "available"),
                Map.of("nfc/v1", List.of("read-ndef", "write-ndef"), "deviceinfo/v1", List.of("info")));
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
                Map.of("nfc/v1", List.of("read-ndef", "write-ndef")));
        if (oldest.calls != 2 || minimal.getJSONObject("capabilities").has("nfc/v1") || minimal.has("operations")) {
            throw new AssertionError("oldest fallback kept nfc/v1 or operations: " + minimal);
        }

        // Runtime rejecting lifecycle/v1 omits nfc/v1 from both capabilities and operations.
        NfcLegacyHelloChecks preLifecycle = new NfcLegacyHelloChecks(4);
        JSONObject downgraded = preLifecycle.connect(
                Map.of("navigation/v1", "available", "lifecycle/v1", "available", "nfc/v1", "available"),
                Map.of("nfc/v1", List.of("read-ndef", "write-ndef"), "deviceinfo/v1", List.of("info", "battery", "locale")));
        if (preLifecycle.calls != 2 || downgraded.getJSONObject("capabilities").has("nfc/v1") || downgraded.getJSONObject("operations").has("nfc/v1")) {
            throw new AssertionError("lifecycle fallback kept nfc/v1: " + downgraded);
        }

        // Older Go runtime supporting read-ndef only rejects write-ndef specifically -> strips only write-ndef.
        NfcLegacyHelloChecks readOnlySpecific = new NfcLegacyHelloChecks(5);
        JSONObject downgradedSpecific = readOnlySpecific.connect(
                Map.of("navigation/v1", "available", "nfc/v1", "available"),
                Map.of("nfc/v1", List.of("read-ndef", "write-ndef"), "deviceinfo/v1", List.of("info")));
        if (readOnlySpecific.calls != 2
                || !"available".equals(downgradedSpecific.getJSONObject("capabilities").get("nfc/v1"))
                || !List.of("read-ndef").equals(downgradedSpecific.getJSONObject("operations").get("nfc/v1"))) {
            throw new AssertionError("selective write-ndef downgrade (specific) failed: " + downgradedSpecific);
        }

        // Older Go runtime rejecting write-ndef with generic nfc/v1 op error -> strips only write-ndef.
        NfcLegacyHelloChecks readOnlyGeneric = new NfcLegacyHelloChecks(6);
        JSONObject downgradedGeneric = readOnlyGeneric.connect(
                Map.of("navigation/v1", "available", "nfc/v1", "available"),
                Map.of("nfc/v1", List.of("read-ndef", "write-ndef")));
        if (readOnlyGeneric.calls != 2
                || !"available".equals(downgradedGeneric.getJSONObject("capabilities").get("nfc/v1"))
                || !List.of("read-ndef").equals(downgradedGeneric.getJSONObject("operations").get("nfc/v1"))) {
            throw new AssertionError("selective write-ndef downgrade (generic) failed: " + downgradedGeneric);
        }

        // Broken peer always returning invalid write-ndef error terminates after stripping once.
        NfcLegacyHelloChecks brokenWrite = new NfcLegacyHelloChecks(7);
        JSONObject brokenWriteReply = brokenWrite.connect(
                Map.of("navigation/v1", "available", "nfc/v1", "available"),
                Map.of("nfc/v1", List.of("read-ndef", "write-ndef")));
        if (brokenWrite.calls != 2 || !brokenWriteReply.has("error")) {
            throw new AssertionError("broken write-ndef retry did not terminate: calls=" + brokenWrite.calls + " reply=" + brokenWriteReply);
        }
    }
    `+connect+"\n}")
}

func TestAndroidNFCHelloOperationAdvertisement(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	helloBuild := androidJavaSection(t, string(activity), "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	passkeySupport := androidJavaSection(t, string(activity), "    private void applyPasskeySupport(", "    private JSONObject connect(")
	source := `import java.util.*;

class NfcHelloAdvertisementChecks {
    static class android {
        static class speech {
            static class SpeechRecognizer {
                static boolean isRecognitionAvailable(Object ctx) { return false; }
            }
        }
    }
    static class AppSettings {
        static final String OPEN_APP = "open-app";
        static boolean available(Object host) { return true; }
    }
    static class Browser { static boolean available(Object host) { return false; } }
    static class StatusBar {
        static final String CAPABILITY = "status-bar/v1";
        static List<String> operations() { return List.of("light-icons", "dark-icons", "reset"); }
    }
    static class StoreReview {
        static final String CAPABILITY = "store-review/v1";
        static boolean available(Object host) { return false; }
        static List<String> operations() { return List.of("request"); }
    }
    static class Speech {
        static boolean canSpeak(Object host) { return false; }
        static boolean hasLocalRecognizer(Object host) { return false; }
    }
    static class OAuthLogin {
        static final String CAPABILITY = "oauth-web-login/v1";
        static final String OPERATION = "login";
    }
    static class ScreenOrientation {
        static final String CAPABILITY = "screen-orientation/v1";
        static List<String> operations() { return List.of("portrait", "landscape", "reset"); }
    }
    static class Push { static boolean available() { return false; } }
    static class Contacts { static List<String> modes(Object host, boolean provider) { return Collections.emptyList(); } }
    static class AudioObserver {
        static List<String> operations(Object host, boolean record) { return List.of("observe-route"); }
    }
    static class MediaControls {
        static List<String> operations() { throw new AssertionError("background audio disabled"); }
    }
    static class Geofences {
        static final String REGISTER = "register-geofence", REMOVE = "remove-geofence";
        static final String LIST = "list-geofences", OBSERVE = "observe-geofences";
        static boolean available(Object host) { throw new AssertionError("geofences disabled"); }
    }
    static class BackgroundLocation {
        static final String AUTHORIZE = "authorize-background", START = "start-background";
        static final String STOP = "stop-background", OBSERVE = "observe-background";
        static boolean available(Object host) { throw new AssertionError("background location disabled"); }
        static List<String> operations() { throw new AssertionError("background location disabled"); }
    }
    static class Passkeys {
        static final String CAPABILITY = "passkeys/v1";
        static List<String> operations() { throw new AssertionError("passkeys disabled"); }
    }
    static class MotionSensors {
        static final String CAPABILITY = "motion/v1";
        static List<String> available(Object host) { return Collections.emptyList(); }
        static List<String> available(Object host, boolean steps) { return Collections.emptyList(); }
    }
    static class SystemHandoff {
        static final String CAPABILITY = "system-handoff/v1";
        static List<String> operations(Object host) { return Collections.emptyList(); }
    }
    static class Extensions {
        static boolean seedStaleNfcOp;
        static class Discovery {
            final Map<String,String> capabilities = Collections.emptyMap();
            final Map<String,List<String>> operations = new LinkedHashMap<>();
        }
        static Discovery discover(Object host) {
            Discovery result = new Discovery();
            if (seedStaleNfcOp) result.operations.put(NfcReader.CAPABILITY, List.of(NfcReader.READ_NDEF));
            return result;
        }
    }
    static class Grids { static final String CAPABILITY = "grid/v1"; }
    static class RichText { static final String CAPABILITY = "rich-text/v1"; }
    static class VideoPlayer {
        static final String CAPABILITY = "video/v1";
        static final String PICTURE_IN_PICTURE = "picture-in-picture";
        static List<String> operations(Object host, boolean pip) { return List.of("play-local", "play-stream", "seek"); }
    }
    static class PhotoLibrary {
        static final String CAPABILITY = "photos/v1";
        static final String PICK_MEDIA = "pick-media";
        static boolean saveAvailable() { return false; }
        static List<String> mergeOperations(List<String> ops, boolean pick, boolean save, boolean pickMedia) {
            if (pick || save || pickMedia || ops != null) throw new AssertionError("photos disabled");
            return Collections.emptyList();
        }
    }
    static class PdfPrint { static boolean available(Object host) { return false; } }
    static class StreamShare { static final String CAPABILITY = "sharing/v1"; }
    static class DocumentBookmarks { static final String OPERATION = "bookmarks"; }
    static class FolderImport { static final String OPERATION = "folder-import"; }
    static class MultiImport { static final String OPERATION = "multi-import"; }
    static class BluetoothLE {
        static final String CAPABILITY = "bluetooth-le/v1";
        static final String SCAN = "scan";
        static boolean available(Object host) { return false; }
        static List<String> operations() { throw new AssertionError("Bluetooth disabled"); }
    }
    static class NfcReader {
        static final String CAPABILITY = "nfc/v1";
        static final String READ_NDEF = "read-ndef";
        static final String WRITE_NDEF = "write-ndef";
        static boolean hardwareAvailable;
        static boolean available(Object host) { return hardwareAvailable; }
        static List<String> operations() { return List.of(READ_NDEF, WRITE_NDEF); }
    }
    static class ThermalStatus { static boolean available(Object host) { return false; } }
    static class WindowBrightness {
        static final String CAPABILITY = "window-brightness/v1";
        static final String SET = "set", RESET = "reset";
    }
    static class ServicesStub {
        boolean supportsOAuth() { return false; }
        boolean supportsPasskeys() { return false; }
        List<String> iapOperations() { return Collections.emptyList(); }
        List<String> clipboardOperations() { return List.of("read", "write"); }
        List<String> sharingOperations() { return List.of("text", "files"); }
        boolean supportsFileStreams() { return false; }
        boolean supportsDocumentScan() { return false; }
        boolean supportsDocumentBookmarks() { return false; }
        boolean supportsFolderImport() { return false; }
        boolean supportsMultiImport() { return false; }
        boolean supportsMediaPick() { return false; }
    }

    final ServicesStub services = new ServicesStub();
    boolean microphoneEnabled() { return false; }
    boolean backgroundAudioEnabled() { return false; }
    boolean pictureInPictureEnabled() { return false; }
    boolean stepsEnabled() { return false; }
    boolean contactsProviderEnabled() { return false; }
    boolean geofencesEnabled() { return false; }
    boolean backgroundLocationEnabled() { return false; }
    boolean incomingSharesEnabled() { return false; }
    boolean locationEnabled() { return false; }
    boolean secureStorageEnabled() { return false; }
    boolean networkStatusEnabled() { return false; }
    boolean widgetsEnabled() { return false; }
    boolean backgroundRefreshEnabled() { return false; }
    Map<String,Integer> backgroundJobIDs() { return Collections.emptyMap(); }
    boolean calendarProviderEnabled() { return false; }
` + passkeySupport + `

    String buildHelloJson(boolean nfcAvailable, boolean seedStaleNfcOp) {
        NfcReader.hardwareAvailable = nfcAvailable;
        Extensions.seedStaleNfcOp = seedStaleNfcOp;
        ` + helloBuild + `
        if (nfcAvailable) {
            if (!"available".equals(caps.get(NfcReader.CAPABILITY))) {
                throw new AssertionError("expected nfc/v1 available, got " + caps.get(NfcReader.CAPABILITY));
            }
            if (!List.of(NfcReader.READ_NDEF, NfcReader.WRITE_NDEF).equals(operations.get(NfcReader.CAPABILITY))) {
                throw new AssertionError("expected nfc/v1 read-ndef and write-ndef ops, got " + operations.get(NfcReader.CAPABILITY));
            }
        } else {
            if (!"unavailable".equals(caps.get(NfcReader.CAPABILITY))) {
                throw new AssertionError("expected nfc/v1 unavailable, got " + caps.get(NfcReader.CAPABILITY));
            }
            if (operations.containsKey(NfcReader.CAPABILITY)) {
                throw new AssertionError("unavailable nfc/v1 must not advertise operations: " + operations.get(NfcReader.CAPABILITY));
            }
        }
        return toJson(caps, operations);
    }

    private static String quote(String s) {
        return "\"" + s.replace("\\", "\\\\").replace("\"", "\\\"") + "\"";
    }

    private static String toJson(Map<String,String> caps, Map<String,List<String>> operations) {
        StringBuilder sb = new StringBuilder();
        sb.append("{\"minimum\":1,\"maximum\":1,\"renderer\":\"android\",\"capabilities\":{");
        boolean first = true;
        for (Map.Entry<String,String> e : caps.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append(quote(e.getKey())).append(':').append(quote(e.getValue()));
        }
        sb.append("},\"operations\":{");
        first = true;
        for (Map.Entry<String,List<String>> e : operations.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append(quote(e.getKey())).append(":[");
            boolean firstOp = true;
            for (String op : e.getValue()) {
                if (!firstOp) sb.append(',');
                firstOp = false;
                sb.append(quote(op));
            }
            sb.append(']');
        }
        sb.append("}}");
        return sb.toString();
    }

    public static void main(String[] args) {
        NfcHelloAdvertisementChecks host = new NfcHelloAdvertisementChecks();
        System.out.println(host.buildHelloJson(false, false));
        System.out.println(host.buildHelloJson(false, true));
        System.out.println(host.buildHelloJson(true, false));
    }
}
`
	path := filepath.Join(t.TempDir(), "NfcHelloAdvertisementChecks.java")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(java, path).CombinedOutput()
	if err != nil {
		t.Fatalf("Java fixture NfcHelloAdvertisementChecks: %v\n%s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 hello payloads, got %d:\n%s", len(lines), output)
	}
	for i, tc := range []struct {
		name      string
		available bool
	}{
		{"unavailable", false},
		{"unavailable with pre-seeded extension op", false},
		{"available", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hello nativeui.Hello
			if err := json.Unmarshal([]byte(lines[i]), &hello); err != nil {
				t.Fatalf("unmarshal hello: %v\n%s", err, lines[i])
			}
			contract, err := nativeui.Negotiate(hello)
			if err != nil {
				t.Fatalf("nativeui.Negotiate rejected Android hello: %v\n%s", err, lines[i])
			}
			ops, hasKey := hello.Operations[nativeui.CapabilityNFC]
			if tc.available {
				if contract.Capabilities[nativeui.CapabilityNFC] != nativeui.SupportAvailable {
					t.Fatalf("expected nfc/v1 available, got %q", contract.Capabilities[nativeui.CapabilityNFC])
				}
				if !hasKey || !slices.Equal(ops, []string{nfc.ReadNDEF, nfc.WriteNDEF}) ||
					contract.OperationSupport(nativeui.CapabilityNFC, nfc.ReadNDEF) != nativeui.SupportAvailable ||
					contract.OperationSupport(nativeui.CapabilityNFC, nfc.WriteNDEF) != nativeui.SupportAvailable {
					t.Fatalf("expected nfc/v1 read-ndef and write-ndef operations, got key=%t ops=%v", hasKey, ops)
				}
			} else {
				if contract.Capabilities[nativeui.CapabilityNFC] != nativeui.SupportUnavailable {
					t.Fatalf("expected nfc/v1 unavailable, got %q", contract.Capabilities[nativeui.CapabilityNFC])
				}
				if hasKey ||
					contract.OperationSupport(nativeui.CapabilityNFC, nfc.ReadNDEF) != nativeui.SupportUnavailable ||
					contract.OperationSupport(nativeui.CapabilityNFC, nfc.WriteNDEF) != nativeui.SupportUnavailable {
					t.Fatalf("unavailable nfc/v1 must not advertise operations: key=%t ops=%v", hasKey, ops)
				}
			}
		})
	}
}

func TestAndroidNFCProvider(t *testing.T) {
	t.Parallel()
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
	imports.WriteString("import java.util.ArrayList;\n")
	_, body, ok := strings.Cut(string(production), "final class NfcReader")
	if !ok {
		t.Fatal("missing NfcReader adapter")
	}
	source := imports.String() + string(fixture) + "\nfinal class NfcReader" + body
	for _, group := range []string{
		"provider",
		"lifecycle",
		"cancel-during-connect",
		"write-provider",
		"write-lifecycle",
		"write-cancel-during-connect",
		"format-cancel-during-connect",
	} {
		t.Run(group, func(t *testing.T) {
			t.Parallel()
			runAndroidJavaFixture(t, "NfcReaderFixture", source, group)
		})
	}
	for _, tc := range []struct{ group, hook, call string }{
		{"cancel-before-connect", "ndef.beforeIO.run();", "ndef.connect();"},
		{"cancel-before-read", "ndef.beforeIO.run();", "message = ndef.getNdefMessage();"},
		{"write-cancel-before-connect", "writable.beforeIO.run();", "writable.connect();"},
		{"write-cancel-before-write", "writable.beforeIO.run();", "writable.writeNdefMessage(task.write.message);"},
		{"format-cancel-before-connect", "formatable.beforeIO.run();", "formatable.connect();"},
		{"format-cancel-before-format", "formatable.beforeIO.run();", "formatable.format(task.write.message);"},
	} {
		t.Run(tc.group, func(t *testing.T) {
			t.Parallel()
			if strings.Count(body, tc.call) != 1 {
				t.Fatalf("expected one call site for %s", tc.call)
			}
			// Pause after the production retirement check, immediately before NFC I/O.
			paused := strings.Replace(body, tc.call, tc.hook+"\n            "+tc.call, 1)
			runAndroidJavaFixture(t, "NfcReaderFixture", imports.String()+string(fixture)+"\nfinal class NfcReader"+paused, tc.group)
		})
	}
}
