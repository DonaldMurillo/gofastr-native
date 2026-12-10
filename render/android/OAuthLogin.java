package dev.gofastr.nativeui;

import android.content.Context;
import android.content.Intent;
import android.net.Uri;
import java.net.URI;
import java.net.URISyntaxException;
import java.nio.ByteBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;
import java.util.function.Consumer;
import org.json.JSONObject;

/** One in-memory authorization attempt. Callback delivery and settlement run on main. */
final class OAuthLogin {
    static final String CAPABILITY = "oauth-web-login/v1";
    static final String OPERATION = "oauth";
    private static final int MAX_CODE = 8192;
    private static final int MAX_STATE = 512;
    // Room for a percent-encoded code, state and the callback route.
    private static final int MAX_CALLBACK = 32768;
    private static OAuthLogin active;

    private final Browser browser;
    private final URI redirect;
    private String expectedState;
    private Consumer<JSONObject> settlement;

    OAuthLogin(Browser browser, String configuredRedirect) {
        this.browser = browser;
        redirect = configuredRedirect.isEmpty() ? null : URI.create(configuredRedirect);
    }

    boolean available(Context context) {
        return redirect != null && Browser.secureAvailable(context);
    }

    boolean reserved(Intent intent) {
        Uri data = intent == null ? null : intent.getData();
        return redirect != null && data != null && redirect.getScheme().equalsIgnoreCase(data.getScheme());
    }

    void open(JSONObject request, boolean admitted, Consumer<JSONObject> callback) {
        if (!OPERATION.equals(request.optString("operation")) || redirect == null) {
            callback.accept(Services.outcome("unsupported", "This sign-in method is unavailable."));
            return;
        }
        if (request.optBoolean("preferEphemeralSession")) {
            callback.accept(Services.outcome("unsupported", "Private sign-in sessions are unavailable."));
            return;
        }
        if (!admitted) {
            callback.accept(cancelled());
            return;
        }
        String authorization = request.optString("authorizationURL");
        String state = request.optString("state");
        URI url = token(authorization, 8192) ? WebLinks.parse(authorization, 8192) : null;
        if (url == null || !"https".equalsIgnoreCase(url.getScheme()) || url.getRawFragment() != null
                || !redirect.toString().equals(request.optString("redirectURI")) || !token(state, MAX_STATE)
                || !request.optString("nonce").isEmpty() || !validAuthorizationQuery(url, state)) {
            callback.accept(Services.outcome("failed", "The sign-in request is invalid."));
            return;
        }
        if (active != null) {
            callback.accept(Services.outcome("failed", "A sign-in attempt is already active."));
            return;
        }
        active = this;
        expectedState = state;
        settlement = callback;
        browser.openTab(url, outcome -> {
            if (active != this) return;
            String status = outcome.optString("status");
            if ("completed".equals(status) || "cancelled".equals(status)) finish(cancelled());
            else finish(outcome);
        });
    }

    private boolean validAuthorizationQuery(URI url, String state) {
        String raw = url.getRawQuery();
        if (raw == null) return false;
        Map<String, String> parameters = query(raw);
        if (parameters == null || !"code".equals(parameters.get("response_type"))
                || !"S256".equals(parameters.get("code_challenge_method"))
                || !state.equals(parameters.get("state"))
                || !redirect.toString().equals(parameters.get("redirect_uri"))) return false;
        String challenge = parameters.get("code_challenge");
        return challenge != null && challenge.matches("[A-Za-z0-9_-]{43}");
    }

    static void receive(Intent intent) {
        if (active == null || intent == null || !Intent.ACTION_VIEW.equals(intent.getAction())) return;
        Uri data = intent.getData();
        if (data != null) active.receive(data.toString());
    }

    private void receive(String value) {
        if (!token(value, MAX_CALLBACK)) return;
        URI callback;
        try { callback = new URI(value); }
        catch (URISyntaxException e) { return; }
        if (!redirect.getScheme().equals(callback.getScheme())
                || !redirect.getRawAuthority().equals(callback.getRawAuthority())
                || !redirect.getRawPath().equals(callback.getRawPath())
                || callback.getRawFragment() != null || callback.getRawQuery() == null) return;

        Map<String, String> query = query(callback.getRawQuery());
        if (query == null || !expectedState.equals(query.get("state"))
                || query.containsKey("access_token") || query.containsKey("id_token")) return;
        String code = query.get("code");
        String error = query.get("error");
        if (error != null) {
            if (code == null && token(error, 512)) {
                finish("access_denied".equals(error) ? cancelled() : Services.outcome("failed", "Sign-in failed."));
            }
        } else if (token(code, MAX_CODE)) {
            finish(JSON.object("status", "completed", "authentication",
                JSON.object("authorizationCode", code, "state", expectedState)));
        }
    }

    private static Map<String, String> query(String raw) {
        if (raw.indexOf(';') >= 0) return null;
        Map<String, String> values = new HashMap<>();
        try {
            for (String part : raw.split("&", -1)) {
                int equals = part.indexOf('=');
                if (equals <= 0) return null;
                String key = decode(part.substring(0, equals));
                String value = decode(part.substring(equals + 1));
                if (values.putIfAbsent(key, value) != null) return null;
            }
            return values;
        } catch (CharacterCodingException e) {
            return null;
        }
    }

    // URI has already checked the percent escapes. Decode form values with
    // strict UTF-8 so malformed bytes cannot turn into a different code.
    private static String decode(String part) throws CharacterCodingException {
        byte[] bytes = part.getBytes(StandardCharsets.UTF_8);
        int length = 0;
        for (int i = 0; i < bytes.length; i++) {
            byte value = bytes[i];
            if (value == '%') {
                value = (byte) (Character.digit(bytes[++i], 16) * 16 + Character.digit(bytes[++i], 16));
            } else if (value == '+') {
                value = ' ';
            }
            bytes[length++] = value;
        }
        return StandardCharsets.UTF_8.newDecoder().decode(ByteBuffer.wrap(bytes, 0, length)).toString();
    }

    private static boolean token(String value, int limit) {
        if (value == null || value.isEmpty() || value.length() > limit
                || value.getBytes(StandardCharsets.UTF_8).length > limit) return false;
        return value.codePoints().noneMatch(c -> Character.isISOControl(c) || Character.isWhitespace(c)
            || Character.isSpaceChar(c) || (c >= Character.MIN_SURROGATE && c <= Character.MAX_SURROGATE));
    }

    private static JSONObject cancelled() { return Services.outcome("cancelled", "Sign-in cancelled."); }

    void cancel() {
        if (active == this) finish(cancelled());
    }

    void dispose() {
        if (active != this) return;
        active = null;
        settlement = null;
        expectedState = null;
        browser.dispose();
    }

    private void finish(JSONObject outcome) {
        Consumer<JSONObject> callback = settlement;
        dispose();
        callback.accept(outcome);
    }
}
