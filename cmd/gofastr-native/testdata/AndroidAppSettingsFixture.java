import java.util.List;
import java.util.Map;
import java.util.LinkedHashMap;

class AndroidAppSettingsFixture {
    public static void main(String[] args) {
        Activity host = new Activity();
        host.manager.matches = List.of(new ResolveInfo(false), new ResolveInfo(true));
        JSONObject request = JSON.object("operation", "open-app");

        check(AppSettings.available(host), "system settings handler was not discovered");
        check(host.launches == 0, "discovery launched Settings");
        Intent discovered = host.manager.queried;
        check(Settings.ACTION_APPLICATION_DETAILS_SETTINGS.equals(discovered.action), "wrong action");
        check("package:app.example.settings".equals(discovered.data.value), "wrong app URI");
        check(host.manager.flags == (PackageManager.MATCH_DEFAULT_ONLY | PackageManager.MATCH_SYSTEM_ONLY),
                "discovery must query default system handlers");

        JSONObject result = AppSettings.perform(host, request, true);
        check(Map.of("status", "completed", "appSettings", Map.of("handedOff", true)).equals(result.values),
                "completion must report only the handoff");
        check(host.launches == 1 && host.manager.queries == 2, "launch must resolve the target again");
        check("system.settings".equals(host.launched.targetPackage)
                && "AppDetails".equals(host.launched.targetClass), "wrong explicit settings handler");

        checkStatus("cancelled", AppSettings.perform(host, request, false));
        checkStatus("unsupported", AppSettings.perform(host, JSON.object("operation", "status"), true));
        host.manager.matches = List.of(new ResolveInfo(false));
        check(!AppSettings.available(host), "private activity advertised");
        checkStatus("unsupported", AppSettings.perform(host, request, true));
        check(host.launches == 1, "unavailable or background action tried to launch");

        host.manager.blocked = true;
        check(!AppSettings.available(host), "blocked discovery advertised a handler");
        checkStatus("failed", AppSettings.perform(host, request, true));
        host.manager.blocked = false;

        host.manager.matches = List.of(new ResolveInfo(true));
        host.failure = new ActivityNotFoundException();
        checkStatus("unsupported", AppSettings.perform(host, request, true));
        host.failure = new SecurityException();
        checkStatus("failed", AppSettings.perform(host, request, true));
    }

    private static void checkStatus(String status, JSONObject result) {
        check(status.equals(result.optString("status")) && !result.values.containsKey("appSettings")
                && !result.values.containsKey("permission"), "unexpected outcome " + result.values);
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}

class Context {
    final PackageManager manager = new PackageManager();
    String getPackageName() { return "app.example.settings"; }
    PackageManager getPackageManager() { return manager; }
}

class Activity extends Context {
    int launches;
    Intent launched;
    RuntimeException failure;

    void startActivity(Intent intent) {
        launches++;
        if (failure != null) throw failure;
        launched = intent;
    }
}

class ActivityNotFoundException extends RuntimeException {}

class Settings {
    static final String ACTION_APPLICATION_DETAILS_SETTINGS = "android.settings.APPLICATION_DETAILS_SETTINGS";
}

class Uri {
    final String value;
    Uri(String value) { this.value = value; }
    static Uri fromParts(String scheme, String part, String fragment) { return new Uri(scheme + ":" + part); }
}

class Intent {
    final String action;
    final Uri data;
    String targetPackage, targetClass;

    Intent(String action, Uri data) { this.action = action; this.data = data; }
    Intent setClassName(String pkg, String name) { targetPackage = pkg; targetClass = name; return this; }
}

class PackageManager {
    static final int MATCH_DEFAULT_ONLY = 1, MATCH_SYSTEM_ONLY = 2;
    List<ResolveInfo> matches;
    boolean blocked;
    int queries, flags;
    Intent queried;

    List<ResolveInfo> queryIntentActivities(Intent intent, int flags) {
        if (blocked) throw new SecurityException();
        queries++;
        queried = intent;
        this.flags = flags;
        return matches;
    }
}

class ResolveInfo {
    final ActivityInfo activityInfo = new ActivityInfo();
    ResolveInfo(boolean exported) { activityInfo.exported = exported; }
}

class ActivityInfo {
    String packageName = "system.settings", name = "AppDetails";
    boolean exported;
}

class JSONObject {
    final Map<String, Object> values = new LinkedHashMap<>();
    String optString(String key) { return (String) values.getOrDefault(key, ""); }
}

class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject object = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) {
            Object value = pairs[i + 1];
            object.values.put((String) pairs[i], value instanceof JSONObject ? ((JSONObject) value).values : value);
        }
        return object;
    }
}

class Services {
    static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
}
