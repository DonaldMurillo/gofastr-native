package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidPasskeysWiring(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	activity, services := read("GofastrActivity.java"), read("Services.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	for _, want := range []string{
		`boolean passkeys = Passkeys.available(this);`,
		`caps.put(Passkeys.CAPABILITY, passkeys ? "available" : "unavailable");`,
		`if (passkeys) operations.put(Passkeys.CAPABILITY, Passkeys.operations());`,
	} {
		if !strings.Contains(hello, want) {
			t.Errorf("Android hello is missing %q", want)
		}
	}
	for _, forbidden := range []string{"createCredential", "getCredential"} {
		if strings.Contains(hello, forbidden) {
			t.Errorf("Android hello must not invoke %s during discovery", forbidden)
		}
	}
	for _, want := range []string{
		`private final Passkeys passkeys;`,
		`this.passkeys=new Passkeys(host,host.main::post);`,
		`else passkeys.run(passkey, admittedAction && foreground, owner, taskCallback(this::finish));`,
		`passkeys.ownerLost(owner);`,
		`passkeys.dispose();`,
	} {
		if !strings.Contains(services, want) {
			t.Errorf("Services.java is missing passkey wiring %q", want)
		}
	}
	if !strings.Contains(activity, `services.cancelPasskeys();`) {
		t.Error("GofastrActivity.java must cancel active passkeys when protected screens lock")
	}
}

func TestAndroidPasskeysAdapterAndDispatch(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		raw, err := renderandroid.Sources.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	services := read("Services.java")
	dispatch := androidJavaSection(t, services, `            else if(request.has("passkey")) {`, `            else if(request.has("statusBar"))`)
	activity := read("GofastrActivity.java")
	connect := androidJavaSection(t, activity, "    private JSONObject connect(", "    private JSONObject request(Frame")
	fixture := strings.NewReplacer(
		"            // Production passkey dispatch\n", dispatch,
		"    // Production activity connect\n", connect,
	).Replace(androidPasskeysChecks)

	runAndroidPasskeysJVM(t, "PasskeysChecks", map[string]string{
		"Passkeys.java":       read("Passkeys.java"),
		"PasskeysChecks.java": fixture,
	})
}

func runAndroidPasskeysJVM(t *testing.T, class string, extra map[string]string) {
	t.Helper()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	dir := t.TempDir()
	sources := map[string]string{
		"Context.java": `package android.content;
public class Context {
    public Object service;
    @SuppressWarnings("unchecked")
    public <T> T getSystemService(Class<T> type) {
        return type.isInstance(service) ? (T) service : null;
    }
}`,
		"Activity.java": `package android.app;
import android.content.Context;
public class Activity extends Context {}`,
		"Build.java": `package android.os;
public class Build {
    public static class VERSION { public static int SDK_INT = 34; }
}`,
		"Bundle.java": `package android.os;
import java.util.LinkedHashMap;
import java.util.Map;
public class Bundle {
    public final Map<String, String> strings = new LinkedHashMap<>();
    public void putString(String key, String value) { strings.put(key, value); }
    public String getString(String key) { return strings.get(key); }
}`,
		"CancellationSignal.java": `package android.os;
public final class CancellationSignal {
    public interface OnCancelListener { void onCancel(); }
    public boolean canceled;
    public int cancelCount;
    private OnCancelListener listener;
    public void setOnCancelListener(OnCancelListener listener) { this.listener = listener; }
    public boolean isCanceled() { return canceled; }
    public void cancel() {
        canceled = true;
        cancelCount++;
        if (listener != null) listener.onCancel();
    }
}`,
		"OutcomeReceiver.java": `package android.os;
public interface OutcomeReceiver<R, E extends Throwable> {
    void onResult(R result);
    default void onError(E error) {}
}`,
		"Credential.java": `package android.credentials;
import android.os.Bundle;
public final class Credential {
    private final String type;
    private final Bundle data;
    public Credential(String type, Bundle data) { this.type = type; this.data = data; }
    public String getType() { return type; }
    public Bundle getData() { return data; }
}`,
		"CreateCredentialRequest.java": `package android.credentials;
import android.os.Bundle;
public final class CreateCredentialRequest {
    public final String type;
    public final Bundle credentialData;
    public final Bundle candidateQueryData;
    public final boolean alwaysSendAppInfoToProvider;
    private CreateCredentialRequest(String type, Bundle credentialData, Bundle candidateQueryData, boolean alwaysSendAppInfoToProvider) {
        this.type = type;
        this.credentialData = credentialData;
        this.candidateQueryData = candidateQueryData;
        this.alwaysSendAppInfoToProvider = alwaysSendAppInfoToProvider;
    }
    public String getType() { return type; }
    public Bundle getCredentialData() { return credentialData; }
    public Bundle getCandidateQueryData() { return candidateQueryData; }
    public boolean alwaysSendAppInfoToProvider() { return alwaysSendAppInfoToProvider; }
    public static final class Builder {
        private final String type;
        private final Bundle credentialData;
        private final Bundle candidateQueryData;
        private boolean alwaysSend;
        public Builder(String type, Bundle credentialData, Bundle candidateQueryData) {
            this.type = type;
            this.credentialData = credentialData;
            this.candidateQueryData = candidateQueryData;
        }
        public Builder setAlwaysSendAppInfoToProvider(boolean value) { this.alwaysSend = value; return this; }
        public CreateCredentialRequest build() {
            return new CreateCredentialRequest(type, credentialData, candidateQueryData, alwaysSend);
        }
    }
}`,
		"CreateCredentialResponse.java": `package android.credentials;
import android.os.Bundle;
public final class CreateCredentialResponse {
    private final Bundle data;
    public CreateCredentialResponse(Bundle data) { this.data = data; }
    public Bundle getData() { return data; }
}`,
		"CreateCredentialException.java": `package android.credentials;
public class CreateCredentialException extends Exception {
    public static final String TYPE_USER_CANCELED = "android.credentials.CreateCredentialException.TYPE_USER_CANCELED";
    public static final String TYPE_INTERRUPTED = "android.credentials.CreateCredentialException.TYPE_INTERRUPTED";
    public static final String TYPE_NO_CREATE_OPTIONS = "android.credentials.CreateCredentialException.TYPE_NO_CREATE_OPTIONS";
    public static final String TYPE_UNKNOWN = "android.credentials.CreateCredentialException.TYPE_UNKNOWN";
    private final String type;
    public CreateCredentialException(String type, String message) { super(message); this.type = type; }
    public String getType() { return type; }
}`,
		"CredentialOption.java": `package android.credentials;
import android.os.Bundle;
public final class CredentialOption {
    public final String type;
    public final Bundle retrievalData;
    public final Bundle candidateQueryData;
    private CredentialOption(String type, Bundle retrievalData, Bundle candidateQueryData) {
        this.type = type;
        this.retrievalData = retrievalData;
        this.candidateQueryData = candidateQueryData;
    }
    public String getType() { return type; }
    public Bundle getCredentialRetrievalData() { return retrievalData; }
    public Bundle getCandidateQueryData() { return candidateQueryData; }
    public static final class Builder {
        private final String type;
        private final Bundle retrievalData;
        private final Bundle candidateQueryData;
        public Builder(String type, Bundle retrievalData, Bundle candidateQueryData) {
            this.type = type;
            this.retrievalData = retrievalData;
            this.candidateQueryData = candidateQueryData;
        }
        public CredentialOption build() { return new CredentialOption(type, retrievalData, candidateQueryData); }
    }
}`,
		"GetCredentialRequest.java": `package android.credentials;
import android.os.Bundle;
import java.util.ArrayList;
import java.util.List;
public final class GetCredentialRequest {
    public final Bundle data;
    public final List<CredentialOption> options;
    private GetCredentialRequest(Bundle data, List<CredentialOption> options) {
        this.data = data;
        this.options = options;
    }
    public Bundle getData() { return data; }
    public List<CredentialOption> getCredentialOptions() { return options; }
    public static final class Builder {
        private final Bundle data;
        private final List<CredentialOption> options = new ArrayList<>();
        public Builder(Bundle data) { this.data = data; }
        public Builder addCredentialOption(CredentialOption option) { options.add(option); return this; }
        public GetCredentialRequest build() { return new GetCredentialRequest(data, options); }
    }
}`,
		"GetCredentialResponse.java": `package android.credentials;
public final class GetCredentialResponse {
    private final Credential credential;
    public GetCredentialResponse(Credential credential) { this.credential = credential; }
    public Credential getCredential() { return credential; }
}`,
		"GetCredentialException.java": `package android.credentials;
public class GetCredentialException extends Exception {
    public static final String TYPE_USER_CANCELED = "android.credentials.GetCredentialException.TYPE_USER_CANCELED";
    public static final String TYPE_INTERRUPTED = "android.credentials.GetCredentialException.TYPE_INTERRUPTED";
    public static final String TYPE_NO_CREDENTIAL = "android.credentials.GetCredentialException.TYPE_NO_CREDENTIAL";
    public static final String TYPE_UNKNOWN = "android.credentials.GetCredentialException.TYPE_UNKNOWN";
    private final String type;
    public GetCredentialException(String type, String message) { super(message); this.type = type; }
    public String getType() { return type; }
}`,
		"CredentialManager.java": `package android.credentials;
import android.content.Context;
import android.os.CancellationSignal;
import android.os.OutcomeReceiver;
import java.util.concurrent.Executor;
public final class CredentialManager {
    public int createCalls, getCalls;
    public CreateCredentialRequest lastCreate;
    public GetCredentialRequest lastGet;
    public CancellationSignal lastSignal;
    public Executor lastExecutor;
    public OutcomeReceiver<CreateCredentialResponse, CreateCredentialException> lastCreateReceiver;
    public OutcomeReceiver<GetCredentialResponse, GetCredentialException> lastGetReceiver;
    public RuntimeException throwOnCall;
    public void createCredential(Context context, CreateCredentialRequest request, CancellationSignal signal,
            Executor executor, OutcomeReceiver<CreateCredentialResponse, CreateCredentialException> callback) {
        createCalls++;
        lastCreate = request;
        lastSignal = signal;
        lastExecutor = executor;
        lastCreateReceiver = callback;
        if (throwOnCall != null) throw throwOnCall;
    }
    public void getCredential(Context context, GetCredentialRequest request, CancellationSignal signal,
            Executor executor, OutcomeReceiver<GetCredentialResponse, GetCredentialException> callback) {
        getCalls++;
        lastGet = request;
        lastSignal = signal;
        lastExecutor = executor;
        lastGetReceiver = callback;
        if (throwOnCall != null) throw throwOnCall;
    }
}`,
		"JSONException.java": `package org.json;
public class JSONException extends Exception {
    public JSONException(String message) { super(message); }
}`,
		"JSONArray.java": `package org.json;
import java.util.ArrayList;
import java.util.Collection;
import java.util.List;
public class JSONArray {
    public final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Collection<?> values) { items.addAll(values); }
}`,
		"JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    public final Map<String, Object> fields = new LinkedHashMap<>();
    public JSONObject() {}
    public JSONObject(Map<?, ?> copy) {
        for (Map.Entry<?, ?> entry : copy.entrySet()) fields.put(String.valueOf(entry.getKey()), entry.getValue());
    }
    public JSONObject(String raw) throws JSONException {
        if (raw == null) throw new JSONException("null");
        String trimmed = raw.trim();
        if (!trimmed.startsWith("{") || !trimmed.endsWith("}")) throw new JSONException("not an object");
        if (trimmed.contains("INVALID")) throw new JSONException("syntax error");
        String body = trimmed.substring(1, trimmed.length() - 1).trim();
        if (!body.isEmpty()) fields.put("_raw", body);
    }
    public JSONObject put(String key, Object value) { fields.put(key, value); return this; }
    public Object remove(String key) { return fields.remove(key); }
    public boolean has(String key) { return fields.containsKey(key); }
    public int length() { return fields.size(); }
    public JSONObject optJSONObject(String key) {
        Object value = fields.get(key);
        return value instanceof JSONObject ? (JSONObject) value : null;
    }
    public JSONObject getJSONObject(String key) throws JSONException {
        JSONObject value = optJSONObject(key);
        if (value == null) throw new JSONException("missing " + key);
        return value;
    }
    public String optString(String key) {
        Object value = fields.get(key);
        return value instanceof String ? (String) value : "";
    }
}`,
		"JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class JSON {
    public static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
        return result;
    }
}`,
		"Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"MotionSensors.java":     `package dev.gofastr.nativeui; class MotionSensors { static final String CAPABILITY = "motion/v1"; }`,
		"WindowBrightness.java":  `package dev.gofastr.nativeui; class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }`,
		"ScreenOrientation.java": `package dev.gofastr.nativeui; class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }`,
		"StatusBar.java":         `package dev.gofastr.nativeui; class StatusBar { static final String CAPABILITY = "status-bar/v1"; }`,
		"SystemHandoff.java":     `package dev.gofastr.nativeui; class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }`,
	}
	for name, source := range extra {
		sources[name] = source
	}

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for name, source := range sources {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android passkey checks: %v\n%s", err, output)
	}
	if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui."+class).CombinedOutput(); err != nil {
		t.Fatalf("Android passkey checks: %v\n%s", err, output)
	}
}

const androidPasskeysChecks = `package dev.gofastr.nativeui;

import android.app.Activity;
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
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.Executor;
import java.util.function.Consumer;
import org.json.JSONArray;
import org.json.JSONObject;

public class PasskeysChecks {
    private static final String CREATE_REQ = "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":{\"id\":\"example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}";
    private static final String SIGN_IN_REQ = "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rpId\":\"example.com\"}";
    private static final String REG_RESP = "{\"id\":\"cred-create-1\",\"type\":\"public-key\",\"response\":{\"clientDataJSON\":\"e30\"}}";
    private static final String AUTH_RESP = "{\"id\":\"cred-signin-1\",\"type\":\"public-key\",\"response\":{\"clientDataJSON\":\"e30\"}}";

    final ArrayDeque<Runnable> mainQueue = new ArrayDeque<>();
    final Executor mainExecutor = mainQueue::add;
    final CredentialManager manager = new CredentialManager();
    final Activity host = new Activity();
    final Passkeys passkeys = new Passkeys(host, mainExecutor);
    final List<JSONObject> results = new ArrayList<>();

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    void drainMain() {
        while (!mainQueue.isEmpty()) mainQueue.remove().run();
    }

    JSONObject expectSingle(String status) {
        check(results.size() == 1, "expected 1 result, got " + results.size());
        JSONObject out = results.remove(0);
        check(status.equals(out.optString("status")), "expected status " + status + ", got " + out.optString("status"));
        if (!"completed".equals(status)) {
            check(out.optJSONObject("passkey") == null, "non-completed outcome leaked passkey payload");
        }
        return out;
    }

    public static void main(String[] args) throws Exception {
        PasskeysChecks suite = new PasskeysChecks();
        suite.discoveryWithoutPrompting();
        suite.createHappyPath();
        suite.signInHappyPath();
        suite.errorMappings();
        suite.cancellationAndLifecycle();
        suite.servicesDispatchAndAdmission();
        suite.legacyHelloFallback();
    }

    void discoveryWithoutPrompting() {
        Build.VERSION.SDK_INT = 33;
        host.service = manager;
        check(!Passkeys.available(host), "API 33 must report passkeys unavailable");
        Build.VERSION.SDK_INT = 34;
        host.service = null;
        check(!Passkeys.available(host), "null CredentialManager must report unavailable");
        host.service = manager;
        check(Passkeys.available(host), "API 34 with CredentialManager must report available");
        check(Passkeys.operations().equals(Arrays.asList("create", "sign-in")), "operations list");
        check(manager.createCalls == 0 && manager.getCalls == 0, "discovery must not prompt");

        // Verify API 33 refuses execution cleanly as unsupported.
        Build.VERSION.SDK_INT = 33;
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, new Object(), results::add);
        expectSingle("unsupported");
        check(manager.getCalls == 0, "API 33 must not call CredentialManager");
        Build.VERSION.SDK_INT = 34;
    }

    void createHappyPath() {
        Object owner = new Object();
        passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, owner, results::add);
        check(manager.createCalls == 1 && manager.lastCreate != null, "createCredential not called");
        CreateCredentialRequest req = manager.lastCreate;
        check(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL.equals(req.getType()), "create type");
        check(req.alwaysSendAppInfoToProvider(), "alwaysSendAppInfoToProvider");
        check(CREATE_REQ.equals(req.getCredentialData().getString(Passkeys.BUNDLE_KEY_REQUEST_JSON)), "credentialData requestJSON");
        check(Passkeys.SUBTYPE_CREATE_REQUEST.equals(req.getCredentialData().getString(Passkeys.BUNDLE_KEY_SUBTYPE)), "credentialData subtype");
        check(CREATE_REQ.equals(req.getCandidateQueryData().getString(Passkeys.BUNDLE_KEY_REQUEST_JSON)), "candidateQueryData requestJSON");
        check(Passkeys.SUBTYPE_CREATE_REQUEST.equals(req.getCandidateQueryData().getString(Passkeys.BUNDLE_KEY_SUBTYPE)), "candidateQueryData subtype");
        check(manager.lastExecutor == mainExecutor, "mainExecutor not passed to createCredential");

        // Concurrent request while active is rejected.
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, owner, results::add);
        expectSingle("failed");

        Bundle responseBundle = new Bundle();
        responseBundle.putString(Passkeys.BUNDLE_KEY_REGISTRATION_RESPONSE_JSON, REG_RESP);
        manager.lastExecutor.execute(() -> manager.lastCreateReceiver.onResult(new CreateCredentialResponse(responseBundle)));
        check(results.isEmpty(), "result must wait for main executor");
        drainMain();
        JSONObject completed = expectSingle("completed");
        JSONObject passkey = completed.optJSONObject("passkey");
        check(passkey != null && REG_RESP.equals(passkey.optString("responseJSON")), "registration responseJSON mismatch");

        // Late duplicate callback is ignored (one-shot).
        manager.lastCreateReceiver.onResult(new CreateCredentialResponse(responseBundle));
        check(results.isEmpty(), "duplicate create callback must be ignored");
    }

    void signInHappyPath() {
        Object owner = new Object();
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, owner, results::add);
        check(manager.getCalls == 1 && manager.lastGet != null, "getCredential not called");
        List<CredentialOption> options = manager.lastGet.getCredentialOptions();
        check(options.size() == 1, "expected one credential option");
        CredentialOption option = options.get(0);
        check(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL.equals(option.getType()), "option type");
        check(SIGN_IN_REQ.equals(option.getCredentialRetrievalData().getString(Passkeys.BUNDLE_KEY_REQUEST_JSON)), "retrievalData requestJSON");
        check(Passkeys.SUBTYPE_GET_OPTION.equals(option.getCredentialRetrievalData().getString(Passkeys.BUNDLE_KEY_SUBTYPE)), "retrievalData subtype");
        check(SIGN_IN_REQ.equals(option.getCandidateQueryData().getString(Passkeys.BUNDLE_KEY_REQUEST_JSON)), "candidateQueryData requestJSON");
        check(manager.lastExecutor == mainExecutor, "mainExecutor not passed to getCredential");

        Bundle responseBundle = new Bundle();
        responseBundle.putString(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP);
        Credential credential = new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, responseBundle);
        manager.lastExecutor.execute(() -> manager.lastGetReceiver.onResult(new GetCredentialResponse(credential)));
        drainMain();
        JSONObject completed = expectSingle("completed");
        JSONObject passkey = completed.optJSONObject("passkey");
        check(passkey != null && AUTH_RESP.equals(passkey.optString("responseJSON")), "authentication responseJSON mismatch");
    }

    void errorMappings() {
        Object owner = new Object();
        // Unsupported operation
        passkeys.run(JSON.object("operation", "delete", "requestJSON", SIGN_IN_REQ), true, owner, results::add);
        expectSingle("unsupported");
        // Invalid requestJSON
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", "{INVALID}"), true, owner, results::add);
        expectSingle("failed");

        // Create errors: USER_CANCELED, INTERRUPTED, NO_CREATE_OPTIONS, UNKNOWN
        for (String[] pair : new String[][]{
                {CreateCredentialException.TYPE_USER_CANCELED, "cancelled"},
                {CreateCredentialException.TYPE_INTERRUPTED, "cancelled"},
                {CreateCredentialException.TYPE_NO_CREATE_OPTIONS, "unsupported"},
                {CreateCredentialException.TYPE_UNKNOWN, "failed"},
        }) {
            passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, owner, results::add);
            manager.lastCreateReceiver.onError(new CreateCredentialException(pair[0], "secret-provider-detail-42"));
            JSONObject out = expectSingle(pair[1]);
            check(!out.optString("message").contains("secret-provider-detail-42"), "error leaked provider detail");
        }

        // Get errors: USER_CANCELED, INTERRUPTED, NO_CREDENTIAL, UNKNOWN
        for (String[] pair : new String[][]{
                {GetCredentialException.TYPE_USER_CANCELED, "cancelled"},
                {GetCredentialException.TYPE_INTERRUPTED, "cancelled"},
                {GetCredentialException.TYPE_NO_CREDENTIAL, "unsupported"},
                {GetCredentialException.TYPE_UNKNOWN, "failed"},
        }) {
            passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, owner, results::add);
            manager.lastGetReceiver.onError(new GetCredentialException(pair[0], "secret-account-detail-99"));
            JSONObject out = expectSingle(pair[1]);
            check(!out.optString("message").contains("secret-account-detail-99"), "error leaked account detail");
        }

        // Invalid response payload / wrong credential type
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, owner, results::add);
        Bundle wrong = new Bundle();
        wrong.putString(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP);
        manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential("android.credentials.TYPE_PASSWORD_CREDENTIAL", wrong)));
        expectSingle("failed");

        // Runtime exception from CredentialManager
        manager.throwOnCall = new IllegalStateException("internal-secret");
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, owner, results::add);
        manager.throwOnCall = null;
        JSONObject failed = expectSingle("failed");
        check(!failed.optString("message").contains("internal-secret"), "runtime exception leaked message");
    }

    void cancellationAndLifecycle() {
        Object ownerA = new Object();
        Object ownerB = new Object();

        // ownerLost cancels CancellationSignal immediately and settles once even if cancel listener synchronously fires onError.
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, ownerA, results::add);
        CancellationSignal signal = manager.lastSignal;
        signal.setOnCancelListener(() -> manager.lastGetReceiver.onError(new GetCredentialException(GetCredentialException.TYPE_USER_CANCELED, "cancelled")));
        passkeys.ownerLost(ownerB);
        check(!signal.isCanceled() && results.isEmpty(), "unrelated ownerLost must not cancel");
        passkeys.ownerLost(ownerA);
        check(signal.isCanceled() && signal.cancelCount == 1, "ownerLost must cancel CancellationSignal immediately");
        expectSingle("cancelled");
        // Late callback after ownerLost is ignored.
        Bundle late = new Bundle();
        late.putString(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP);
        manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, late)));
        check(results.isEmpty(), "late callback after ownerLost must be ignored");

        // dispose cancels CancellationSignal immediately without invoking settlement callback.
        passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, ownerA, results::add);
        CancellationSignal disposeSignal = manager.lastSignal;
        passkeys.dispose();
        check(disposeSignal.isCanceled(), "dispose must cancel CancellationSignal immediately");
        check(results.isEmpty(), "dispose must not invoke settlement");
        manager.lastCreateReceiver.onError(new CreateCredentialException(CreateCredentialException.TYPE_USER_CANCELED, "late"));
        check(results.isEmpty(), "late callback after dispose must be ignored");
    }

    final class ServicesDispatchHarness {
        final Passkeys passkeys = PasskeysChecks.this.passkeys;
        boolean foreground = true;
        final List<JSONObject> finished = new ArrayList<>();
        void finish(JSONObject outcome) { finished.add(outcome); }
        JSONObject outcome(String status, String message) { return Services.outcome(status, message); }
        Consumer<JSONObject> taskCallback(Consumer<JSONObject> settle) { return settle; }
        void dispatch(JSONObject request, boolean admittedAction, Object owner) {
            if (false) {}
            // Production passkey dispatch
            else throw new AssertionError("passkey request was not dispatched");
        }
    }

    void servicesDispatchAndAdmission() {
        ServicesDispatchHarness harness = new ServicesDispatchHarness();
        Object owner = new Object();
        JSONObject service = JSON.object("passkey", JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ));
        int before = manager.getCalls;

        // Not admitted -> cancelled without calling CredentialManager
        harness.foreground = true;
        harness.dispatch(service, false, owner);
        check(harness.finished.size() == 1 && "cancelled".equals(harness.finished.remove(0).optString("status")), "unadmitted action must cancel");
        check(manager.getCalls == before, "unadmitted action called CredentialManager");

        // Not foreground -> cancelled without calling CredentialManager
        harness.foreground = false;
        harness.dispatch(service, true, owner);
        check(harness.finished.size() == 1 && "cancelled".equals(harness.finished.remove(0).optString("status")), "background action must cancel");
        check(manager.getCalls == before, "background action called CredentialManager");

        // Null passkey object -> failed without calling CredentialManager
        harness.foreground = true;
        harness.dispatch(JSON.object("passkey", "not-an-object"), true, owner);
        check(harness.finished.size() == 1 && "failed".equals(harness.finished.remove(0).optString("status")), "malformed passkey field must fail");
        check(manager.getCalls == before, "malformed passkey called CredentialManager");

        // Admitted && foreground -> dispatches to CredentialManager and settles
        harness.dispatch(service, true, owner);
        check(manager.getCalls == before + 1, "admitted foreground action did not call CredentialManager");
        Bundle ok = new Bundle();
        ok.putString(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP);
        manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, ok)));
        check(harness.finished.size() == 1 && "completed".equals(harness.finished.remove(0).optString("status")), "dispatched passkey did not settle");
    }

    // Legacy-hello fallback harness executing GofastrActivity.connect(...)
    static final class LegacyHelloHarness {
        String mode;
        int attempts;
        JSONObject lastHello;

        JSONObject command(JSONObject request) throws Exception {
            attempts++;
            JSONObject hello = request.getJSONObject("hello");
            lastHello = hello;
            JSONObject caps = hello.getJSONObject("capabilities");
            if ("reject-passkeys".equals(mode) && caps.has(Passkeys.CAPABILITY)) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"passkeys/v1\""));
            }
            if ("reject-lifecycle".equals(mode) && caps.has("lifecycle/v1")) {
                return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
            }
            if ("reject-operations".equals(mode) && hello.has("operations")) {
                throw new Exception("nativeui: invalid command");
            }
            return JSON.object("connection", "conn-1");
        }

    // Production activity connect
    }

    void legacyHelloFallback() throws Exception {
        for (String mode : new String[]{"reject-passkeys", "reject-lifecycle", "reject-operations"}) {
            LegacyHelloHarness harness = new LegacyHelloHarness();
            harness.mode = mode;
            Map<String, String> caps = new LinkedHashMap<>();
            caps.put("lifecycle/v1", "available");
            caps.put(Passkeys.CAPABILITY, "available");
            caps.put(StatusBar.CAPABILITY, "available");
            Map<String, List<String>> ops = new LinkedHashMap<>();
            ops.put(Passkeys.CAPABILITY, Passkeys.operations());
            ops.put("deviceinfo/v1", Arrays.asList("info", "battery", "locale"));
            JSONObject reply = harness.connect(caps, ops);
            check("conn-1".equals(reply.optString("connection")), mode + " did not connect");
            check(harness.attempts == 2, mode + " expected 2 attempts, got " + harness.attempts);
            JSONObject finalCaps = harness.lastHello.getJSONObject("capabilities");
            check(!finalCaps.has(Passkeys.CAPABILITY), mode + " did not omit passkeys/v1 capability");
            if (harness.lastHello.has("operations")) {
                check(!harness.lastHello.getJSONObject("operations").has(Passkeys.CAPABILITY), mode + " did not omit passkeys/v1 operations");
            }
        }
    }
}
`
