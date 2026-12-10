import java.net.URI;
import java.net.URISyntaxException;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.function.Consumer;

class AndroidBrowserFixture {
    private static final String URL = "https://example.com/a?q=1#section";

    public static void main(String[] args) {
        Activity host = new Activity();
        PackageManager packages = host.getPackageManager();
        Browser browser = new Browser(host, null);
        List<String> results = new ArrayList<>();
        Consumer<JSONObject> settle = outcome -> results.add(outcome.optString("status"));

        ResolveInfo ordinary = packages.add("ordinary", false, 0, 0);
        packages.preferred = ordinary;
        packages.add("app-link", true, 1, 0);
        packages.add("separate-task", true, 0, 2);
        check(!Browser.available(host), "ordinary browser and app link are insufficient");
        for (String url : List.of("/relative", "file:///path", "intent://example.invalid/tab",
                "content://example.invalid/tab", "javascript://example.invalid/tab", "ftp://example.invalid/tab",
                "https://@example.com", "https://example.com:0",
                "https://example.com/a\u00a0b", "https://example.com/a\\b", "https://example.com/" + "é".repeat(1015))) {
            browser.open(request(url, "done"), settle);
            check(results.remove(0).equals("failed"), "invalid URL accepted: " + url);
        }
        browser.open(request(URL, "other"), settle);
        browser.open(request(URL, ""), settle);
        check(results.equals(List.of("failed", "unsupported")) && host.launches == 0, "unavailable/invalid request launched");
        results.clear();

        packages.add("first-tabs", true, 0, 0);
        ResolveInfo preferred = packages.add("preferred-tabs", true, 0, 0);
        packages.preferred = preferred;
        check(Browser.available(host) && host.launches == 0, "discovery must only query the installed packages");
        host.failStart = true;
        browser.open(request(URL, ""), settle);
        check(results.equals(List.of("unsupported")), "provider removal must settle");
        results.clear();
        host.failStart = false;
        host.blockStart = true;
        browser.open(request(URL, ""), settle);
        check(results.equals(List.of("failed")), "blocked launch must settle");
        results.clear();
        host.blockStart = false;

        browser.open(request(URL, "close"), settle);
        int firstCode = host.code;
        check(results.isEmpty() && host.intent.pkg.equals("preferred-tabs"), "wait for provider result");
        check(host.intent.uri.value.equals(URL) && host.intent.component.equals("WebActivity"), "targeted web intent");
        String session = "android.support.customtabs.extra.SESSION";
        check(host.intent.extras.values.containsKey(session) && host.intent.extras.values.get(session) == null,
            "intent must request a Custom Tab without a bound session");
        check(!browser.activityResult(404), "unrelated service result consumed");
        browser.stopped(); // Launch and Home both suspend the parent.
        browser.stopped();
        check(results.isEmpty(), "backgrounding alone must not complete");
        check(browser.activityResult(firstCode) && !browser.activityResult(firstCode), "closure settles once");
        check(results.equals(List.of("completed")), "confirmed closure did not complete");
        results.clear();

        packages.preferred = ordinary;
        browser.open(request(URL, "cancel"), settle);
        int cancelledCode = host.code;
        check(host.intent.pkg.equals("first-tabs"), "fallback must still support Custom Tabs");
        browser.stopped();
        check(browser.cancel() && !browser.cancel() && host.finished == cancelledCode, "Back cancels the active tab");
        check(results.equals(List.of("cancelled")), "cancellation did not settle once");
        results.clear();

        browser.open(request(URL, ""), settle);
        check(!browser.activityResult(cancelledCode) && !browser.activityResult(firstCode) && results.isEmpty(),
            "a stale result completed a new service");
        check(browser.activityResult(host.code) && results.equals(List.of("failed")), "immediate return claimed a closure");
        results.clear();

        browser.open(request(URL, ""), settle);
        Bundle saved = new Bundle();
        browser.save(saved);
        int destroyedCode = host.code;
        browser.dispose();
        check(!browser.activityResult(destroyedCode) && results.isEmpty(), "destroyed host received a continuation");
        Browser restored = new Browser(host, saved);
        restored.open(request(URL, ""), settle);
        check(host.code > destroyedCode, "recreated activity did not advance past the saved request code");
        check(!restored.activityResult(destroyedCode) && results.isEmpty(), "recreated activity reused a pending request code");
        restored.stopped();
        check(restored.activityResult(host.code) && results.equals(List.of("completed")), "recreated host could not settle");
    }

    private static JSONObject request(String url, String label) {
        return new JSONObject(Map.of("url", url, "readerMode", "true", "dismissLabel", label));
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}

class Activity extends Context {
    boolean failStart, blockStart, closed;
    int launches, code, finished;
    Intent intent;
    void startActivityForResult(Intent intent, int code) {
        if (failStart) throw new ActivityNotFoundException();
        if (blockStart) throw new SecurityException();
        this.intent = intent;
        this.code = code;
        launches++;
    }
    void finishActivity(int code) { finished = code; }
    protected void onCreate(Bundle state) {}
    Intent getIntent() { return intent; }
    void finish() { closed = true; }
}

class Context {
    private final PackageManager packages = new PackageManager();
    PackageManager getPackageManager() { return packages; }
}

class PackageManager {
    static final int MATCH_DEFAULT_ONLY = 1, GET_RESOLVED_FILTER = 2;
    final List<ResolveInfo> activities = new ArrayList<>();
    final Set<String> services = new HashSet<>();
    ResolveInfo preferred;
    boolean httpsAvailable = true;

    ResolveInfo add(String pkg, boolean tabs, int authorities, int launchMode) {
        ResolveInfo candidate = new ResolveInfo();
        candidate.activityInfo = new ActivityInfo(pkg, launchMode);
        candidate.filter = new IntentFilter(authorities);
        activities.add(candidate);
        if (tabs) services.add(pkg);
        return candidate;
    }

    ResolveInfo resolveActivity(Intent view, int flags) { return preferred; }
    List<ResolveInfo> queryIntentActivities(Intent view, int flags) {
        if (!view.action.equals(Intent.ACTION_VIEW) || !Intent.CATEGORY_BROWSABLE.equals(view.category)
                || flags != (MATCH_DEFAULT_ONLY | GET_RESOLVED_FILTER)) throw new AssertionError("web provider query");
        return !httpsAvailable && "https".equals(view.getData().getScheme()) ? List.of() : activities;
    }
    ResolveInfo resolveService(Intent service, int flags) {
        if (!service.action.equals("android.support.customtabs.action.CustomTabsService") || service.pkg == null)
            throw new AssertionError("Custom Tabs service query");
        if (!services.contains(service.pkg)) return null;
        ResolveInfo result = new ResolveInfo();
        result.serviceInfo = new ServiceInfo();
        return result;
    }
}

class ResolveInfo {
    ActivityInfo activityInfo;
    ServiceInfo serviceInfo;
    IntentFilter filter;
}
class ActivityInfo {
    static final int LAUNCH_SINGLE_TOP = 1;
    final String name = "WebActivity";
    final boolean exported = true;
    final String packageName;
    final int launchMode;
    ActivityInfo(String pkg, int launchMode) { packageName = pkg; this.launchMode = launchMode; }
}
class ServiceInfo { final boolean exported = true; }
class IntentFilter {
    final int authorities;
    IntentFilter(int authorities) { this.authorities = authorities; }
    int countDataAuthorities() { return authorities; }
}
class Intent {
    static final String ACTION_VIEW = "view", CATEGORY_BROWSABLE = "browsable";
    final String action;
    final Uri uri;
    String category, pkg, component;
    Bundle extras;
    Intent(String action) { this(action, null); }
    Intent(String action, Uri uri) { this.action = action; this.uri = uri; }
    String getAction() { return action; }
    Uri getData() { return uri; }
    Intent addCategory(String value) { category = value; return this; }
    Intent setPackage(String value) { pkg = value; return this; }
    void setClassName(String value, String name) { pkg = value; component = name; }
    void putExtras(Bundle extras) { this.extras = extras; }
}
class Uri {
    final String value;
    Uri(String value) { this.value = value; }
    static Uri parse(String value) { return new Uri(value); }
    Uri normalizeScheme() {
        String scheme = getScheme();
        return new Uri(scheme.toLowerCase(Locale.ROOT) + value.substring(scheme.length()));
    }
    String getScheme() { return URI.create(value).getScheme(); }
    @Override public String toString() { return value; }
}
class Bundle {
    final Map<String, Object> values = new HashMap<>();
    int getInt(String key, int fallback) { return (int) values.getOrDefault(key, fallback); }
    void putInt(String key, int value) { values.put(key, value); }
    void putBinder(String key, Object binder) { values.put(key, binder); }
}
class ActivityNotFoundException extends RuntimeException {}
class JSONObject {
    final Map<String, Object> values;
    JSONObject(Map<String, Object> values) { this.values = values; }
    String optString(String key) { return values.getOrDefault(key, "").toString(); }
    boolean optBoolean(String key) { return Boolean.parseBoolean(optString(key)); }
    JSONObject optJSONObject(String key) { return (JSONObject) values.get(key); }
}
class JSON {
    static JSONObject object(Object... pairs) {
        Map<String, Object> values = new HashMap<>();
        for (int i = 0; i < pairs.length; i += 2) values.put((String) pairs[i], pairs[i + 1]);
        return new JSONObject(values);
    }
}
class Services {
    static JSONObject outcome(String status, String message) {
        return new JSONObject(Map.of("status", status, "message", message));
    }
}
