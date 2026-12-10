import java.net.URI;
import java.net.URISyntaxException;
import java.net.URLEncoder;
import java.nio.ByteBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.function.Consumer;

class AndroidOAuthFixture {
    private static final String REDIRECT = "dev.example.login://signin/return";
    private static final String AUTHORIZE = "https://example.com/authorize";
    private static final String CHALLENGE = "A".repeat(43);

    private final Activity host = new Activity();
    private final PackageManager packages = host.getPackageManager();
    private final Browser browser = new Browser(host, null);
    private final OAuthLogin oauth = new OAuthLogin(browser, REDIRECT);
    private final List<JSONObject> results = new ArrayList<>();

    public static void main(String[] args) {
        AndroidOAuthFixture fixture = new AndroidOAuthFixture();
        fixture.launchPolicy();
        fixture.validatedCallback();
        fixture.cancellationAndRecreation();
        fixture.ordinaryBrowsing();
    }

    private void launchPolicy() {
        deliver(REDIRECT + "?state=first&code=fixture");
        packages.add("ordinary", false, 0, 0);
        OAuthLogin disabled = new OAuthLogin(browser, "");
        Intent callback = new Intent(Intent.ACTION_VIEW, Uri.parse(REDIRECT + "?state=first&code=fixture"));
        check(oauth.reserved(callback) && !disabled.reserved(callback), "only configured OAuth reserves the callback scheme");
        check(!oauth.reserved(new Intent(Intent.ACTION_VIEW, Uri.parse("example-nav://notes/draft"))), "navigation URI stays independent");
        check(!oauth.available(host) && !disabled.available(host), "discovery requires an HTTPS provider and a callback");
        disabled.open(request("first"), true, results::add);
        expect("unsupported");
        oauth.open(request("first"), true, results::add);
        expect("unsupported");

        packages.preferred = packages.add("tabs", true, 0, 0);
        packages.httpsAvailable = false;
        check(Browser.available(host) && !oauth.available(host), "an HTTP-only provider cannot support OAuth");
        packages.httpsAvailable = true;
        check(oauth.available(host) && !disabled.available(host), "only configured OAuth is advertised");

        oauth.open(request("first"), false, results::add);
        expect("cancelled");
        oauth.open(JSON.object("operation", "apple"), true, results::add);
        expect("unsupported");
        JSONObject ephemeral = request("first");
        ephemeral.values.put("preferEphemeralSession", true);
        oauth.open(ephemeral, true, results::add);
        expect("unsupported");
        for (String redirect : List.of(REDIRECT + "/", REDIRECT.replace("signin", "other"), "dev.example.login:/return")) {
            JSONObject request = request("first");
            request.values.put("redirectURI", redirect);
            oauth.open(request, true, results::add);
            expect("failed");
        }
        for (String url : List.of("http://example.com/authorize", "https://user@example.com", AUTHORIZE + "#local", "file:///authorize")) {
            JSONObject request = request("first");
            request.values.put("authorizationURL", url);
            oauth.open(request, true, results::add);
            expect("failed");
        }
        String valid = authorize("first");
        for (String invalid : List.of(
                valid.replace("&code_challenge=" + CHALLENGE, ""),
                valid.replace("S256", "plain"),
                valid.replace(CHALLENGE, "A".repeat(42)),
                valid.replace(CHALLENGE, "A".repeat(42) + "."),
                valid.replace("state=first", "state=other"),
                valid.replace("response_type=code", "response_type=token"),
                valid.replace(URLEncoder.encode(REDIRECT, StandardCharsets.UTF_8), "other"),
                valid + "&%73tate=first",
                valid + "&code_challenge_method=S256")) {
            JSONObject request = request("first");
            request.values.put("authorizationURL", invalid);
            oauth.open(request, true, results::add);
            expect("failed");
        }
        check(host.launches == 0, "unadmitted and invalid requests cannot launch");

        host.failStart = true;
        oauth.open(request("first"), true, results::add);
        expect("unsupported");
        host.failStart = false;
        host.blockStart = true;
        oauth.open(request("first"), true, results::add);
        expect("failed");
        host.blockStart = false;
    }

    private void validatedCallback() {
        JSONObject request = request("first+state");
        String authorization = authorize("first+state").replace("https", "HTTPS");
        request.values.put("authorizationURL", authorization);
        oauth.open(request, true, results::add);
        int code = host.code;
        check(host.launches == 1 && host.intent.pkg.equals("tabs") && host.intent.uri.value.equals(authorization.replace("HTTPS", "https")),
            "OAuth uses the admitted Custom Tab with its authorization parameters");
        OAuthLogin secondWindow = new OAuthLogin(new Browser(new Activity(), null), REDIRECT);
        secondWindow.open(request("second"), true, results::add);
        expect("failed");
        browser.stopped();
        browser.stopped();
        check(results.isEmpty(), "covering or backgrounding the host keeps the attempt pending");
        OAuthLogin.receive(new Intent("other", Uri.parse(REDIRECT + "?state=first%2Bstate&code=fixture")));
        for (String malformed : List.of(
                "dev.other.login://signin/return", "dev.example.login://other/return", "dev.example.login://signin:123/return",
                "dev.example.login://user@signin/return", "dev.example.login://signin/other", "dev.example.login://signin/%72eturn",
                "dev.example.login:/return", "dev.example.login:///return", "dev.example.login://SIGNIN/return")) {
            deliver(malformed + "?state=first%2Bstate&code=fixture");
        }
        for (String query : List.of("", "code=fixture", "state=first%2Bstate", "state=old&code=fixture",
                "state=first%2Bstate&code=", "state=first%2Bstate&code=a+b", "state=first%2Bstate&code=%00",
                "state=first%2Bstate&code=%FF", "state=first%2Bstate&code=%ZZ", "state=first%2Bstate&code=fixture#fragment",
                "state=first%2Bstate&code=fixture&%63ode=fixture", "state=first%2Bstate&%73tate=other&code=fixture",
                "state=first%2Bstate&code=fixture&extra=x&extra=y", "state=first%2Bstate&code=fixture;state=other",
                "state=first%2Bstate&code=fixture&error=access_denied", "state=first%2Bstate&code=fixture&id_token=fixture",
                "state=first%2Bstate&code=" + "a".repeat(8193))) {
            deliver(REDIRECT + "?" + query);
        }
        check(results.isEmpty() && host.finished != code, "malformed and unrelated callbacks must leave the attempt pending");

        deliver(REDIRECT + "?state=first%2Bstate&code=fixture%2Bcode&iss=https%3A%2F%2Fexample.com");
        JSONObject completed = expect("completed");
        JSONObject material = completed.optJSONObject("authentication");
        check(completed.values.size() == 2 && material.values.equals(Map.of("authorizationCode", "fixture+code", "state", "first+state")),
                "only the validated code and state should be returned");
        deliver(REDIRECT + "?state=first%2Bstate&code=fixture");
        check(host.finished == code && !browser.activityResult(code) && results.isEmpty(), "valid callback must close and settle once");
    }

    private void cancellationAndRecreation() {
        oauth.open(request("early"), true, results::add);
        check(browser.activityResult(host.code), "expected an immediate activity result");
        expect("failed");

        oauth.open(request("back"), true, results::add);
        browser.stopped();
        check(browser.activityResult(host.code) && !browser.activityResult(host.code), "browser close must settle once");
        expect("cancelled");
        deliver(REDIRECT + "?state=back&code=fixture");

        oauth.open(request("denied"), true, results::add);
        deliver(REDIRECT + "?state=denied&error=access_denied&error_description=ignored+text");
        expect("cancelled");
        oauth.open(request("provider-error"), true, results::add);
        deliver(REDIRECT + "?state=provider-error&error=server_error&error_description=ignored+text");
        check(expect("failed").optString("message").equals("Sign-in failed."), "provider details must be omitted");

        oauth.open(request("app-back"), true, results::add);
        check(browser.cancel() && !browser.cancel(), "Back in the host must settle once");
        expect("cancelled");

        oauth.open(request("destroyed"), true, results::add);
        Bundle saved = new Bundle();
        browser.save(saved);
        int old = host.code;
        oauth.dispose();
        check(saved.values.size() == 1 && saved.values.containsValue(old + 1), "save only the next activity request code");
        deliver(REDIRECT + "?state=destroyed&code=fixture");
        Browser restoredBrowser = new Browser(host, saved);
        OAuthLogin restored = new OAuthLogin(restoredBrowser, REDIRECT);
        restored.open(request("restored"), true, results::add);
        check(host.code != old && !restoredBrowser.activityResult(old), "do not reuse the abandoned activity result");
        deliver(REDIRECT + "?state=destroyed&code=fixture");
        check(results.isEmpty(), "late callback cannot settle a recreated editor's attempt");
        restored.cancel();
        expect("cancelled");
    }

    private void ordinaryBrowsing() {
        browser.open(JSON.object("url", "https://example.com/docs"), results::add);
        deliver(REDIRECT + "?state=first%2Bstate&code=fixture");
        check(results.isEmpty(), "OAuth callback cannot settle ordinary browsing");
        browser.stopped();
        check(browser.activityResult(host.code), "ordinary browsing still handles its result");
        expect("completed");
    }

    private static JSONObject request(String state) {
        return JSON.object("operation", "oauth", "authorizationURL", authorize(state), "redirectURI", REDIRECT, "state", state);
    }

    private static String authorize(String state) {
        return AUTHORIZE + "?response_type=code&code_challenge_method=S256&code_challenge=" + CHALLENGE
            + "&redirect_uri=" + URLEncoder.encode(REDIRECT, StandardCharsets.UTF_8)
            + "&state=" + URLEncoder.encode(state, StandardCharsets.UTF_8);
    }

    private static void deliver(String callback) {
        OAuthCallbackActivity receiver = new OAuthCallbackActivity();
        receiver.intent = new Intent(Intent.ACTION_VIEW, Uri.parse(callback));
        receiver.onCreate(null);
        check(receiver.closed && receiver.launches == 0, "the callback receiver must finish without opening navigation");
    }

    private JSONObject expect(String status) {
        check(results.size() == 1 && status.equals(results.get(0).optString("status")), "expected one " + status + " result");
        JSONObject result = results.remove(0);
        if (!"completed".equals(status)) check(result.optJSONObject("authentication") == null, "unsuccessful result leaked authorization material");
        return result;
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}
