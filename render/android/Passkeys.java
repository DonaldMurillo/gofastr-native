package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.Context;
import android.credentials.CreateCredentialException;
import android.credentials.CreateCredentialRequest;
import android.credentials.CreateCredentialResponse;
import android.credentials.Credential;
import android.credentials.CredentialManager;
import android.credentials.CredentialOption;
import android.credentials.GetCredentialException;
import android.credentials.GetCredentialRequest;
import android.credentials.GetCredentialResponse;
import android.os.Build;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.OutcomeReceiver;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import org.json.JSONException;
import org.json.JSONObject;

/**
 * One in-memory Android 14+ Credential Manager passkey request.
 * Challenge issuance and WebAuthn verification stay in Go.
 */
final class Passkeys {
    static final String CAPABILITY = "passkeys/v1";
    static final String CREATE = "create";
    static final String SIGN_IN = "sign-in";
    static final String TYPE_PUBLIC_KEY_CREDENTIAL = "androidx.credentials.TYPE_PUBLIC_KEY_CREDENTIAL";
    static final String BUNDLE_KEY_REQUEST_JSON = "androidx.credentials.BUNDLE_KEY_REQUEST_JSON";
    static final String BUNDLE_KEY_REGISTRATION_RESPONSE_JSON = "androidx.credentials.BUNDLE_KEY_REGISTRATION_RESPONSE_JSON";
    static final String BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON = "androidx.credentials.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON";
    static final String BUNDLE_KEY_SUBTYPE = "androidx.credentials.BUNDLE_KEY_SUBTYPE";
    static final String SUBTYPE_CREATE_REQUEST = "androidx.credentials.BUNDLE_VALUE_SUBTYPE_CREATE_PUBLIC_KEY_CREDENTIAL_REQUEST";
    static final String SUBTYPE_GET_OPTION = "androidx.credentials.BUNDLE_VALUE_SUBTYPE_GET_PUBLIC_KEY_CREDENTIAL_OPTION";

    private static final int MAX_REQUEST_JSON_BYTES = 16 << 10;
    private static final int MAX_RESPONSE_JSON_BYTES = 64 << 10;

    private final Activity host;
    private final Executor mainExecutor;
    private final Set<String> allowedRPIDs;
    private long generation;
    private Object activeOwner;
    private CancellationSignal cancellation;
    private Consumer<JSONObject> settlement;

    Passkeys(Activity host, Executor mainExecutor, List<String> configuredRPIDs) {
        this.host = host;
        this.mainExecutor = mainExecutor;
        Set<String> allowed = new LinkedHashSet<>();
        if (configuredRPIDs != null) {
            for (String rpId : configuredRPIDs) {
                if (rpId != null && !rpId.isEmpty()) allowed.add(rpId);
            }
        }
        this.allowedRPIDs = Collections.unmodifiableSet(allowed);
    }

    boolean available() {
        return !allowedRPIDs.isEmpty() && available(host);
    }

    static boolean available(Context context) {
        return Build.VERSION.SDK_INT >= 34 && context != null && Api34.manager(context) != null;
    }

    static List<String> operations() {
        return Arrays.asList(CREATE, SIGN_IN);
    }

    void run(JSONObject request, boolean admitted, Object owner, Consumer<JSONObject> callback) {
        if (request == null) {
            callback.accept(Services.outcome("failed", "The passkey request is invalid."));
            return;
        }
        String operation = request.optString("operation");
        if (!CREATE.equals(operation) && !SIGN_IN.equals(operation)) {
            callback.accept(Services.outcome("unsupported", "This passkey operation is unavailable."));
            return;
        }
        if (!available()) {
            callback.accept(Services.outcome("unsupported", "Passkeys are unavailable on this device."));
            return;
        }
        if (!admitted || owner == null) {
            callback.accept(cancelled());
            return;
        }
        String requestJson = request.optString("requestJSON");
        JSONObject options = parseJsonObject(requestJson, MAX_REQUEST_JSON_BYTES);
        String rpId = options == null ? null : relyingPartyID(operation, options);
        if (rpId == null || !allowedRPIDs.contains(rpId)) {
            callback.accept(Services.outcome("failed", "The passkey request is invalid."));
            return;
        }
        long token;
        CancellationSignal signal;
        synchronized (this) {
            if (settlement != null) {
                callback.accept(Services.outcome("failed", "A passkey request is already active."));
                return;
            }
            token = ++generation;
            signal = new CancellationSignal();
            activeOwner = owner;
            cancellation = signal;
            settlement = callback;
        }
        try {
            if (CREATE.equals(operation)) {
                Api34.create(host, requestJson, rpId, signal, mainExecutor,
                        responseJson -> finish(token, completed(responseJson)),
                        errorOutcome -> finish(token, errorOutcome));
            } else {
                Api34.signIn(host, requestJson, rpId, signal, mainExecutor,
                        responseJson -> finish(token, completed(responseJson)),
                        errorOutcome -> finish(token, errorOutcome));
            }
        } catch (RuntimeException failure) {
            finish(token, Services.outcome("failed", "Passkey operation failed."));
        }
    }

    void ownerLost(Object owner) {
        CancellationSignal activeSignal;
        Consumer<JSONObject> callback;
        synchronized (this) {
            if (settlement == null) return;
            if (owner != null && owner != activeOwner) return;
            activeSignal = cancellation;
            callback = settlement;
            generation++;
            activeOwner = null;
            cancellation = null;
            settlement = null;
        }
        if (activeSignal != null) activeSignal.cancel();
        if (callback != null) callback.accept(cancelled());
    }

    void cancel() {
        ownerLost(null);
    }

    void dispose() {
        CancellationSignal activeSignal;
        synchronized (this) {
            activeSignal = cancellation;
            generation++;
            activeOwner = null;
            cancellation = null;
            settlement = null;
        }
        if (activeSignal != null) activeSignal.cancel();
    }

    private void finish(long token, JSONObject outcome) {
        Consumer<JSONObject> callback;
        synchronized (this) {
            if (token != generation || settlement == null) return;
            callback = settlement;
            generation++;
            activeOwner = null;
            cancellation = null;
            settlement = null;
        }
        callback.accept(outcome);
    }

    private static JSONObject completed(String responseJson) {
        if (!validJsonObject(responseJson, MAX_RESPONSE_JSON_BYTES)) {
            return Services.outcome("failed", "Passkey response was invalid.");
        }
        return JSON.object("status", "completed", "passkey", JSON.object("responseJSON", responseJson));
    }

    private static String relyingPartyID(String operation, JSONObject options) {
        if (CREATE.equals(operation)) {
            return exactString(options.optJSONObject("rp"), "id");
        }
        return exactString(options, "rpId");
    }

    private static String exactString(JSONObject object, String key) {
        if (object == null) return null;
        Object value = object.opt(key);
        return value instanceof String ? (String) value : null;
    }

    private static JSONObject parseJsonObject(String raw, int maxBytes) {
        if (raw == null || raw.isEmpty() || raw.indexOf('\0') >= 0) return null;
        if (raw.getBytes(StandardCharsets.UTF_8).length > maxBytes) return null;
        String trimmed = raw.trim();
        if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) return null;
        try {
            JSONObject parsed = new JSONObject(trimmed);
            return parsed.length() > 0 ? parsed : null;
        } catch (JSONException invalid) {
            return null;
        }
    }

    private static boolean validJsonObject(String raw, int maxBytes) {
        return parseJsonObject(raw, maxBytes) != null;
    }

    private static JSONObject cancelled() {
        return Services.outcome("cancelled", "Passkey request cancelled.");
    }

    // Keep API 34 CredentialManager and API 31 OutcomeReceiver references behind the SDK check.
    private static final class Api34 {
        // Some providers parse a challenge during sign-in discovery. Use 16 zero bytes there.
        private static final String QUERY_CHALLENGE = "AAAAAAAAAAAAAAAAAAAAAA";

        static CredentialManager manager(Context context) {
            return context.getSystemService(CredentialManager.class);
        }

        static void create(Activity host, String requestJson, String rpId, CancellationSignal signal, Executor executor,
                Consumer<String> onSuccess, Consumer<JSONObject> onError) {
            CredentialManager manager = manager(host);
            if (manager == null) {
                onError.accept(Services.outcome("unsupported", "Passkeys are unavailable on this device."));
                return;
            }
            Bundle credentialData = new Bundle();
            credentialData.putString(BUNDLE_KEY_SUBTYPE, SUBTYPE_CREATE_REQUEST);
            credentialData.putString(BUNDLE_KEY_REQUEST_JSON, requestJson);
            Bundle candidateQueryData = new Bundle();
            candidateQueryData.putString(BUNDLE_KEY_SUBTYPE, SUBTYPE_CREATE_REQUEST);
            candidateQueryData.putString(BUNDLE_KEY_REQUEST_JSON, JSON.object("rp", JSON.object("id", rpId)).toString());
            CreateCredentialRequest request = new CreateCredentialRequest.Builder(
                    TYPE_PUBLIC_KEY_CREDENTIAL, credentialData, candidateQueryData)
                    .setAlwaysSendAppInfoToProvider(true)
                    .build();
            manager.createCredential(host, request, signal, executor,
                    new OutcomeReceiver<CreateCredentialResponse, CreateCredentialException>() {
                        @Override public void onResult(CreateCredentialResponse response) {
                            Bundle data = response == null ? null : response.getData();
                            onSuccess.accept(data == null ? null : data.getString(BUNDLE_KEY_REGISTRATION_RESPONSE_JSON));
                        }

                        @Override public void onError(CreateCredentialException error) {
                            onError.accept(mapCreateError(error));
                        }
                    });
        }

        static void signIn(Activity host, String requestJson, String rpId, CancellationSignal signal, Executor executor,
                Consumer<String> onSuccess, Consumer<JSONObject> onError) {
            CredentialManager manager = manager(host);
            if (manager == null) {
                onError.accept(Services.outcome("unsupported", "Passkeys are unavailable on this device."));
                return;
            }
            Bundle retrievalData = new Bundle();
            retrievalData.putString(BUNDLE_KEY_SUBTYPE, SUBTYPE_GET_OPTION);
            retrievalData.putString(BUNDLE_KEY_REQUEST_JSON, requestJson);
            Bundle candidateQueryData = new Bundle();
            candidateQueryData.putString(BUNDLE_KEY_SUBTYPE, SUBTYPE_GET_OPTION);
            candidateQueryData.putString(BUNDLE_KEY_REQUEST_JSON, JSON.object("rpId", rpId, "challenge", QUERY_CHALLENGE).toString());
            CredentialOption option = new CredentialOption.Builder(
                    TYPE_PUBLIC_KEY_CREDENTIAL, retrievalData, candidateQueryData)
                    .build();
            GetCredentialRequest request = new GetCredentialRequest.Builder(new Bundle())
                    .addCredentialOption(option)
                    .build();
            manager.getCredential(host, request, signal, executor,
                    new OutcomeReceiver<GetCredentialResponse, GetCredentialException>() {
                        @Override public void onResult(GetCredentialResponse response) {
                            Credential credential = response == null ? null : response.getCredential();
                            Bundle data = credential != null && TYPE_PUBLIC_KEY_CREDENTIAL.equals(credential.getType())
                                    ? credential.getData() : null;
                            onSuccess.accept(data == null ? null : data.getString(BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON));
                        }

                        @Override public void onError(GetCredentialException error) {
                            onError.accept(mapGetError(error));
                        }
                    });
        }

        private static JSONObject mapCreateError(CreateCredentialException error) {
            String type = error == null ? "" : error.getType();
            if (CreateCredentialException.TYPE_USER_CANCELED.equals(type)
                    || CreateCredentialException.TYPE_INTERRUPTED.equals(type)) {
                return cancelled();
            }
            if (CreateCredentialException.TYPE_NO_CREATE_OPTIONS.equals(type)) {
                return Services.outcome("unsupported", "No passkey provider is available.");
            }
            return Services.outcome("failed", "Passkey creation failed.");
        }

        private static JSONObject mapGetError(GetCredentialException error) {
            String type = error == null ? "" : error.getType();
            if (GetCredentialException.TYPE_USER_CANCELED.equals(type)
                    || GetCredentialException.TYPE_INTERRUPTED.equals(type)) {
                return cancelled();
            }
            if (GetCredentialException.TYPE_NO_CREDENTIAL.equals(type)) {
                return Services.outcome("unsupported", "No passkey is available for this account.");
            }
            return Services.outcome("failed", "Passkey sign-in failed.");
        }
    }
}
