package main

import (
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderarcore "github.com/DonaldMurillo/gofastr-native/render/android/arcore"
)

// serviceFactoryFixture returns an interface with the renderer's real
// Extensions.ServiceFactory perform overloads, for Java fixtures that declare
// their own ExtensionHost and JSONObject stubs.
func serviceFactoryFixture(t *testing.T) string {
	t.Helper()
	source, err := renderandroid.Sources.ReadFile("Extensions.java")
	if err != nil {
		t.Fatal(err)
	}
	abstract := androidJavaSection(t, string(source),
		"        void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception;",
		"\n")
	defaults := androidJavaSection(t, string(source),
		"        /**\n         * Runs a compiled service request.",
		"        /** Called when the host Activity pauses")
	return "interface ServiceFactory {\n" + abstract + "\n" + defaults + "}\n"
}

// TestAndroidServicesPassAdmittedFlagToScanAndAR runs the renderer's scan and
// ar dispatch and checks that each passes admitted only for a current
// foreground action, and never calls the overload without the flag.
func TestAndroidServicesPassAdmittedFlagToScanAndAR(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	dispatch := androidJavaSection(t, string(source),
		`            else if(request.has("scan")) {`,
		`            else finish(outcome("unsupported","This service is unavailable."));`)
	runAndroidJavaFixture(t, "ScanARDispatch", `import java.util.*;
import java.util.function.*;
class ScanARDispatch {
    boolean foreground = true, disposed;
    final ExtensionHost host = new ExtensionHost();
    final List<JSONObject> finished = new ArrayList<>();
    void finish(JSONObject value) { finished.add(value); }
    Consumer<JSONObject> taskCallback(Consumer<JSONObject> next) { return next; }
    static JSONObject outcome(String status, String message) { return new JSONObject(Map.of("status", status)); }
    void run(JSONObject request, boolean admittedAction, Object owner) throws Exception {
        if (false) {}
`+dispatch+`
    }
    static void expect(String capability, boolean admittedAction, boolean foreground, boolean disposed, boolean want) throws Exception {
        Recorder recorder = new Recorder();
        Extensions.services.clear();
        Extensions.services.put(capability, recorder);
        ScanARDispatch services = new ScanARDispatch();
        services.foreground = foreground;
        services.disposed = disposed;
        Object owner = new Object();
        String key = capability.equals("scanner/v1") ? "scan" : "ar";
        JSONObject payload = new JSONObject(Map.of());
        services.run(new JSONObject(Map.of(key, payload)), admittedAction, owner);
        String where = capability + " admittedAction=" + admittedAction + " foreground=" + foreground + " disposed=" + disposed;
        if (recorder.calls != 1 || recorder.request != payload) throw new AssertionError(where + " did not reach the factory once");
        if (recorder.admitted != want) throw new AssertionError(where + " passed admitted=" + recorder.admitted);
        if (recorder.owner != owner) throw new AssertionError(where + " did not pass the owner");
    }
    public static void main(String[] args) throws Exception {
        for (String capability : List.of("scanner/v1", "ar/v1")) {
            expect(capability, true, true, false, true);
            expect(capability, false, true, false, false);
            expect(capability, true, false, false, false);
            expect(capability, true, true, true, false);
        }
        Extensions.services.clear();
        ScanARDispatch services = new ScanARDispatch();
        services.run(new JSONObject(Map.of("scan", new JSONObject(Map.of()))), true, null);
        services.run(new JSONObject(Map.of("ar", new JSONObject(Map.of()))), true, null);
        if (services.finished.size() != 2) throw new AssertionError("missing factories did not settle");
        for (JSONObject value : services.finished) {
            if (!"unsupported".equals(value.fields.get("status"))) throw new AssertionError(value.fields);
        }
    }
}
`+serviceFactoryFixture(t)+`
class ExtensionHost {}
class JSONObject {
    final Map<String, Object> fields;
    JSONObject(Map<String, Object> fields) { this.fields = fields; }
    boolean has(String key) { return fields.containsKey(key); }
    JSONObject getJSONObject(String key) { return (JSONObject) fields.get(key); }
}
// Extensions.ServiceFactory names the top-level ServiceFactory through
// RendererServiceFactory, because a nested interface cannot extend the
// top-level interface it shadows.
class Extensions {
    interface ServiceFactory extends RendererServiceFactory {}
    static final Map<String, ServiceFactory> services = new HashMap<>();
    static ServiceFactory service(ExtensionHost host, String capability) { return services.get(capability); }
}
interface RendererServiceFactory extends ServiceFactory {}
class Recorder implements Extensions.ServiceFactory {
    int calls;
    boolean admitted;
    Object owner;
    JSONObject request;
    public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) {
        throw new AssertionError("renderer called the overload without the admitted flag");
    }
    public void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Consumer<JSONObject> result) {
        throw new AssertionError("renderer called the overload without the owner");
    }
    public void perform(ExtensionHost host, JSONObject request, boolean admittedAction, Object owner, Consumer<JSONObject> result) {
        calls++;
        this.request = request;
        this.admitted = admittedAction;
        this.owner = owner;
    }
}`)
}

// TestARCorePlaceRequiresAdmittedAction checks that place opens the AR screen
// only for an admitted action through every perform overload, and that check,
// which shows no UI, still runs without one.
func TestARCorePlaceRequiresAdmittedAction(t *testing.T) {
	source, err := renderarcore.Sources.ReadFile("ARCore.java")
	if err != nil {
		t.Fatal(err)
	}
	perform := androidJavaSection(t, string(source), "    /** Direct calls without the admission flag", "    private static void check(")
	runAndroidJavaFixture(t, "ARCoreAdmission", `import java.util.*;
import java.util.function.*;
class ARCoreAdmission implements ServiceFactory {
    static int checks;
    static void check(ExtensionHost host, Consumer<JSONObject> result) {
        checks++;
        result.accept(JSON.object("status", "completed"));
    }
`+perform+`
    interface Call { void run(ARCoreAdmission ar, ExtensionHost host, JSONObject request, Consumer<JSONObject> result); }
    static List<JSONObject> run(Call call, String operation, ExtensionHost host) {
        List<JSONObject> outcomes = new ArrayList<>();
        call.run(new ARCoreAdmission(), host, JSON.object("operation", operation), outcomes::add);
        return outcomes;
    }
    public static void main(String[] args) {
        Map<String, Call> refused = new LinkedHashMap<>();
        refused.put("three-argument", (a, h, r, c) -> a.perform(h, r, c));
        refused.put("four-argument not admitted", (a, h, r, c) -> a.perform(h, r, false, c));
        refused.put("five-argument not admitted", (a, h, r, c) -> a.perform(h, r, false, new Object(), c));
        Map<String, Call> admitted = new LinkedHashMap<>();
        admitted.put("four-argument admitted", (a, h, r, c) -> a.perform(h, r, true, c));
        admitted.put("five-argument admitted", (a, h, r, c) -> a.perform(h, r, true, new Object(), c));
        for (Map.Entry<String, Call> entry : refused.entrySet()) {
            ExtensionHost host = new ExtensionHost();
            List<JSONObject> outcomes = run(entry.getValue(), "place", host);
            if (host.activity.services.launched != 0) throw new AssertionError(entry.getKey() + " opened the AR screen");
            if (outcomes.size() != 1 || !"cancelled".equals(outcomes.get(0).get("status"))
                || !"AR placement requires a user action.".equals(outcomes.get(0).get("message"))) {
                throw new AssertionError(entry.getKey() + " settled " + outcomes);
            }
            int before = checks;
            outcomes = run(entry.getValue(), "check", host);
            if (checks != before + 1 || outcomes.size() != 1 || !"completed".equals(outcomes.get(0).get("status"))) {
                throw new AssertionError(entry.getKey() + " check did not run: " + outcomes);
            }
        }
        for (Map.Entry<String, Call> entry : admitted.entrySet()) {
            ExtensionHost host = new ExtensionHost();
            List<JSONObject> outcomes = run(entry.getValue(), "place", host);
            if (host.activity.services.launched != 1 || !outcomes.isEmpty()) throw new AssertionError(entry.getKey() + " did not open the AR screen");
        }
    }
}
`+serviceFactoryFixture(t)+`
class JSONObject extends HashMap<String, Object> {
    String optString(String key) { Object value = get(key); return value instanceof String ? (String) value : ""; }
}
class JSONArray extends ArrayList<Float> {
    void put(Float coordinate) { add(coordinate); }
}
class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject object = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) object.put((String) pairs[i], pairs[i + 1]);
        return object;
    }
}
class Services {
    static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
}
class ARSessionActivity {}
class Intent {
    Intent(GofastrActivity activity, Class<?> target) {
        if (target != ARSessionActivity.class) throw new AssertionError(target);
    }
    String getStringExtra(String key) { return null; }
    float[] getFloatArrayExtra(String key) { return null; }
}
class DeviceServices {
    int launched;
    void launchARActivity(Intent intent, Consumer<Intent> callback) { launched++; }
}
class GofastrActivity {
    final DeviceServices services = new DeviceServices();
    DeviceServices deviceServices() { return services; }
}
class ExtensionHost {
    final GofastrActivity activity = new GofastrActivity();
    GofastrActivity activity() { return activity; }
}`)
}
