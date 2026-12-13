import java.net.URLEncoder;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.regex.Pattern;

class AndroidHandoffFixture {
    public static void main(String[] args) throws Exception {
        activeScreenOnly();
        olderBindingStillConnects();

        Activity host = new Activity();
        check(SystemHandoff.operations(host).isEmpty(), "no installed providers");
        host.packages.add("tel");
        check(SystemHandoff.operations(host).equals(List.of("dial")), "dial availability is independent");
        host.packages.add("mailto");
        check(SystemHandoff.operations(host).equals(List.of("mail", "dial")), "mail availability is independent");
        host.packages.add("smsto");
        check(SystemHandoff.operations(host).equals(List.of("mail", "sms", "dial")) && host.launches == 0,
                "discovery probes each handler without launching");

        JSONObject mail = request("mail", "recipient", "demo+tag@example.invalid",
                "subject", "A & B", "body", "Review? &bcc=other@example.invalid#x%0D");
        JSONObject sms = request("sms", "number", "+12025550101", "body", "Sample & subject=test");
        JSONObject dial = request("dial", "number", "+12025550101");
        check(status(host, mail, false).equals("failed") && host.launches == 0, "inactive request launched");
        for (JSONObject invalid : List.of(
                request("call", "number", "+12025550101"),
                request("dial", "number", "*21*1234#"),
                request("dial", "number", "123;ext=1"),
                request("dial", "number", "123%2A"),
                request("dial", "number", 123),
                request("dial", "number", "123", "body", "text"),
                request("dial", "uri", "intent://test", "number", "123"),
                request("sms", "number", "smsto:123?body=test"),
                request("sms", "number", "123", "body", "\u00e9".repeat(2049)),
                request("mail", "recipient", "demo@example.invalid?bcc=other@example.invalid"),
                request("mail", "recipient", "demo%0D@example.invalid"),
                request("mail", "subject", "subject\r\nBcc: other@example.invalid"),
                request("mail", "body", "\u0085"),
                request("mail", "body", String.valueOf((char)0xd800)))) {
            check(status(host, invalid, true).equals("failed") && host.launches == 0, "invalid request launched");
        }

        check(status(host, mail, true).equals("completed"), "mail handoff was not accepted");
        check(host.last.action.equals(Intent.ACTION_SENDTO) && host.last.extras.isEmpty() &&
                host.last.data.value.equals("mailto:demo%2Btag@example.invalid?subject=A%20%26%20B" +
                        "&body=Review%3F%20%26bcc%3Dother%40example.invalid%23x%250D"), "mail fields escaped");
        check(status(host, sms, true).equals("completed"), "SMS handoff was not accepted");
        check(host.last.action.equals(Intent.ACTION_SENDTO) && host.last.data.value.equals("smsto:+12025550101") &&
                host.last.extras.equals(Map.of("sms_body", "Sample & subject=test")), "SMS body held as text");
        check(status(host, dial, true).equals("completed"), "dialer handoff was not accepted");
        check(host.last.action.equals(Intent.ACTION_DIAL) && host.last.data.value.equals("tel:+12025550101") &&
                host.last.extras.isEmpty(), "dialer intent is scoped");
        check(status(host, request("mail"), true).equals("completed") && host.last.data.value.equals("mailto:"),
                "blank mail opens an empty composer");
        check(status(host, request("sms"), true).equals("completed") && host.last.data.value.equals("smsto:"),
                "blank SMS opens an empty composer");

        host.packages.remove("mailto");
        check(status(host, mail, true).equals("unsupported"), "provider disappeared after discovery");
        host.failure = new SecurityException("private intent with demo+tag@example.invalid");
        check(status(host, sms, true).equals("denied"), "security error reported as denial");
        host.failure = new IllegalStateException("private intent with +12025550101");
        check(status(host, dial, true).equals("failed"), "unexpected launcher error reported as failure");
    }

    private static void activeScreenOnly() {
        HandoffHost host = new HandoffHost();
        HandoffHostFixture.Frame frame = host.current;
        JSONObject action = JSON.object("kind", "action", "instance", frame.instance, "revision", 1L);
        JSONObject response = JSON.object("service", JSON.object("handoff", request("dial", "number", "123")));
        JSONObject first = JSON.object("serviceId", "first");
        host.applyMutation(frame, response, first, action, 0, 0, false, null, null, 0, false);
        host.applyMutation(frame, response, first, action, 0, 0, false, null, null, 0, false);
        check(host.applied == 1 && host.failed.isEmpty(), "a repeated reply started a second handoff");

        host.foreground = false;
        host.foregroundGeneration++;
        JSONObject second = JSON.object("serviceId", "second");
        host.applyMutation(frame, response, second, action, 0, 0, false, null, null, 0, false);
        host.foreground = true;
        host.applyMutation(frame, response, second, action, 0, 0, false, null, null, 0, false);
        check(host.applied == 1 && host.failed.equals(List.of("second")), "background reply was deferred or repeated");

        host.applyMutation(frame, response, JSON.object("serviceId", "paused"), action, 0, 0, false, null, null, 0, false);
        check(host.applied == 1 && host.failed.contains("paused"), "pause and resume allowed a stale action");

        frame.revision++;
        host.applyMutation(frame, response, JSON.object("serviceId", "edited"), action, 1, 0, false, null, null, 0, false);
        check(host.applied == 1 && host.failed.contains("edited"), "an edited draft allowed a stale action");
        frame.revision--;
        host.current = new HandoffHostFixture.Frame();
        host.applyMutation(frame, response, JSON.object("serviceId", "departed"), action, 1, 0, false, null, null, 0, false);
        check(host.applied == 1 && host.failed.contains("departed"), "a departed screen allowed a launch");
        host.current = frame;
        host.navigationPending = true;
        host.applyMutation(frame, response, JSON.object("serviceId", "navigating"), action, 1, 0, false, null, null, 0, false);
        check(host.applied == 1 && host.failed.contains("navigating"), "a pending navigation allowed a launch");
        host.navigationPending = false;
        host.windowFocused = false;
        host.applyMutation(frame, response, JSON.object("serviceId", "unfocused"), action, 1, 0, false, null, null, 0, false);
        check(host.applied == 1 && host.failed.contains("unfocused"), "unfocused screen allowed a launch");

        frame.instance = "new-instance";
        host.applyMutation(frame, response, JSON.object("serviceId", "replaced"), action, 1, 0, false, null, null, 0, false);
        check(host.applied == 1 && !host.failed.contains("replaced"), "a replaced instance received an old result");
    }

    private static void olderBindingStillConnects() throws Exception {
        HandoffHost host = new HandoffHost();
        JSONObject connected = host.connect(Map.of(SystemHandoff.CAPABILITY, "available", "lifecycle/v1", "available",
                        "network/v1", "available", "deviceinfo/v1", "available"),
                Map.of(SystemHandoff.CAPABILITY, List.of("dial"), "network/v1", List.of("status", "observe"),
                        "deviceinfo/v1", List.of("info", "battery", "observe-battery")));
        check(!connected.has("error") && host.attempts == 3, "older Go binding could not connect");
    }

    private static String status(Activity host, JSONObject request, boolean foreground) {
        JSONObject outcome = SystemHandoff.open(host, request, foreground);
        check(outcome.fields.keySet().equals(Set.of("status", "message")), "outcome returned device content");
        String message = (String)outcome.opt("message");
        check(!message.contains("@") && !message.contains("+1202") && !message.contains("private"),
                "outcome contains private input or exception text");
        return (String)outcome.opt("status");
    }

    private static JSONObject request(String operation, Object... fields) {
        JSONObject request = new JSONObject();
        request.fields.put("operation", operation);
        for (int i = 0; i < fields.length; i += 2) request.fields.put((String)fields[i], fields[i + 1]);
        return request;
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}

class JSONObject {
    final Map<String, Object> fields = new HashMap<>();
    JSONObject() {}
    JSONObject(Map<String, ?> values) { fields.putAll(values); }
    boolean has(String key) { return fields.containsKey(key); }
    void put(String key, Object value) { fields.put(key, value); }
    Object remove(String key) { return fields.remove(key); }
    Object opt(String key) { return fields.get(key); }
    String optString(String key) { return (String)fields.getOrDefault(key, ""); }
    JSONObject optJSONObject(String key) { return (JSONObject)fields.get(key); }
    JSONObject getJSONObject(String key) { return optJSONObject(key); }
    long optLong(String key) { return ((Number)fields.get(key)).longValue(); }
    Iterator<String> keys() { return fields.keySet().iterator(); }
}

class JSONArray {
    final List<String> entries;
    JSONArray(List<String> entries) { this.entries = entries; }
}

class JSON {
    static JSONObject object(Object... fields) {
        JSONObject object = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) object.put((String)fields[i], fields[i + 1]);
        return object;
    }
}

final class MotionSensors { static final String CAPABILITY = "motion/v1"; static final String STEPS = "steps"; }
final class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
final class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
final class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
final class NfcReader { static final String CAPABILITY = "nfc/v1"; static final String WRITE_NDEF = "write-ndef"; }
final class AudioObserver {
    static final String CAPABILITY = "audio/v1";
    static final String SELECT_ROUTE = "select-route";
    static JSONObject cancelled() { return Services.outcome("cancelled", "Audio route selection cancelled."); }
}
final class BackgroundLocation {
    static final String AUTHORIZE = "authorize-background";
    static final String START = "start-background";
    static final String STOP = "stop-background";
    static final String OBSERVE = "observe-background";
}
final class Passkeys { static final String CAPABILITY = "passkeys/v1"; }
final class Grids { static final String CAPABILITY = "grid/v1"; }
final class VideoPlayer { static final String CAPABILITY = "video/v1"; static final String PICTURE_IN_PICTURE = "picture-in-picture"; }
final class RichText { static final String CAPABILITY = "rich-text/v1"; }
final class StoreReview { static final String CAPABILITY = "store-review/v1"; }
final class PhotoLibrary { static final String CAPABILITY = "photos/v1"; static final String LIBRARY = "library"; static final String PICK_MEDIA = "pick-media"; }
final class KeepAwake { static final class Scope {} }
final class ClipboardAccess { static final class Owner {} }

class HandoffHostFixture {
    static class Frame {
        String instance = "instance", lastHandoff = "", lastAudioRoute = "";
        long revision = 1;
        boolean retired;
    }

    Frame current = new Frame();
    final List<String> failed = new ArrayList<>();
    boolean foreground = true, windowFocused = true, navigationPending, destroyed;
    int foregroundGeneration, applied, attempts;

    boolean hasWindowFocus() { return windowFocused; }
    boolean isFinishing() { return false; }
    void apply(Frame frame, JSONObject response, JSONObject reply, long actionGeneration, long generation, boolean brightnessResult,
            KeepAwake.Scope scope, ClipboardAccess.Owner clipboardOwner, long orientationLease, boolean orientationReceipt) { applied++; }
    void settleService(Frame frame, String id, JSONObject outcome) {
        if (!outcome.optString("status").equals("failed")) throw new AssertionError("stale action reported a launch");
        failed.add(id);
    }

    JSONObject command(JSONObject request) {
        attempts++;
        JSONObject hello = request.optJSONObject("hello");
        JSONObject caps = hello.optJSONObject("capabilities");
        JSONObject modes = hello.optJSONObject("operations");
        for (String capability : List.of(SystemHandoff.CAPABILITY, "lifecycle/v1")) {
            if (caps.has(capability)) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"" + capability + "\""));
            }
        }
        if (modes.has(SystemHandoff.CAPABILITY) ||
                !((JSONArray)modes.opt("network/v1")).entries.equals(List.of("status")) ||
                !((JSONArray)modes.opt("deviceinfo/v1")).entries.equals(List.of("info", "battery"))) {
            throw new AssertionError("downgrade kept unsupported operations");
        }
        return JSON.object("connection", "connected");
    }
}

class Services {
    static JSONObject outcome(String status, String message) {
        JSONObject result = new JSONObject();
        result.fields.put("status", status);
        result.fields.put("message", message);
        return result;
    }
}

class BluetoothLE {
    static final String CAPABILITY = "bluetooth-le/v1";
    static final String GATT_CAPABILITY = "bluetooth-le-gatt/v1";
    static final String SCAN = "scan";
    static final String CONNECT = "connect";
}

class ActivityNotFoundException extends RuntimeException {}

class Activity {
    final Set<String> packages = new HashSet<>();
    RuntimeException failure;
    Intent last;
    int launches;

    Set<String> getPackageManager() { return packages; }
    void startActivity(Intent intent) {
        if (failure != null) throw failure;
        if (intent.resolveActivity(packages) == null) throw new ActivityNotFoundException();
        launches++;
        last = intent;
    }
}

class Intent {
    static final String ACTION_SENDTO = "android.intent.action.SENDTO";
    static final String ACTION_DIAL = "android.intent.action.DIAL";
    final String action;
    final Uri data;
    final Map<String, String> extras = new HashMap<>();

    Intent(String action, Uri data) { this.action = action; this.data = data; }
    void putExtra(String key, String value) { extras.put(key, value); }
    Object resolveActivity(Set<String> packages) {
        String scheme = data.value.substring(0, data.value.indexOf(':'));
        String expected = scheme.equals("tel") ? ACTION_DIAL : ACTION_SENDTO;
        return action.equals(expected) && packages.contains(scheme) ? this : null;
    }
}

class Uri {
    final String value;
    Uri(String value) { this.value = value; }
    static Uri parse(String value) { return new Uri(value); }
    static String encode(String text) { return encode(text, ""); }
    static String encode(String text, String allow) {
        String encoded = URLEncoder.encode(text, StandardCharsets.UTF_8).replace("+", "%20");
        return allow.contains("@") ? encoded.replace("%40", "@") : encoded;
    }
}
