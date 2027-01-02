package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/androidcfg"
	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/device/nfc"
	"github.com/DonaldMurillo/gofastr-native/internal/javacheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestAndroidPasskeysRPIDFlag(t *testing.T) {
	t.Parallel()
	got, err := androidcfg.ParseAndroidPasskeysRPIDs("example.com, auth.example.com, example.com, xn--bcher-kva.example")
	if err != nil || !slices.Equal(got, []string{"example.com", "auth.example.com", "xn--bcher-kva.example"}) {
		t.Fatalf("parseAndroidPasskeysRPIDs valid = %v, %v", got, err)
	}
	if empty, err := androidcfg.ParseAndroidPasskeysRPIDs(""); err != nil || len(empty) != 0 {
		t.Fatalf("parseAndroidPasskeysRPIDs empty = %v, %v", empty, err)
	}
	for _, invalid := range []string{
		" ", "example.com,", ",example.com", "example.com,,auth.example.com", "localhost", "sub.localhost", "127.0.0.1", "::1",
		"*.example.com", "https://example.com", "example.com/login", "example.com:443", "user@example.com", "Example.com",
		".example.com", "example.com.", "-example.com", "example-.com", "example.com\n", "example.com\x00", "example.123", strings.Repeat("a", 64) + ".example.com",
	} {
		if _, err := androidcfg.ParseAndroidPasskeysRPIDs(invalid); err == nil {
			t.Errorf("accepted invalid --android-passkeys-rp-id %q", invalid)
		}
	}
	for _, args := range [][]string{
		{"doctor", "--platform", "android", "--android-passkeys-rp-id", "example.com"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused", "--android-passkeys-rp-id", "example.com"},
		{"build", "--platform", "android", "--renderer", "webview", "--pkg", "unused", "--android-passkeys-rp-id", "example.com"},
		{"build", "--platform", "windows", "--renderer", "native", "--pkg", "unused", "--android-passkeys-rp-id", "example.com"},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--android-passkeys-rp-id", ""},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--android-passkeys-rp-id", "   "},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--android-passkeys-rp-id", "localhost"},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--android-passkeys-rp-id", "https://example.com"},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--android-passkeys-rp-id", "*.example.com"},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "--android-passkeys-rp-id") {
			t.Errorf("expected flag error for %v, got %d, %s", args, code, stderr.String())
		}
	}
}

func TestAndroidPasskeysActivityOptIn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, renderer, rpIDs string
		want                  bool
	}{
		{"default", "native", "", false},
		{"opt-in", "native", "example.com,auth.example.com", true},
		{"webview", "webview", "example.com", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = tc.renderer
			var err error
			if a.AndroidPasskeysRPIDs, err = androidcfg.ParseAndroidPasskeysRPIDs(tc.rpIDs); err != nil {
				t.Fatal(err)
			}
			activity := renderAndroidTemplate(t, "templates/android/MainActivity.java.tmpl", a)
			if bytes.Contains(activity, []byte("passkeyRPIDs()")) != tc.want {
				t.Fatalf("passkeyRPIDs override mismatch want=%v", tc.want)
			}
			if tc.want {
				assertContainsAll(t, "MainActivity", string(activity), `java.util.Arrays.asList("example.com", "auth.example.com")`)
			}
			if slices.Contains(newReleaseReport(a, "android-emu").Features, "passkeys") != (tc.rpIDs != "") {
				t.Fatalf("release report passkeys mismatch")
			}
		})
	}
}

func TestAndroidPasskeysWiring(t *testing.T) {
	t.Parallel()
	activity, services := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "Services.java")
	hello := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	gate := strings.Index(hello, "applyPasskeySupport(caps, operations);")
	for _, m := range []string{"Extensions.Discovery extensions = Extensions.discover(this);", "caps.putAll(extensions.capabilities);", "operations = extensions.operations;"} {
		if i := strings.Index(hello, m); i < 0 || i >= gate {
			t.Errorf("passkey support must be applied after %s", m)
		}
	}
	assertNotContainsAny(t, "hello", hello, "createCredential", "getCredential")
	assertContainsAll(t, "Services.java", services,
		`private final Passkeys passkeys;`, `this.passkeys=new Passkeys(host,host.main::post,host.passkeyRPIDs());`,
		`else passkeys.run(passkey, admittedAction && foreground, owner, taskCallback(this::finish));`, `passkeys.ownerLost(owner);`, `passkeys.dispose();`)
	assertContainsAll(t, "GofastrActivity.java", activity, `services.cancelPasskeys();`)
}

func TestAndroidPasskeysAdapterAndDispatch(t *testing.T) {
	t.Parallel()
	services, activity := readAndroidSource(t, "Services.java"), readAndroidSource(t, "GofastrActivity.java")
	fixture := strings.NewReplacer(
		"// DISPATCH", androidJavaSection(t, services, `            else if(request.has("passkey")) {`, `            else if(request.has("storeReview"))`),
		"// DEFAULT_RP", androidJavaSection(t, activity, "    protected List<String> passkeyRPIDs()", "    protected List<String> appLinkHosts()"),
		"// APPLY_SUPPORT", androidJavaSection(t, activity, "    private void applyPasskeySupport(", "    private JSONObject connect("),
		"// SEND_HELLO", androidJavaSection(t, activity, "applyPasskeySupport(caps, operations);", `if (reply.has("error"))`),
		"// CONNECT", androidJavaSection(t, activity, "    private JSONObject connect(", "    private JSONObject request(Frame"),
	).Replace(androidPasskeysChecks)

	runAndroidJavac(t, androidFiles(
		androidStubs("json", "os"),
		androidRenderSources(t, "Passkeys.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/PasskeysChecks.java": fixture,
			"dev/gofastr/nativeui/Services.java": `package dev.gofastr.nativeui; import org.json.JSONObject;
public class Services { private final Passkeys passkeys; Services(Passkeys p) { passkeys = p; } ` +
				androidJavaSection(t, services, "    boolean supportsPasskeys()", "\n") +
				` public static JSONObject outcome(String s, String m) { return JSON.object("status", s, "message", m); } }`,
			"android/content/Context.java":        `package android.content; public class Context { public Object service; @SuppressWarnings("unchecked") public <T> T getSystemService(Class<T> t) { return t.isInstance(service) ? (T) service : null; } }`,
			"android/app/Activity.java":           `package android.app; import android.content.Context; public class Activity extends Context {}`,
			"android/os/OutcomeReceiver.java":     `package android.os; public interface OutcomeReceiver<R, E extends Throwable> { void onResult(R r); default void onError(E e) {} }`,
			"android/credentials/Credential.java": `package android.credentials; import android.os.Bundle; public final class Credential { private final String t; private final Bundle d; public Credential(String t, Bundle d){this.t=t;this.d=d;} public String getType(){return t;} public Bundle getData(){return d;} }`,
			"android/credentials/CreateCredentialRequest.java": `package android.credentials;
import android.os.Bundle;
public final class CreateCredentialRequest {
    public final String type; public final Bundle credentialData, candidateQueryData; public final boolean alwaysSendAppInfoToProvider;
    private CreateCredentialRequest(String t, Bundle c, Bundle q, boolean a) { type=t; credentialData=c; candidateQueryData=q; alwaysSendAppInfoToProvider=a; }
    public String getType(){return type;} public Bundle getCredentialData(){return credentialData;} public Bundle getCandidateQueryData(){return candidateQueryData;} public boolean alwaysSendAppInfoToProvider(){return alwaysSendAppInfoToProvider;}
    public static final class Builder { private final String t; private final Bundle c, q; private boolean a; public Builder(String t, Bundle c, Bundle q){this.t=t;this.c=c;this.q=q;} public Builder setAlwaysSendAppInfoToProvider(boolean v){a=v;return this;} public CreateCredentialRequest build(){return new CreateCredentialRequest(t,c,q,a);} }
}`,
			"android/credentials/CreateCredentialResponse.java":  `package android.credentials; import android.os.Bundle; public final class CreateCredentialResponse { private final Bundle d; public CreateCredentialResponse(Bundle d){this.d=d;} public Bundle getData(){return d;} }`,
			"android/credentials/CreateCredentialException.java": `package android.credentials; public class CreateCredentialException extends Exception { public static final String TYPE_USER_CANCELED="android.credentials.CreateCredentialException.TYPE_USER_CANCELED", TYPE_INTERRUPTED="android.credentials.CreateCredentialException.TYPE_INTERRUPTED", TYPE_NO_CREATE_OPTIONS="android.credentials.CreateCredentialException.TYPE_NO_CREATE_OPTIONS", TYPE_UNKNOWN="android.credentials.CreateCredentialException.TYPE_UNKNOWN"; private final String t; public CreateCredentialException(String t, String m){super(m);this.t=t;} public String getType(){return t;} }`,
			"android/credentials/CredentialOption.java": `package android.credentials;
import android.os.Bundle;
public final class CredentialOption {
    public final String type; public final Bundle retrievalData, candidateQueryData;
    private CredentialOption(String t, Bundle r, Bundle q){type=t;retrievalData=r;candidateQueryData=q;}
    public String getType(){return type;} public Bundle getCredentialRetrievalData(){return retrievalData;} public Bundle getCandidateQueryData(){return candidateQueryData;}
    public static final class Builder { private final String t; private final Bundle r, q; public Builder(String t, Bundle r, Bundle q){this.t=t;this.r=r;this.q=q;} public CredentialOption build(){return new CredentialOption(t,r,q);} }
}`,
			"android/credentials/GetCredentialRequest.java": `package android.credentials;
import android.os.Bundle; import java.util.*;
public final class GetCredentialRequest {
    public final Bundle data; public final List<CredentialOption> options;
    private GetCredentialRequest(Bundle d, List<CredentialOption> o){data=d;options=o;} public Bundle getData(){return data;} public List<CredentialOption> getCredentialOptions(){return options;}
    public static final class Builder { private final Bundle d; private final List<CredentialOption> o = new ArrayList<>(); public Builder(Bundle d){this.d=d;} public Builder addCredentialOption(CredentialOption v){o.add(v);return this;} public GetCredentialRequest build(){return new GetCredentialRequest(d,o);} }
}`,
			"android/credentials/GetCredentialResponse.java":  `package android.credentials; public final class GetCredentialResponse { private final Credential c; public GetCredentialResponse(Credential c){this.c=c;} public Credential getCredential(){return c;} }`,
			"android/credentials/GetCredentialException.java": `package android.credentials; public class GetCredentialException extends Exception { public static final String TYPE_USER_CANCELED="android.credentials.GetCredentialException.TYPE_USER_CANCELED", TYPE_INTERRUPTED="android.credentials.GetCredentialException.TYPE_INTERRUPTED", TYPE_NO_CREDENTIAL="android.credentials.GetCredentialException.TYPE_NO_CREDENTIAL", TYPE_UNKNOWN="android.credentials.GetCredentialException.TYPE_UNKNOWN"; private final String t; public GetCredentialException(String t, String m){super(m);this.t=t;} public String getType(){return t;} }`,
			"android/credentials/CredentialManager.java": `package android.credentials;
import android.content.Context; import android.os.*; import java.util.concurrent.Executor;
public final class CredentialManager {
    public int createCalls, getCalls; public CreateCredentialRequest lastCreate; public GetCredentialRequest lastGet;
    public CancellationSignal lastSignal; public Executor lastExecutor; public RuntimeException throwOnCall;
    public OutcomeReceiver<CreateCredentialResponse, CreateCredentialException> lastCreateReceiver;
    public OutcomeReceiver<GetCredentialResponse, GetCredentialException> lastGetReceiver;
    public void createCredential(Context c, CreateCredentialRequest r, CancellationSignal s, Executor e, OutcomeReceiver<CreateCredentialResponse, CreateCredentialException> cb) { createCalls++; lastCreate=r; lastSignal=s; lastExecutor=e; lastCreateReceiver=cb; if(throwOnCall!=null)throw throwOnCall; }
    public void getCredential(Context c, GetCredentialRequest r, CancellationSignal s, Executor e, OutcomeReceiver<GetCredentialResponse, GetCredentialException> cb) { getCalls++; lastGet=r; lastSignal=s; lastExecutor=e; lastGetReceiver=cb; if(throwOnCall!=null)throw throwOnCall; }
}`,
		},
	), "dev.gofastr.nativeui.PasskeysChecks")
}

const androidPasskeysChecks = `package dev.gofastr.nativeui;
import android.app.Activity; import android.credentials.*; import android.os.*; import java.util.*; import java.util.concurrent.Executor; import java.util.function.Consumer; import org.json.*;
public class PasskeysChecks {
` + androidConnectPeers + `
    private static final String CREATE_REQ = "{\"challenge\":\"CAFECAFECAFECAFECAFECA\",\"rp\":{\"id\":\"example.com\",\"name\":\"Example\"},\"user\":{\"id\":\"dXNlci1jYW5hcnk\",\"name\":\"account-canary@example.com\",\"displayName\":\"Display Canary\"},\"pubKeyCredParams\":[{\"type\":\"public-key\",\"alg\":-7}],\"excludeCredentials\":[{\"type\":\"public-key\",\"id\":\"ZXhjbHVkZS1jYW5hcnk\"}]}",
        SIGN_IN_REQ = "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rpId\":\"example.com\",\"allowCredentials\":[{\"type\":\"public-key\",\"id\":\"YWxsb3ctY2FuYXJ5\"}]}",
        SIGN_IN_ALT_RP_REQ = "{\"challenge\":\"CCCCCCCCCCCCCCCCCCCCCC\",\"rpId\":\"auth.example.com\"}",
        REG_RESP = "{\"id\":\"cred-create-1\",\"type\":\"public-key\",\"response\":{\"clientDataJSON\":\"e30\"}}",
        AUTH_RESP = "{\"id\":\"cred-signin-1\",\"type\":\"public-key\",\"response\":{\"clientDataJSON\":\"e30\"}}";
    final ArrayDeque<Runnable> mainQueue = new ArrayDeque<>(); final Executor mainExecutor = mainQueue::add;
    final CredentialManager manager = new CredentialManager(); final Activity host = new Activity();
    final Passkeys passkeys = new Passkeys(host, mainExecutor, Arrays.asList("example.com", "auth.example.com"));
    final List<JSONObject> results = new ArrayList<>();
    static void check(boolean ok, String m) { if (!ok) throw new AssertionError(m); }
    void drainMain() { while (!mainQueue.isEmpty()) mainQueue.remove().run(); }
    JSONObject expectSingle(String status) {
        check(results.size() == 1, "expected 1: " + results.size()); JSONObject out = results.remove(0);
        check(status.equals(out.optString("status")) && ("completed".equals(status) || out.optJSONObject("passkey") == null), "want " + status + " got " + out); return out;
    }
    static Bundle bundle(String k, String v) { Bundle b = new Bundle(); b.putString(k, v); return b; }
    static JSONObject candidateOptions(Bundle d, String st, String... canaries) throws Exception {
        check(d.strings.size() == 2 && st.equals(d.getString(Passkeys.BUNDLE_KEY_SUBTYPE)), "shape");
        String js = d.getString(Passkeys.BUNDLE_KEY_REQUEST_JSON); check(js != null, "json");
        for (String c : canaries) check(!js.contains(c), "canary " + c); return new JSONObject(js);
    }
    public static void main(String[] args) throws Exception {
        PasskeysChecks s = new PasskeysChecks();
        s.discoveryAndOptInGating(); s.helloOptInGating(); s.rpIdEnforcement(); s.createHappyPath(); s.signInHappyPath();
        s.errorMappings(); s.cancellationAndLifecycle(); s.staleCallbackFence(); s.servicesDispatchAndAdmission(); s.legacyHelloFallback();
    }
    void discoveryAndOptInGating() {
        Build.VERSION.SDK_INT = 34; host.service = manager;
        Passkeys unc = new Passkeys(host, mainExecutor, Collections.emptyList()); check(!unc.available(), "unconf");
        unc.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, new Object(), results::add); expectSingle("unsupported");
        unc.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, new Object(), results::add); expectSingle("unsupported");
        check(manager.createCalls == 0 && manager.getCalls == 0, "no calls");
        Build.VERSION.SDK_INT = 33; check(!Passkeys.available(host) && !passkeys.available(), "api33");
        Build.VERSION.SDK_INT = 34; host.service = null; check(!Passkeys.available(host) && !passkeys.available(), "null");
        host.service = manager; check(Passkeys.available(host) && passkeys.available() && Passkeys.operations().equals(List.of("create", "sign-in")) && manager.createCalls == 0 && manager.getCalls == 0, "ok");
        Build.VERSION.SDK_INT = 33; passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, new Object(), results::add); expectSingle("unsupported");
        check(manager.getCalls == 0, "api33 run"); Build.VERSION.SDK_INT = 34;
    }
    void rpIdEnforcement() {
        Object o = new Object(); int cb = manager.createCalls, gb = manager.getCalls;
        for (String bad : new String[]{"{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":{\"id\":\"evil.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":{\"id\":\"sub.example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":{\"id\":\"Example.com\"},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":{\"id\":null},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":{\"id\":123},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":{},\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rp\":\"example.com\",\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}", "{\"challenge\":\"AAAAAAAAAAAAAAAAAAAAAA\",\"rpId\":\"example.com\",\"user\":{\"id\":\"dTE\",\"name\":\"alice\"}}"}) {
            passkeys.run(JSON.object("operation", "create", "requestJSON", bad), true, o, results::add); JSONObject r = expectSingle("failed");
            check(!r.optString("message").contains("evil.com") && !r.optString("message").contains("sub.example.com"), "leak");
        }
        check(manager.createCalls == cb, "bad create");
        for (String bad : new String[]{"{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rpId\":\"evil.com\"}", "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rpId\":\"sub.example.com\"}", "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rpId\":\"Example.com\"}", "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rpId\":null}", "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rpId\":123}", "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\"}", "{\"challenge\":\"BBBBBBBBBBBBBBBBBBBBBB\",\"rp\":{\"id\":\"example.com\"}}"}) {
            passkeys.run(JSON.object("operation", "sign-in", "requestJSON", bad), true, o, results::add); JSONObject r = expectSingle("failed");
            check(!r.optString("message").contains("evil.com") && !r.optString("message").contains("sub.example.com"), "leak");
        }
        check(manager.getCalls == gb, "bad sign-in");
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_ALT_RP_REQ), true, o, results::add); check(manager.getCalls == gb + 1, "alt rp");
        manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, bundle(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP)))); expectSingle("completed");
    }
    void createHappyPath() throws Exception {
        Object o = new Object(); int b = manager.createCalls; passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, o, results::add);
        CreateCredentialRequest req = manager.lastCreate; check(manager.createCalls == b + 1 && req != null && Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL.equals(req.getType()) && req.alwaysSendAppInfoToProvider()
            && CREATE_REQ.equals(req.getCredentialData().getString(Passkeys.BUNDLE_KEY_REQUEST_JSON)) && Passkeys.SUBTYPE_CREATE_REQUEST.equals(req.getCredentialData().getString(Passkeys.BUNDLE_KEY_SUBTYPE)) && manager.lastExecutor == mainExecutor, "create");
        JSONObject q = candidateOptions(req.getCandidateQueryData(), Passkeys.SUBTYPE_CREATE_REQUEST, "account-canary@example.com", "Display Canary", "dXNlci1jYW5hcnk", "ZXhjbHVkZS1jYW5hcnk", "CAFECAFECAFECAFECAFECA");
        check(q.length() == 1 && q.getJSONObject("rp").length() == 1 && "example.com".equals(q.getJSONObject("rp").optString("id")), "create query");
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, o, results::add); expectSingle("failed");
        Bundle rb = bundle(Passkeys.BUNDLE_KEY_REGISTRATION_RESPONSE_JSON, REG_RESP);
        manager.lastExecutor.execute(() -> manager.lastCreateReceiver.onResult(new CreateCredentialResponse(rb))); check(results.isEmpty(), "wait main"); drainMain();
        check(REG_RESP.equals(expectSingle("completed").optJSONObject("passkey").optString("responseJSON")), "resp");
        manager.lastCreateReceiver.onResult(new CreateCredentialResponse(rb)); check(results.isEmpty(), "dup");
    }
    void signInHappyPath() throws Exception {
        Object o = new Object(); int b = manager.getCalls; passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, o, results::add);
        check(manager.getCalls == b + 1 && manager.lastGet.getCredentialOptions().size() == 1 && manager.lastExecutor == mainExecutor, "get");
        CredentialOption opt = manager.lastGet.getCredentialOptions().get(0);
        check(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL.equals(opt.getType()) && SIGN_IN_REQ.equals(opt.getCredentialRetrievalData().getString(Passkeys.BUNDLE_KEY_REQUEST_JSON)) && Passkeys.SUBTYPE_GET_OPTION.equals(opt.getCredentialRetrievalData().getString(Passkeys.BUNDLE_KEY_SUBTYPE)), "opt");
        JSONObject q = candidateOptions(opt.getCandidateQueryData(), Passkeys.SUBTYPE_GET_OPTION, "YWxsb3ctY2FuYXJ5", "BBBBBBBBBBBBBBBBBBBBBB");
        check(q.length() == 2 && "example.com".equals(q.optString("rpId")) && Arrays.equals(java.util.Base64.getUrlDecoder().decode(q.optString("challenge")), new byte[16]), "get query");
        manager.lastExecutor.execute(() -> manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, bundle(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP)))));
        drainMain(); check(AUTH_RESP.equals(expectSingle("completed").optJSONObject("passkey").optString("responseJSON")), "auth resp");
    }
    void errorMappings() {
        Object o = new Object();
        passkeys.run(JSON.object("operation", "delete", "requestJSON", SIGN_IN_REQ), true, o, results::add); expectSingle("unsupported");
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", "{INVALID}"), true, o, results::add); expectSingle("failed");
        for (String[] p : new String[][]{{CreateCredentialException.TYPE_USER_CANCELED,"cancelled"},{CreateCredentialException.TYPE_INTERRUPTED,"cancelled"},{CreateCredentialException.TYPE_NO_CREATE_OPTIONS,"unsupported"},{CreateCredentialException.TYPE_UNKNOWN,"failed"}}) {
            passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, o, results::add); manager.lastCreateReceiver.onError(new CreateCredentialException(p[0], "secret-provider-detail-42"));
            check(!expectSingle(p[1]).optString("message").contains("secret-provider-detail-42"), "leak c");
        }
        for (String[] p : new String[][]{{GetCredentialException.TYPE_USER_CANCELED,"cancelled"},{GetCredentialException.TYPE_INTERRUPTED,"cancelled"},{GetCredentialException.TYPE_NO_CREDENTIAL,"unsupported"},{GetCredentialException.TYPE_UNKNOWN,"failed"}}) {
            passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, o, results::add); manager.lastGetReceiver.onError(new GetCredentialException(p[0], "secret-account-detail-99"));
            check(!expectSingle(p[1]).optString("message").contains("secret-account-detail-99"), "leak g");
        }
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, o, results::add);
        manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential("android.credentials.TYPE_PASSWORD_CREDENTIAL", bundle(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP)))); expectSingle("failed");
        manager.throwOnCall = new IllegalStateException("internal-secret"); passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, o, results::add); manager.throwOnCall = null;
        check(!expectSingle("failed").optString("message").contains("internal-secret"), "leak rt");
    }
    void cancellationAndLifecycle() {
        Object a = new Object(), b = new Object();
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, a, results::add); CancellationSignal sig = manager.lastSignal;
        sig.setOnCancelListener(() -> manager.lastGetReceiver.onError(new GetCredentialException(GetCredentialException.TYPE_USER_CANCELED, "cancelled")));
        passkeys.ownerLost(b); check(!sig.isCanceled() && results.isEmpty(), "other");
        passkeys.ownerLost(a); check(sig.isCanceled() && sig.cancelCount == 1, "cancel"); expectSingle("cancelled");
        manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, bundle(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP)))); check(results.isEmpty(), "late");
        passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, a, results::add); CancellationSignal ds = manager.lastSignal;
        passkeys.dispose(); check(ds.isCanceled() && results.isEmpty(), "dispose");
        manager.lastCreateReceiver.onError(new CreateCredentialException(CreateCredentialException.TYPE_USER_CANCELED, "late")); check(results.isEmpty(), "late disp");
    }
    void staleCallbackFence() {
        Object a = new Object(), b = new Object(); List<JSONObject> rA = new ArrayList<>(), rB = new ArrayList<>();
        Bundle reg = bundle(Passkeys.BUNDLE_KEY_REGISTRATION_RESPONSE_JSON, REG_RESP), auth = bundle(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP);
        passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, a, rA::add); var recA = manager.lastCreateReceiver; CancellationSignal sigA = manager.lastSignal;
        passkeys.ownerLost(a); check(sigA.isCanceled() && rA.size() == 1 && "cancelled".equals(rA.remove(0).optString("status")), "cancelA");
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, b, rB::add); var recB = manager.lastGetReceiver;
        recA.onResult(new CreateCredentialResponse(reg)); recA.onError(new CreateCredentialException(CreateCredentialException.TYPE_UNKNOWN, "e")); check(rB.isEmpty(), "staleA");
        recB.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, auth)));
        check(rB.size() == 1 && AUTH_RESP.equals(rB.remove(0).optJSONObject("passkey").optString("responseJSON")), "settleB");
        passkeys.run(JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ), true, a, rA::add); var sA = manager.lastGetReceiver;
        passkeys.ownerLost(a); check(rA.size() == 1 && "cancelled".equals(rA.remove(0).optString("status")), "cancelSA");
        passkeys.run(JSON.object("operation", "create", "requestJSON", CREATE_REQ), true, b, rB::add); var cB = manager.lastCreateReceiver;
        sA.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, auth))); sA.onError(new GetCredentialException(GetCredentialException.TYPE_UNKNOWN, "e")); check(rB.isEmpty(), "staleSA");
        cB.onResult(new CreateCredentialResponse(reg)); check(rB.size() == 1 && REG_RESP.equals(rB.remove(0).optJSONObject("passkey").optString("responseJSON")), "settleCB");
    }
    final class ServicesDispatchHarness {
        final Passkeys passkeys = PasskeysChecks.this.passkeys; boolean foreground = true; final List<JSONObject> finished = new ArrayList<>();
        void finish(JSONObject o){finished.add(o);} JSONObject outcome(String s, String m){return Services.outcome(s,m);} Consumer<JSONObject> taskCallback(Consumer<JSONObject> s){return s;}
        void dispatch(JSONObject request, boolean admittedAction, Object owner) { if (false) {} // DISPATCH
            else throw new AssertionError("not dispatched"); }
    }
    void servicesDispatchAndAdmission() {
        ServicesDispatchHarness h = new ServicesDispatchHarness(); Object o = new Object(); JSONObject svc = JSON.object("passkey", JSON.object("operation", "sign-in", "requestJSON", SIGN_IN_REQ)); int b = manager.getCalls;
        h.dispatch(svc, false, o); check("cancelled".equals(h.finished.remove(0).optString("status")) && manager.getCalls == b, "unadmitted");
        h.foreground = false; h.dispatch(svc, true, o); check("cancelled".equals(h.finished.remove(0).optString("status")) && manager.getCalls == b, "bg");
        h.foreground = true; h.dispatch(JSON.object("passkey", "bad"), true, o); check("failed".equals(h.finished.remove(0).optString("status")) && manager.getCalls == b, "bad");
        h.dispatch(svc, true, o); check(manager.getCalls == b + 1, "called");
        manager.lastGetReceiver.onResult(new GetCredentialResponse(new Credential(Passkeys.TYPE_PUBLIC_KEY_CREDENTIAL, bundle(Passkeys.BUNDLE_KEY_AUTHENTICATION_RESPONSE_JSON, AUTH_RESP))));
        check("completed".equals(h.finished.remove(0).optString("status")), "settled");
    }
    static class HelloHarness extends Activity {
        String mode; int attempts; JSONObject lastHello; final Services services = new Services(new Passkeys(this, Runnable::run, passkeyRPIDs()));
        // DEFAULT_RP
        // APPLY_SUPPORT
        JSONObject sendHello(Map<String, String> caps, Map<String, List<String>> operations) throws Exception { // SEND_HELLO
            return reply; }
        JSONObject command(JSONObject req) throws Exception {
            attempts++; lastHello = req.getJSONObject("hello"); JSONObject caps = lastHello.getJSONObject("capabilities");
            if ("reject-passkeys".equals(mode) && caps.has(Passkeys.CAPABILITY)) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"passkeys/v1\""));
            if ("reject-lifecycle".equals(mode) && caps.has("lifecycle/v1")) return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
            if ("reject-operations".equals(mode) && lastHello.has("operations")) throw new Exception("nativeui: invalid command");
            return JSON.object("connection", "conn-1");
        }
        // CONNECT
    }
    static HelloHarness optInHello() { return new HelloHarness() { @Override protected List<String> passkeyRPIDs() { return List.of("example.com"); } }; }
    void helloOptInGating() throws Exception {
        assertPasskeysHello("default", new HelloHarness(), manager, false); assertPasskeysHello("opt-in", optInHello(), manager, true); assertPasskeysHello("absent", optInHello(), null, false);
        check(manager.createCalls == 0 && manager.getCalls == 0, "no prompt");
    }
    static void assertPasskeysHello(String sc, HelloHarness h, CredentialManager svc, boolean avail) throws Exception {
        h.service = svc; Map<String, String> caps = new LinkedHashMap<>(); caps.put(Passkeys.CAPABILITY, avail ? "unavailable" : "available"); caps.put("example.extension/v1", "available");
        Map<String, List<String>> ops = new LinkedHashMap<>(); ops.put(Passkeys.CAPABILITY, List.of("ext")); ops.put("example.extension/v1", List.of("inspect"));
        h.sendHello(caps, ops); JSONObject ac = h.lastHello.getJSONObject("capabilities"), ao = h.lastHello.getJSONObject("operations");
        check((avail ? "available" : "unavailable").equals(ac.optString(Passkeys.CAPABILITY)), sc + " cap");
        check(avail ? ao.optJSONArray(Passkeys.CAPABILITY).items.equals(List.of("create", "sign-in")) : !ao.has(Passkeys.CAPABILITY), sc + " ops");
        check("available".equals(ac.optString("example.extension/v1")) && ao.optJSONArray("example.extension/v1").items.equals(List.of("inspect")), sc + " ext");
    }
    void legacyHelloFallback() throws Exception {
        for (String md : new String[]{"reject-passkeys", "reject-lifecycle", "reject-operations"}) {
            HelloHarness h = optInHello(); h.service = manager; h.mode = md;
            Map<String, String> caps = new LinkedHashMap<>(); caps.put("lifecycle/v1", "available"); caps.put(StatusBar.CAPABILITY, "available");
            Map<String, List<String>> ops = new LinkedHashMap<>(); ops.put("deviceinfo/v1", List.of("info", "battery", "locale"));
            check("conn-1".equals(h.sendHello(caps, ops).optString("connection")) && h.attempts == 2 && !h.lastHello.getJSONObject("capabilities").has(Passkeys.CAPABILITY)
                && (!h.lastHello.has("operations") || !h.lastHello.getJSONObject("operations").has(Passkeys.CAPABILITY)), md);
        }
    }
}`

func readBillingTestFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestReadPlayBillingConfig(t *testing.T) {
	t.Parallel()
	encodeKey := func(k any) string {
		der, err := x509.MarshalPKIXPublicKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(der)
	}
	rsaKey := func(bits uint) *rsa.PublicKey {
		m := new(big.Int).Lsh(big.NewInt(1), bits-1)
		m.SetBit(m, 0, 1)
		return &rsa.PublicKey{N: m, E: 65537}
	}
	key, products, consumables, subs := encodeKey(rsaKey(2048)), []string{"demo.unlock", "demo.extra_1"}, []string{"demo.coins", "demo.pack_5"}, []string{"demo.monthly", "demo.annual"}
	excess := make([]string, iap.MaxProductIDs+1)
	for i := range excess {
		excess[i] = fmt.Sprintf("demo.item_%d", i)
	}
	for _, tc := range []struct {
		name, key, padding, wantError        string
		products, consumables, subscriptions []string
	}{
		{"valid non-consumables", key, "", "", products, nil, nil},
		{"valid consumables", key, "", "", nil, consumables, nil},
		{"valid subscriptions", key, "", "", nil, nil, subs},
		{"valid mixed catalog", key, "", "", products, consumables, subs},
		{"quote", key, "", "invalid or duplicate", []string{`demo."unlock`}, nil, nil},
		{"backslash", key, "", "invalid or duplicate", []string{`demo.\unlock`}, nil, nil},
		{"uppercase", key, "", "invalid or duplicate", []string{"demo.Unlock"}, nil, nil},
		{"duplicate", key, "", "invalid or duplicate", []string{"demo.unlock", "demo.unlock"}, nil, nil},
		{"duplicate across nonConsumables and subscriptions", key, "", "invalid or duplicate", []string{"demo.unlock"}, nil, []string{"demo.unlock"}},
		{"duplicate across nonConsumables and consumables", key, "", "invalid or duplicate", []string{"demo.unlock"}, []string{"demo.unlock"}, nil},
		{"duplicate across consumables and subscriptions", key, "", "invalid or duplicate", nil, []string{"demo.monthly"}, []string{"demo.monthly"}},
		{"invalid consumable id", key, "", "invalid or duplicate", nil, []string{"Demo.Coins"}, nil},
		{"invalid subscription id", key, "", "invalid or duplicate", nil, nil, []string{"Demo.Monthly"}},
		{"empty catalog", key, "", "must contain", nil, nil, nil},
		{"too many products", key, "", "must contain", excess, nil, nil},
		{"too many combined products", key, "", "must contain", excess[:40], excess[40:70], excess[70:]},
		{"non RSA key", encodeKey(make(ed25519.PublicKey, ed25519.PublicKeySize)), "", "2048-bit RSA", products, nil, nil},
		{"short RSA key", encodeKey(rsaKey(1024)), "", "2048-bit RSA", products, nil, nil},
		{"invalid Base64", "invalid base64", "", "Base64", products, nil, nil},
		{"oversized file", key, strings.Repeat(" ", 16<<10), "at most 16 KiB", products, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "catalog.json")
			if err := os.WriteFile(file, append(mustMarshalJSON(t, playBillingConfig{LicenseKey: tc.key, Products: tc.products, Consumables: tc.consumables, Subscriptions: tc.subscriptions}), tc.padding...), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := readPlayBillingConfig(file)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) {
					t.Fatalf("err = %v, want %s", err, tc.wantError)
				}
			} else if err != nil || cfg.LicenseKey != key || !slices.Equal(cfg.Products, tc.products) || !slices.Equal(cfg.Consumables, tc.consumables) || !slices.Equal(cfg.Subscriptions, tc.subscriptions) {
				t.Fatalf("valid config failed: %v", err)
			}
		})
	}
}

func TestAndroidPlayBillingFakeClient(t *testing.T) {
	t.Parallel()
	src := filepath.Join("..", "..", "render", "android", "billing")
	runAndroidJavac(t, map[string]string{
		"dev/gofastr/nativeui/PlayPurchaseFlow.java":     readBillingTestFile(t, filepath.Join(src, "PlayPurchaseFlow.java")),
		"dev/gofastr/nativeui/PlayPurchaseVerifier.java": readBillingTestFile(t, filepath.Join(src, "PlayPurchaseVerifier.java")),
		"dev/gofastr/nativeui/PlayPurchaseFlowTest.java": readTestdata(t, "PlayPurchaseFlowTest.java"),
	}, "dev.gofastr.nativeui.PlayPurchaseFlowTest")
}

func TestAndroidPlayBillingPurchaseGuards(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("..", "..", "render", "android", "billing")
	adapter := readBillingTestFile(t, filepath.Join(dir, "PlayBilling.java"))
	guards := androidJavaSection(t, adapter, "public void perform(", "@Override public void close()") +
		androidJavaSection(t, adapter, "private boolean configured(", "private static JSONObject wire(") +
		androidJavaSection(t, adapter, "private List<Owned> purchases(", "private static Code response(")
	fixture := strings.Replace(readTestdata(t, "PlayBillingGuards.java"), "// Adapter guards", strings.ReplaceAll(guards, "@Override ", ""), 1)
	verifier := readBillingTestFile(t, filepath.Join(dir, "PlayPurchaseVerifier.java"))
	_, vBody, ok := strings.Cut(verifier, "final class PlayPurchaseVerifier")
	if !ok {
		t.Fatal("missing PlayPurchaseVerifier")
	}
	runAndroidJavaFixture(t, "PlayBillingGuards", fixture+"\nfinal class PlayPurchaseVerifier"+vBody)
}

func TestAndroidPlayBillingOptIn(t *testing.T) {
	t.Parallel()
	base := app{ID: "dev.test.billing", Name: "Billing test", Renderer: "native", JavaPkg: "app", JavaClass: "App", MinSDK: minSDK}.forAndroid(36)
	build := func(a app) (string, string, []string) {
		dir := t.TempDir()
		manifest := filepath.Join(dir, "AndroidManifest.xml")
		if err := writeRendered("templates/android/AndroidManifest.xml.tmpl", manifest, a); err != nil {
			t.Fatal(err)
		}
		sources, err := prepareAndroidHost(&runner{ctx: context.Background(), out: io.Discard}, a, dir)
		if err != nil {
			t.Fatal(err)
		}
		return readBillingTestFile(t, manifest), readBillingTestFile(t, sources[0]), sources
	}
	manifest, activity, sources := build(base)
	if strings.Contains(manifest, "com.android.vending.BILLING") || strings.Contains(activity, "PlayBilling") || len(androidLibraryInputs(base)) != 0 ||
		slices.ContainsFunc(sources, func(s string) bool { return filepath.Base(s) == "PlayBilling.java" }) ||
		slices.Contains(newReleaseReport(base, "android-emu").Features, "play-billing") {
		t.Fatal("default native build includes Play Billing")
	}
	base.PlayBillingConfig, base.PlayBillingLibs = "catalog.json", "play-libs"
	base.PlayBilling.Products, base.PlayBilling.Subscriptions, base.PlayBilling.Consumables = []string{"demo.unlock"}, []string{"demo.monthly"}, []string{"demo.coins"}
	_, activity, sources = build(base)
	assertContainsAll(t, "activity", activity, "PlayBilling.create", `java.util.Arrays.asList("demo.unlock"),`, `java.util.Arrays.asList("demo.monthly"),`, `java.util.Arrays.asList("demo.coins"));`)
	if !slices.ContainsFunc(sources, func(s string) bool { return filepath.Base(s) == "PlayBilling.java" }) || base.MinSDK != 24 ||
		!slices.Contains(newReleaseReport(base, "android-emu").Features, "play-billing") {
		t.Fatal("opt-in build did not preserve API 24, include PlayBilling.java, and report play-billing")
	}
	if validateDeviceFeatures(base, "ios-sim") == nil {
		t.Fatal("accepted Play Billing on iOS")
	}
	base.PushConfig, base.PushLibraries = "firebase.json", "push-libs"
	seen := map[string]bool{}
	for _, in := range androidLibraryInputs(base) {
		coord := in.group + ":" + in.name
		if seen[coord] || coord == "androidx.collection:collection" {
			t.Fatalf("duplicate dependency: %s", coord)
		}
		seen[coord] = true
	}
	if !seen["com.android.billingclient:billing"] || !seen["com.google.firebase:firebase-messaging"] {
		t.Fatal("combined build lost a provider")
	}
}

func TestAndroidPlayBillingDownloadRequiresLicenseAcceptance(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	out := filepath.Join(t.TempDir(), "libraries")
	if code := playBillingLibrariesCommand(context.Background(), []string{"--out", out}, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "Android SDK License") || stdout.Len() != 0 {
		t.Fatalf("unexpected license prompt: exit %d stderr %q", code, stderr.String())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("created download directory before license acceptance")
	}
}

func TestAndroidPlayBillingAdapterWithStubSDK(t *testing.T) {
	t.Parallel()
	activity := readAndroidSource(t, "GofastrActivity.java")
	admission := androidJavaSection(t, activity, "    private void applyDeferred(", "    private void apply(Frame f,") +
		androidJavaSection(t, activity, "    BooleanSupplier foregroundAction(", "    private boolean clipboardWindowFocused(")
	admitted := androidJavaSection(t, activity, "        boolean admittedAction =", `        if(response.has("files"))`)
	apply := androidJavaSection(t, activity, "                services.run(service,", "            } else if (!id.isEmpty())")
	dispatch := strings.Replace(androidJavaSection(t, readAndroidSource(t, "Services.java"), `            else if(request.has("iap")) {`, `            else if(request.has("contacts"))`), "else if", "if", 1)
	billingDir := filepath.Join("..", "..", "render", "android", "billing")

	playJSON := androidStubs("json", "util")
	playJSON["org/json/JSONArray.java"] = strings.Replace(playJSON["org/json/JSONArray.java"], "public JSONArray(String json)", "public static JSONArray fromJSON(String json)", 1)
	playJSON["org/json/JSONArray.java"] = strings.Replace(playJSON["org/json/JSONArray.java"], "return new JSONArray(raw);", "return fromJSON(raw);", 1)
	playJSON["org/json/JSONArray.java"] = strings.Replace(playJSON["org/json/JSONArray.java"], "items.addAll(((JSONArray) parsed).items);", "return (JSONArray) parsed;", 1)
	classes := compileAndroidJavac(t, androidFiles(
		playJSON,
		androidRenderSources(t, "IAP.java", "JSON.java"),
		map[string]string{
			"dev/gofastr/nativeui/PlayPurchaseVerifier.java":   readBillingTestFile(t, filepath.Join(billingDir, "PlayPurchaseVerifier.java")),
			"dev/gofastr/nativeui/PlayPurchaseFlow.java":       readBillingTestFile(t, filepath.Join(billingDir, "PlayPurchaseFlow.java")),
			"dev/gofastr/nativeui/PlayBilling.java":            readBillingTestFile(t, filepath.Join(billingDir, "PlayBilling.java")),
			"dev/gofastr/nativeui/PlayBillingAdapterTest.java": readTestdata(t, "PlayBillingAdapterTest.java"),
			"android/content/Intent.java":                      `package android.content; public class Intent { public Intent(String a) {} public Intent setPackage(String p) { return this; } }`,
			"dev/gofastr/nativeui/Services.java": `package dev.gofastr.nativeui;
import java.util.List; import java.util.function.*; import org.json.JSONObject;
final class Services {
    final GofastrActivity host; final IAP iap; Consumer<JSONObject> reply;
    Services(GofastrActivity h, IAP i) { host = h; iap = i; }
    List<String> iapOperations() { return iap.operations(); } void finish(JSONObject r) { reply.accept(r); }
    Consumer<JSONObject> taskCallback(Consumer<JSONObject> cb) { return cb; }
    void run(JSONObject request, boolean admittedAction, Object owner, KeepAwake.Scope scope, BooleanSupplier clipboardOwner, long orientationLease, long actionGeneration, Consumer<JSONObject> cb) { reply = cb; ` + dispatch + ` }
    static JSONObject outcome(String s, String m) { return JSON.object("status", s, "message", m); }
}`,
			"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import android.content.Intent; import org.json.JSONObject; import java.util.*; import java.util.function.BooleanSupplier;
final class KeepAwake { static final class Scope {} } final class WindowBrightness { static final long INELIGIBLE = -1; } final class ScreenOrientation { static final long INELIGIBLE = -1; }
public class GofastrActivity {
    static final class Frame { String instance = "screen"; boolean retired; JSONObject deferredResponse, deferredReply; }
    Frame current = new Frame(); long foregroundGeneration; boolean foreground = true, destroyed, navigationPending; Services services; final List<JSONObject> replies = new ArrayList<>();
    boolean isFinishing() { return false; } void settleService(Frame f, String id, JSONObject r, Long l) { replies.add(r); }
    void pause() { foreground = false; foregroundGeneration++; } void resume() { foreground = true; }
    void purchase(String id) { apply(current, purchaseResponse(id), new JSONObject(), foregroundGeneration, -1, false, null, null, -1, false); }
    void deferredPurchase(String id) { current.deferredResponse = purchaseResponse(id); current.deferredReply = new JSONObject(); applyDeferred(current); }
    private JSONObject purchaseResponse(String id) { return JSON.object("service", JSON.object("iap", JSON.object("operation", "purchase", "productId", id))); }
` + admission + `
    private void apply(Frame f, JSONObject response, JSONObject reply, long actionGeneration, long generation, boolean brightnessResult, KeepAwake.Scope scope, BooleanSupplier clipboardOwner, long orientationLease, boolean orientationReceipt) {
        JSONObject service = response.optJSONObject("service"); Long lease = null; ` + admitted + apply + ` }
    public static final class MainHandler {
        private final List<Runnable> delayed = new ArrayList<>();
        public void post(Runnable r){r.run();}
        public void postDelayed(Runnable r, long m){ if (m < 1_000) delayed.add(r); }
        public void removeCallbacks(Runnable r){ delayed.remove(r); }
        public void drainDelayed(){ while (!delayed.isEmpty()) delayed.remove(0).run(); }
    }
    public static final class PackageManager { public Object resolveService(Intent i, int f){return new Object();} }
    public final MainHandler main = new MainHandler(); private final String pkg;
    public GofastrActivity(String p) { pkg = p; } public String getPackageName() { return pkg; } public PackageManager getPackageManager() { return new PackageManager(); }
}`,
			"com/android/billingclient/api/BillingResult.java":                       `package com.android.billingclient.api; public class BillingResult { private final int c; public BillingResult(int c){this.c=c;} public int getResponseCode(){return c;} }`,
			"com/android/billingclient/api/BillingClientStateListener.java":          `package com.android.billingclient.api; public interface BillingClientStateListener { void onBillingSetupFinished(BillingResult r); void onBillingServiceDisconnected(); }`,
			"com/android/billingclient/api/PurchasesUpdatedListener.java":            `package com.android.billingclient.api; import java.util.List; public interface PurchasesUpdatedListener { void onPurchasesUpdated(BillingResult r, List<Purchase> p); }`,
			"com/android/billingclient/api/PendingPurchasesParams.java":              `package com.android.billingclient.api; public class PendingPurchasesParams { public static Builder newBuilder(){return new Builder();} public static class Builder { public Builder enableOneTimeProducts(){return this;} public PendingPurchasesParams build(){return new PendingPurchasesParams();} } }`,
			"com/android/billingclient/api/QueryProductDetailsResult.java":           `package com.android.billingclient.api; import java.util.List; public class QueryProductDetailsResult { private final List<ProductDetails> l; public QueryProductDetailsResult(List<ProductDetails> l){this.l=l;} public List<ProductDetails> getProductDetailsList(){return l;} }`,
			"com/android/billingclient/api/ProductDetailsResponseListener.java":      `package com.android.billingclient.api; public interface ProductDetailsResponseListener { void onProductDetailsResponse(BillingResult r, QueryProductDetailsResult d); }`,
			"com/android/billingclient/api/QueryPurchasesParams.java":                `package com.android.billingclient.api; public class QueryPurchasesParams { public final String type; QueryPurchasesParams(String t){type=t;} public static Builder newBuilder(){return new Builder();} public static class Builder { private String t; public Builder setProductType(String v){t=v;return this;} public QueryPurchasesParams build(){return new QueryPurchasesParams(t);} } }`,
			"com/android/billingclient/api/PurchasesResponseListener.java":           `package com.android.billingclient.api; import java.util.List; public interface PurchasesResponseListener { void onQueryPurchasesResponse(BillingResult r, List<Purchase> p); }`,
			"com/android/billingclient/api/AcknowledgePurchaseParams.java":           `package com.android.billingclient.api; public class AcknowledgePurchaseParams { public final String token; AcknowledgePurchaseParams(String t){token=t;} public static Builder newBuilder(){return new Builder();} public static class Builder { private String t; public Builder setPurchaseToken(String v){t=v;return this;} public AcknowledgePurchaseParams build(){return new AcknowledgePurchaseParams(t);} } }`,
			"com/android/billingclient/api/AcknowledgePurchaseResponseListener.java": `package com.android.billingclient.api; public interface AcknowledgePurchaseResponseListener { void onAcknowledgePurchaseResponse(BillingResult r); }`,
			"com/android/billingclient/api/ConsumeParams.java":                       `package com.android.billingclient.api; public class ConsumeParams { public final String token; ConsumeParams(String t){token=t;} public static Builder newBuilder(){return new Builder();} public static class Builder { private String t; public Builder setPurchaseToken(String v){t=v;return this;} public ConsumeParams build(){return new ConsumeParams(t);} } }`,
			"com/android/billingclient/api/ConsumeResponseListener.java":             `package com.android.billingclient.api; public interface ConsumeResponseListener { void onConsumeResponse(BillingResult r, String purchaseToken); }`,
			"com/android/billingclient/api/QueryProductDetailsParams.java": `package com.android.billingclient.api;
import java.util.*;
public class QueryProductDetailsParams {
    public final List<Product> products; QueryProductDetailsParams(List<Product> p){products=p;} public static Builder newBuilder(){return new Builder();}
    public static class Builder {
        private List<Product> list = Collections.emptyList();
        public Builder setProductList(List<Product> l) { Set<String> t = new HashSet<>(); for (Product p : l) t.add(p.type); if (t.size() > 1) throw new IllegalArgumentException("mixed"); list = l; return this; }
        public QueryProductDetailsParams build() { return new QueryProductDetailsParams(list); }
    }
    public static class Product {
        public final String id, type; Product(String i, String t){id=i;type=t;} public static Builder newBuilder(){return new Builder();}
        public static class Builder { private String i, t; public Builder setProductId(String v){i=v;return this;} public Builder setProductType(String v){t=v;return this;} public Product build(){return new Product(i,t);} }
    }
}`,
			"com/android/billingclient/api/ProductDetails.java": `package com.android.billingclient.api;
import java.util.List;
public class ProductDetails {
    private final String pkg, type, id, name, desc; private final List<OneTimePurchaseOfferDetails> one; private final List<SubscriptionOfferDetails> sub;
    public ProductDetails(String p, String t, String i, String n, String d, List<OneTimePurchaseOfferDetails> o, List<SubscriptionOfferDetails> s){pkg=p;type=t;id=i;name=n;desc=d;one=o;sub=s;}
    public String getPackageName(){return pkg;} public String getProductType(){return type;} public String getProductId(){return id;} public String getName(){return name;} public String getDescription(){return desc;}
    public List<OneTimePurchaseOfferDetails> getOneTimePurchaseOfferDetailsList(){return one;}
    public OneTimePurchaseOfferDetails getOneTimePurchaseOfferDetails(){return one==null||one.isEmpty()?null:one.get(0);}
    public List<SubscriptionOfferDetails> getSubscriptionOfferDetails(){return sub;}
    public static class OneTimePurchaseOfferDetails { private final String p, ot, oi; private final Object r, pr; public OneTimePurchaseOfferDetails(String p, String ot, String oi, Object r, Object pr){this.p=p;this.ot=ot;this.oi=oi;this.r=r;this.pr=pr;} public String getFormattedPrice(){return p;} public String getOfferToken(){return ot;} public String getOfferId(){return oi;} public Object getRentalDetails(){return r;} public Object getPreorderDetails(){return pr;} }
    public static class InstallmentPlanDetails {}
    public static class RecurrenceMode { public static final int INFINITE_RECURRING=1, FINITE_RECURRING=2, NON_RECURRING=3; }
    public static class PricingPhase { private final int m; private final String p; public PricingPhase(int m, String p){this.m=m;this.p=p;} public int getRecurrenceMode(){return m;} public String getFormattedPrice(){return p;} }
    public static class PricingPhases { private final List<PricingPhase> l; public PricingPhases(List<PricingPhase> l){this.l=l;} public List<PricingPhase> getPricingPhaseList(){return l;} }
    public static class SubscriptionOfferDetails { private final String bp, oi, ot; private final InstallmentPlanDetails ins; private final PricingPhases ph; public SubscriptionOfferDetails(String bp, String oi, String ot, InstallmentPlanDetails ins, PricingPhases ph){this.bp=bp;this.oi=oi;this.ot=ot;this.ins=ins;this.ph=ph;} public String getBasePlanId(){return bp;} public String getOfferId(){return oi;} public String getOfferToken(){return ot;} public InstallmentPlanDetails getInstallmentPlanDetails(){return ins;} public PricingPhases getPricingPhases(){return ph;} }
}`,
			"com/android/billingclient/api/BillingFlowParams.java": `package com.android.billingclient.api;
import java.util.List;
public class BillingFlowParams {
    public final List<ProductDetailsParams> productDetailsParamsList; BillingFlowParams(List<ProductDetailsParams> l){productDetailsParamsList=l;} public static Builder newBuilder(){return new Builder();}
    public static class Builder { private List<ProductDetailsParams> l; public Builder setProductDetailsParamsList(List<ProductDetailsParams> v){l=v;return this;} public BillingFlowParams build(){return new BillingFlowParams(l);} }
    public static class ProductDetailsParams { public final ProductDetails productDetails; public final String offerToken; ProductDetailsParams(ProductDetails d, String t){productDetails=d;offerToken=t;} public static Builder newBuilder(){return new Builder();} public static class Builder { private ProductDetails d; private String t; public Builder setProductDetails(ProductDetails v){d=v;return this;} public Builder setOfferToken(String v){t=v;return this;} public ProductDetailsParams build(){return new ProductDetailsParams(d,t);} } }
}`,
			"com/android/billingclient/api/Purchase.java": `package com.android.billingclient.api;
import java.util.List;
public class Purchase {
    public static class PurchaseState { public static final int UNSPECIFIED_STATE=0, PURCHASED=1, PENDING=2; }
    public static class Product { private final String i; private final int q; private final Boolean a; public Product(String i, int q, Boolean a){this.i=i;this.q=q;this.a=a;} public String getProductId(){return i;} public int getQuantity(){return q;} public Boolean isAutoRenewing(){return a;} }
    private final String pkg, token, json, sig; private final int state; private final long time; private final boolean ack; private final List<Product> products;
    public Purchase(String p, String t, int st, long tm, boolean ac, String j, String sg, List<Product> pr){pkg=p;token=t;state=st;time=tm;ack=ac;json=j;sig=sg;products=pr;}
    public List<Product> getProductsList(){return products;} public String getPackageName(){return pkg;} public String getPurchaseToken(){return token;}
    public int getPurchaseState(){return state;} public long getPurchaseTime(){return time;} public boolean isAcknowledged(){return ack;} public String getOriginalJson(){return json;} public String getSignature(){return sig;}
}`,
			"com/android/billingclient/api/BillingClient.java": `package com.android.billingclient.api;
import java.util.*; import java.util.function.*;
public class BillingClient {
    public static class ProductType { public static final String INAPP="inapp", SUBS="subs"; }
    public static class BillingResponseCode { public static final int SERVICE_DISCONNECTED=-1, OK=0, USER_CANCELED=1, BILLING_UNAVAILABLE=3, FEATURE_NOT_SUPPORTED=-2, ITEM_ALREADY_OWNED=7, ITEM_NOT_OWNED=8, ERROR=6; }
    public static class Stub {
        public static List<ProductDetails> inappProducts=List.of(), subsProducts=List.of(); public static List<Purchase> inappPurchases=List.of(), subsPurchases=List.of();
        public static int inappQueryCode, subsQueryCode, subsDetailsCode, consumeCode, connectCount, launchCount, endCount, autoReconnectCount;
        public static boolean disconnectOnceOnConnect;
        public static List<String> queriedProductTypes=new ArrayList<>(), queriedOwnershipTypes=new ArrayList<>(), ackTokens=new ArrayList<>(), consumedTokens=new ArrayList<>();
        public static BiFunction<BillingClient, BillingFlowParams, BillingResult> onLaunch; public static Consumer<Runnable> detailsCallback=Runnable::run;
        public static void reset() { inappProducts=subsProducts=List.of(); inappPurchases=subsPurchases=List.of(); inappQueryCode=subsQueryCode=subsDetailsCode=consumeCode=connectCount=launchCount=endCount=autoReconnectCount=0; disconnectOnceOnConnect=false; queriedProductTypes=new ArrayList<>(); queriedOwnershipTypes=new ArrayList<>(); ackTokens=new ArrayList<>(); consumedTokens=new ArrayList<>(); onLaunch=null; detailsCallback=Runnable::run; }
    }
    public final PurchasesUpdatedListener listener; BillingClient(PurchasesUpdatedListener l){listener=l;} public static Builder newBuilder(Object c){return new Builder();}
    public static class Builder { private PurchasesUpdatedListener l; public Builder setListener(PurchasesUpdatedListener v){l=v;return this;} public Builder enablePendingPurchases(PendingPurchasesParams p){return this;} public Builder enableAutoServiceReconnection(){Stub.autoReconnectCount++; return this;} public BillingClient build(){return new BillingClient(l);} }
    public void startConnection(BillingClientStateListener l){Stub.connectCount++; if (Stub.disconnectOnceOnConnect) { Stub.disconnectOnceOnConnect = false; l.onBillingServiceDisconnected(); return; } l.onBillingSetupFinished(new BillingResult(BillingResponseCode.OK));}
    public void queryProductDetailsAsync(QueryProductDetailsParams p, ProductDetailsResponseListener l) {
        String type = p.products.get(0).type; Stub.queriedProductTypes.add(type); Set<String> w = new HashSet<>(); for (var pr : p.products) w.add(pr.id);
        List<ProductDetails> m = new ArrayList<>(); for (var d : (ProductType.INAPP.equals(type) ? Stub.inappProducts : Stub.subsProducts)) if (w.contains(d.getProductId())) m.add(d);
        int code = ProductType.INAPP.equals(type) ? BillingResponseCode.OK : Stub.subsDetailsCode; Stub.detailsCallback.accept(() -> l.onProductDetailsResponse(new BillingResult(code), new QueryProductDetailsResult(m)));
    }
    public BillingResult launchBillingFlow(Object a, BillingFlowParams p){Stub.launchCount++; return Stub.onLaunch!=null ? Stub.onLaunch.apply(this, p) : new BillingResult(BillingResponseCode.ERROR);}
    public void queryPurchasesAsync(QueryPurchasesParams p, PurchasesResponseListener l){Stub.queriedOwnershipTypes.add(p.type); boolean in=ProductType.INAPP.equals(p.type); int c=in?Stub.inappQueryCode:Stub.subsQueryCode; l.onQueryPurchasesResponse(new BillingResult(c), c==BillingResponseCode.OK?(in?Stub.inappPurchases:Stub.subsPurchases):List.of());}
    public void acknowledgePurchase(AcknowledgePurchaseParams p, AcknowledgePurchaseResponseListener l){Stub.ackTokens.add(p.token); l.onAcknowledgePurchaseResponse(new BillingResult(BillingResponseCode.OK));}
    public void consumeAsync(ConsumeParams p, ConsumeResponseListener l){Stub.consumedTokens.add(p.token); l.onConsumeResponse(new BillingResult(Stub.consumeCode), p.token);}
    public void endConnection(){Stub.endCount++;}
}`,
		},
	))
	var wire bytes.Buffer
	for _, sc := range []string{"expired", "legacy", "consumables", "mixed"} {
		t.Run(sc, func(t *testing.T) {
			wire.Write(runAndroidJavaClass(t, classes, "dev.gofastr.nativeui.PlayBillingAdapterTest", sc))
		})
	}
	if t.Failed() {
		return
	}
	output := wire.String()
	assertNotContainsAny(t, "PlayBilling wire", output, "secret-inapp-token-value", "secret-coins-token-value", "secret-sub-token-value")
	observed := map[string]nativeui.ServiceResult{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "WIRE|") {
			continue
		}
		parts := strings.SplitN(strings.TrimSpace(line), "|", 3)
		var res nativeui.ServiceResult
		if err := json.Unmarshal([]byte(parts[2]), &res); err != nil {
			t.Fatalf("%s: unmarshal: %v", parts[1], err)
		}
		observed[parts[1]] = res
	}
	checkWire := func(tag string, req iap.Request, wantStatus nativeui.EffectStatus, inspect func(nativeui.ServiceResult)) {
		t.Helper()
		res, ok := observed[tag]
		if !ok || res.Status != wantStatus {
			t.Fatalf("%s: ok=%v status=%q want=%q", tag, ok, res.Status, wantStatus)
		}
		if wantStatus == nativeui.EffectCompleted {
			if res.IAP == nil {
				t.Fatalf("%s: missing IAP", tag)
			}
			if err := req.Accept(*res.IAP); err != nil {
				t.Fatalf("%s: Accept: %v", tag, err)
			}
		} else if res.IAP != nil {
			t.Fatalf("%s: non-completed carried IAP", tag)
		}
		if inspect != nil {
			inspect(res)
		}
	}
	checkWire("products", iap.Request{Operation: iap.Products, ProductIDs: []string{"demo.unlock", "demo.coins", "demo.monthly", "demo.broken", "demo.annual", "demo.unlisted"}}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Products) != 3 || r.IAP.Products[0].ID != "demo.unlock" || r.IAP.Products[0].Type != iap.NonConsumable || r.IAP.Products[0].DisplayPrice != "$2.99" ||
			r.IAP.Products[1].ID != "demo.coins" || r.IAP.Products[1].Type != iap.Consumable || r.IAP.Products[1].DisplayPrice != "$0.99" ||
			r.IAP.Products[2].ID != "demo.monthly" || r.IAP.Products[2].Type != iap.AutoRenewable || r.IAP.Products[2].DisplayPrice != "$4.99" {
			t.Fatalf("products: %+v", r.IAP.Products)
		}
	})
	checkWire("products_reconnected", iap.Request{Operation: iap.Products, ProductIDs: []string{"demo.unlock"}}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Products) != 1 || r.IAP.Products[0].ID != "demo.unlock" {
			t.Fatalf("products_reconnected: %+v", r.IAP.Products)
		}
	})
	checkWire("purchase_sub", iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if r.IAP.PurchaseState != iap.Purchased || r.IAP.Transaction == nil || r.IAP.Transaction.Type != iap.AutoRenewable {
			t.Fatalf("purchase_sub: %+v", r.IAP)
		}
	})
	checkWire("purchase_sub_pending", iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if r.IAP.PurchaseState != iap.Pending || r.IAP.Transaction != nil {
			t.Fatalf("pending: %+v", r.IAP)
		}
	})
	checkWire("purchase_sub_cancelled", iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}, nativeui.EffectCancelled, nil)
	checkWire("entitlements", iap.Request{Operation: iap.Entitlements}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Transactions) != 2 || r.IAP.Transactions[0].Type != iap.NonConsumable || r.IAP.Transactions[1].Type != iap.AutoRenewable {
			t.Fatalf("entitlements: %+v", r.IAP.Transactions)
		}
	})
	checkWire("updates_mixed", iap.Request{Operation: iap.Updates}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Transactions) != 2 || r.IAP.Transactions[0].Type != iap.Consumable || r.IAP.Transactions[1].Type != iap.AutoRenewable {
			t.Fatalf("updates_mixed: %+v", r.IAP.Transactions)
		}
	})
	checkWire("consumables_only_entitlements", iap.Request{Operation: iap.Entitlements}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Transactions) != 0 {
			t.Fatalf("consumables_only_entitlements: %+v", r.IAP.Transactions)
		}
	})
	checkWire("consumable_purchase", iap.Request{Operation: iap.Purchase, ProductID: "demo.coins"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if r.IAP.PurchaseState != iap.Purchased || r.IAP.Transaction == nil || r.IAP.Transaction.Type != iap.Consumable {
			t.Fatalf("consumable_purchase: %+v", r.IAP)
		}
	})
	coinsTxID := observed["consumable_purchase"].IAP.Transaction.ID
	checkWire("consumable_updates_before", iap.Request{Operation: iap.Updates}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Transactions) != 1 || r.IAP.Transactions[0].ID != coinsTxID || r.IAP.Transactions[0].Type != iap.Consumable {
			t.Fatalf("consumable_updates_before: %+v", r.IAP.Transactions)
		}
	})
	checkWire("consumable_finish", iap.Request{Operation: iap.Finish, TransactionID: coinsTxID}, nativeui.EffectCompleted, nil)
	checkWire("consumable_finish_idempotent", iap.Request{Operation: iap.Finish, TransactionID: coinsTxID}, nativeui.EffectCompleted, nil)
	checkWire("consumable_updates_after", iap.Request{Operation: iap.Updates}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Transactions) != 0 {
			t.Fatalf("consumable_updates_after: %+v", r.IAP.Transactions)
		}
	})
	checkWire("consumable_repurchase", iap.Request{Operation: iap.Purchase, ProductID: "demo.coins"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if r.IAP.PurchaseState != iap.Purchased || r.IAP.Transaction == nil || r.IAP.Transaction.Type != iap.Consumable || r.IAP.Transaction.ID == coinsTxID {
			t.Fatalf("consumable_repurchase: %+v", r.IAP)
		}
	})
	coinsTxID2 := observed["consumable_repurchase"].IAP.Transaction.ID
	checkWire("consumable_finish_not_owned", iap.Request{Operation: iap.Finish, TransactionID: coinsTxID2}, nativeui.EffectCompleted, nil)
	checkWire("sub_status_renewing", iap.Request{Operation: iap.SubscriptionStatus, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Subscriptions) != 1 || r.IAP.Subscriptions[0].State != iap.Subscribed || !r.IAP.Subscriptions[0].AutoRenews {
			t.Fatalf("renewing: %+v", r.IAP.Subscriptions)
		}
	})
	checkWire("sub_status_nonrenewing", iap.Request{Operation: iap.SubscriptionStatus, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Subscriptions) != 1 || r.IAP.Subscriptions[0].State != iap.Subscribed || r.IAP.Subscriptions[0].AutoRenews {
			t.Fatalf("nonrenewing: %+v", r.IAP.Subscriptions)
		}
	})
	for tag, pid := range map[string]string{"sub_status_pending": "demo.monthly", "sub_status_unowned": "demo.annual", "sub_status_unknown": "demo.unlisted"} {
		checkWire(tag, iap.Request{Operation: iap.SubscriptionStatus, ProductID: pid}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
			if len(r.IAP.Subscriptions) != 0 {
				t.Fatalf("%s: expected empty", tag)
			}
		})
	}
	subTxID := observed["purchase_sub"].IAP.Transaction.ID
	checkWire("finish_sub", iap.Request{Operation: iap.Finish, TransactionID: subTxID}, nativeui.EffectCompleted, nil)
	checkWire("finish_sub_idempotent", iap.Request{Operation: iap.Finish, TransactionID: subTxID}, nativeui.EffectCompleted, nil)
	checkWire("entitlements_inapp_failed", iap.Request{Operation: iap.Entitlements}, nativeui.EffectFailed, nil)
	checkWire("entitlements_subs_failed", iap.Request{Operation: iap.Entitlements}, nativeui.EffectFailed, nil)
	checkWire("purchase_unadmitted", iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}, nativeui.EffectCancelled, nil)
	checkWire("products_subs_failed", iap.Request{Operation: iap.Products, ProductIDs: []string{"demo.unlock", "demo.monthly"}}, nativeui.EffectFailed, nil)
	for _, tag := range []string{"products_inapp_only", "legacy_products"} {
		checkWire(tag, iap.Request{Operation: iap.Products, ProductIDs: []string{"demo.unlock"}}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
			if len(r.IAP.Products) != 1 || r.IAP.Products[0].ID != "demo.unlock" || r.IAP.Products[0].Type != iap.NonConsumable {
				t.Fatalf("%s: %+v", tag, r.IAP.Products)
			}
		})
	}
	checkWire("legacy_purchase", iap.Request{Operation: iap.Purchase, ProductID: "demo.unlock"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if r.IAP.PurchaseState != iap.Purchased || r.IAP.Transaction == nil || r.IAP.Transaction.Type != iap.NonConsumable {
			t.Fatalf("legacy_purchase: %+v", r.IAP)
		}
	})
	legTxID := observed["legacy_purchase"].IAP.Transaction.ID
	checkWire("legacy_entitlements", iap.Request{Operation: iap.Entitlements}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Transactions) != 1 || r.IAP.Transactions[0].ID != legTxID {
			t.Fatalf("legacy_entitlements: %+v", r.IAP.Transactions)
		}
	})
	checkWire("legacy_finish", iap.Request{Operation: iap.Finish, TransactionID: legTxID}, nativeui.EffectCompleted, nil)
	checkWire("legacy_sub_status", iap.Request{Operation: iap.SubscriptionStatus, ProductID: "demo.unlock"}, nativeui.EffectCompleted, func(r nativeui.ServiceResult) {
		if len(r.IAP.Subscriptions) != 0 {
			t.Fatalf("legacy_sub_status: %+v", r.IAP.Subscriptions)
		}
	})
}

func TestAndroidReminderManifest(t *testing.T) {
	assertNotContainsAny(t, "reminder manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", nativeApp(t).forAndroid(34))), "SCHEDULE_EXACT_ALARM", "USE_EXACT_ALARM")
}

func TestAndroidReminderProvider(t *testing.T) {
	t.Parallel()
	receiver, services := readAndroidSource(t, "ReminderReceiver.java"), readAndroidSource(t, "Services.java")
	_, receiverBody, found := strings.Cut(receiver, "public final class ReminderReceiver")
	if !found {
		t.Fatal("missing Android reminder receiver")
	}
	source := strings.NewReplacer(
		"    // Receiver", "    static final class ReminderReceiver"+receiverBody,
		"    // Service", androidJavaSection(t, services, "    private void notification(", "    private void push("),
		"        // Permission result", androidJavaSection(t, services, "        if((code!=CAMERA", "\n    }"),
	).Replace(readTestdata(t, "ReminderProviderFixture.java"))
	runAndroidJavaFixture(t, "ReminderProviderFixture", source)
}

func TestAndroidNotificationActionIntentDelivery(t *testing.T) {
	t.Parallel()
	activity, receiver := readAndroidSource(t, "GofastrActivity.java"), readAndroidSource(t, "ReminderReceiver.java")
	onCreatePending := androidJavaSection(t, activity, "        pendingRoute = launchRoute(state)", "\n        lifecycle.execute")
	onNewIntent := androidJavaSection(t, activity, "    @Override protected void onNewIntent(Intent intent) {", "    private void captureIncomingShare(")
	routeFrom := androidJavaSection(t, activity, "    private void flushNotificationReplies() {", "    @Override protected void onDestroy()")
	_, receiverBody, found := strings.Cut(receiver, "public final class ReminderReceiver")
	if !found {
		t.Fatal("missing Android reminder receiver")
	}
	runAndroidJavaFixture(t, "NotificationActionActivityChecks", `import java.io.*; import java.net.URI; import java.nio.charset.StandardCharsets; import java.security.*; import java.text.SimpleDateFormat; import java.util.*;
class NotificationActionActivityChecks {
    static final String ID = "notes:one";
    static class Manifest { static class permission { static final String POST_NOTIFICATIONS = "post-notifications"; } }
    static class Build { static class VERSION { static int SDK_INT = 34; } }
    static class Log { static void w(String t, String s, Throwable e){} static void e(String t, String s, Exception e){throw new AssertionError(s,e);} }
    static class Base64 { static final int NO_WRAP=2; static byte[] decode(String s, int f){return java.util.Base64.getDecoder().decode(s);} }
    static class Bitmap { enum Config{ARGB_8888} final int w, h; Bitmap(int w,int h){this.w=w;this.h=h;} int getWidth(){return w;} int getHeight(){return h;} void recycle(){} }
    static class BitmapFactory { static class Options { boolean inJustDecodeBounds; int inSampleSize=1, outWidth, outHeight; Bitmap.Config inPreferredConfig; String outMimeType; } static Bitmap decodeByteArray(byte[] d,int o,int l,Options op){return null;} static Bitmap decodeFile(String p,Options op){return null;} }
    static class android { static class R { static class drawable { static final int ic_popup_reminder = 1; } } static class net { static class Uri extends NotificationActionActivityChecks.Uri { Uri(List<String> p, String s, String a, String f){super(p,s,a,f);} } } }
    static class BroadcastReceiver { public void onReceive(Context c, Intent i){} }
    static class Bundle { final Map<String,Integer> numbers=new HashMap<>(); final Map<String,String> strings=new HashMap<>(); int getInt(String k,int fb){return numbers.getOrDefault(k,fb);} void putInt(String k,int n){numbers.put(k,n);} CharSequence getCharSequence(String k){return getString(k);} boolean containsKey(String k){return strings.containsKey(k);} void putString(String k,String v){strings.put(k,v);} String getString(String k){return strings.get(k);} String getString(String k,String fb){return strings.getOrDefault(k,fb);} }
    static class Context {
        static final int MODE_PRIVATE=0; static final String ALARM_SERVICE="alarm", NOTIFICATION_SERVICE="notification";
        final Map<String,SharedPreferences> preferences=new HashMap<>(); final AlarmManager alarms=new AlarmManager(); NotificationManager notifications=new NotificationManager(); final Map<List<String>,PendingIntent> broadcasts=new HashMap<>();
        File getFilesDir(){return null;} Object getSystemService(String s){return ALARM_SERVICE.equals(s)?alarms:notifications;} String getPackageName(){return "dev.gofastr.notes";}
        PackageManager getPackageManager(){return new PackageManager();} SharedPreferences getSharedPreferences(String n,int m){return preferences.computeIfAbsent(n,k->new SharedPreferences());}
    }
    static class Activity extends Context { Intent currentIntent; Intent getIntent(){return currentIntent;} void setIntent(Intent i){currentIntent=i;} protected void onNewIntent(Intent i){} }
    static class PackageManager { static String launcher="dev.gofastr.notes"; Intent getLaunchIntentForPackage(String p){return new Intent("launch");} }
    static class SharedPreferences {
        boolean failNext; final Map<String,String> values=new HashMap<>(); Map<String,?> getAll(){return new HashMap<>(values);} boolean contains(String id){return values.containsKey(id);} String getString(String id,String fb){return values.getOrDefault(id,fb);} Editor edit(){return new Editor();}
        class Editor { final Map<String,String> ch=new HashMap<>(); Editor putString(String k,String t){ch.put(k,t);return this;} boolean commit(){ch.forEach((id,v)->{if(v==null)values.remove(id);else values.put(id,v);}); boolean ok=!failNext; failNext=false; return ok;} }
    }
    static class Uri {
        final List<String> path; final String scheme, authority, fragment;
        Uri(List<String> p, String s, String a, String f){path=List.copyOf(p);scheme=s;authority=a;fragment=f;}
        List<String> getPathSegments(){return path;} String getScheme(){return scheme;} String getAuthority(){return authority;} String getHost(){return authority;} String getFragment(){return fragment;} String getEncodedPath(){return "";} String getEncodedQuery(){return null;}
        static class Builder { final List<String> p=new ArrayList<>(); String s,a,f; Builder authority(String v){a=v;return this;} Builder scheme(String v){s=v;return this;} Builder appendPath(String v){p.add(v);return this;} Builder fragment(String v){f=v;return this;} Uri build(){return new android.net.Uri(p,s,a,f);} }
    }
    static class ComponentName { String getPackageName(){return PackageManager.launcher;} }
    static class Intent {
        String pkg, action; Bundle results; int flags; Uri data; final Map<String,Object> extras=new HashMap<>();
        static final String ACTION_MAIN="main", ACTION_VIEW="view", ACTION_BOOT_COMPLETED="boot", ACTION_MY_PACKAGE_REPLACED="update";
        static final int FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY=8, FLAG_ACTIVITY_NEW_TASK=1, FLAG_ACTIVITY_SINGLE_TOP=2, FLAG_ACTIVITY_CLEAR_TOP=4;
        Intent(String a){action=a;} Intent(Context c,Class<?> r){} ComponentName getComponent(){return PackageManager.launcher==null?null:new ComponentName();}
        Intent setPackage(String n){pkg=n;return this;} Intent setAction(String v){action=v;return this;} Intent setData(Uri v){data=v;return this;} Intent setFlags(int v){flags=v;return this;} int getFlags(){return flags;}
        Intent putExtra(String k,Object v){extras.put(k,v);return this;} String getAction(){return action;} boolean hasExtra(String k){return extras.containsKey(k);} android.net.Uri getData(){return (android.net.Uri)data;}
        boolean getBooleanExtra(String k,boolean fb){return (boolean)extras.getOrDefault(k,fb);} String getStringExtra(String k){return (String)extras.get(k);}
    }
    static class PendingIntent {
        static final int FLAG_IMMUTABLE=1, FLAG_UPDATE_CURRENT=2, FLAG_NO_CREATE=4, FLAG_MUTABLE=8;
        final Context context; final int requestCode, flags; final Intent intent;
        PendingIntent(Context c,int rc,Intent i,int f){context=c;requestCode=rc;intent=i;flags=f;}
        static PendingIntent getBroadcast(Context c,int rc,Intent i,int f){List<String> k=i.data.path; return (f&FLAG_NO_CREATE)!=0?c.broadcasts.get(k):c.broadcasts.computeIfAbsent(k,x->new PendingIntent(c,rc,i,f));}
        static PendingIntent getActivity(Context c,int rc,Intent i,int f){if((f&FLAG_IMMUTABLE)==0)check(i.getComponent()!=null&&c.getPackageName().equals(i.getComponent().getPackageName())&&c.getPackageName().equals(i.pkg),"implicit"); return new PendingIntent(c,rc,i,f);}
        void cancel(){context.broadcasts.remove(intent.data.path);}
    }
    static class AlarmManager { static final int RTC_WAKEUP=0; PendingIntent last; void setAndAllowWhileIdle(int t,long w,PendingIntent i){last=i;} void cancel(PendingIntent i){} }
    static class StatusBarNotification { final String tag; final int id; final Notification notification; StatusBarNotification(String t,int i,Notification n){tag=t;id=i;notification=n;} String getTag(){return tag;} int getId(){return id;} Notification getNotification(){return notification;} }
    static class NotificationManager {
        static final int IMPORTANCE_NONE=0, IMPORTANCE_DEFAULT=3; StatusBarNotification active; boolean deferRemoval; final List<String> cancelled=new ArrayList<>(); NotificationChannel channel;
        boolean areNotificationsEnabled(){return true;} NotificationChannel getNotificationChannel(String i){return null;} void createNotificationChannel(NotificationChannel c){channel=c;}
        StatusBarNotification[] getActiveNotifications(){return active==null?new StatusBarNotification[0]:new StatusBarNotification[]{active};}
        void cancel(String i,int n){cancelled.add(i+":"+n); if(!deferRemoval&&active!=null&&i.equals(active.getTag())&&n==active.getId())active=null;}
        void notify(String i,int n,Notification nt){active=new StatusBarNotification(i,n,nt);}
    }
    static class NotificationChannel { boolean showBadge; void setShowBadge(boolean e){showBadge=e;} NotificationChannel(String i,String n,int imp){} int getImportance(){return NotificationManager.IMPORTANCE_DEFAULT;} }
    static class Icon {}
    static class RemoteInput { String key, label; static Bundle getResultsFromIntent(Intent i){return i.results;} static class Builder { final RemoteInput v=new RemoteInput(); Builder(String k){v.key=k;} Builder setLabel(String l){v.label=l;return this;} RemoteInput build(){return v;} } }
    static class Notification {
        int number=-1; final Bundle extras=new Bundle(); PendingIntent tap; final List<Action> actions=new ArrayList<>();
        static class Style {} static class BigTextStyle extends Style { BigTextStyle bigText(String v){return this;} }
        static class BigPictureStyle extends Style { Bitmap picture, largeIcon; CharSequence summary, contentDescription; BigPictureStyle bigPicture(Bitmap b){picture=b;return this;} BigPictureStyle bigLargeIcon(Bitmap b){largeIcon=b;return this;} BigPictureStyle setSummaryText(CharSequence s){summary=s;return this;} BigPictureStyle setContentDescription(CharSequence d){contentDescription=d;return this;} }
        static class Action { RemoteInput input; final CharSequence title; final PendingIntent actionIntent; Action(CharSequence t,PendingIntent i){title=t;actionIntent=i;} static class Builder { final CharSequence t; final PendingIntent i; RemoteInput in; Builder(Icon ic,CharSequence t,PendingIntent i){this.t=t;this.i=i;} Builder addRemoteInput(RemoteInput v){in=v;return this;} Action build(){Action a=new Action(t,i);a.input=in;return a;} } }
        static class Builder { final Notification v=new Notification(); Builder(Context c){} Builder(Context c,String ch){} Builder setNumber(int n){v.number=n;return this;} Builder setSmallIcon(int i){return this;} Builder setContentTitle(String t){return this;} Builder setContentText(String b){return this;} Builder setStyle(Style s){return this;} Builder setAutoCancel(boolean c){return this;} Builder setContentIntent(PendingIntent t){v.tap=t;return this;} Bundle getExtras(){return v.extras;} Builder addAction(Action a){v.actions.add(a);return this;} Notification build(){return v;} }
    }
    static class JSONArray { final List<Object> items=new ArrayList<>(); JSONArray put(Object v){items.add(v);return this;} int length(){return items.size();} JSONObject optJSONObject(int i){return i>=0&&i<items.size()&&items.get(i) instanceof JSONObject?(JSONObject)items.get(i):null;} }
    static class JSONObject {
        static final List<Map<String,Object>> encoded=new ArrayList<>(); final Map<String,Object> values;
        JSONObject(){values=new HashMap<>();} JSONObject(String t){values=new HashMap<>(encoded.get(Integer.parseInt(t)));}
        JSONObject put(String k,Object v){values.put(k,v);return this;} Object remove(String k){return values.remove(k);} boolean has(String k){return values.containsKey(k);} boolean isNull(String k){return !values.containsKey(k)||values.get(k)==null;}
        Object opt(String k){return values.get(k);} JSONArray optJSONArray(String k){return values.get(k) instanceof JSONArray?(JSONArray)values.get(k):null;}
        String optString(String k){return String.valueOf(values.getOrDefault(k,""));} String getString(String k){return (String)values.get(k);} long getLong(String k){return (long)values.get(k);}
        @Override public String toString(){encoded.add(new HashMap<>(values)); return String.valueOf(encoded.size()-1);}
    }
    static class JSON { static JSONObject copy(JSONObject v){return new JSONObject(v.toString());} static JSONArray array(JSONObject o,String k){JSONArray a=o==null?null:o.optJSONArray(k); return a==null?new JSONArray():a;} static JSONObject object(Object... p){JSONObject o=new JSONObject(); for(int i=0;i<p.length;i+=2)o.put((String)p[i],p[i+1]); return o;} }
    static class QuickActions { static final String OPEN_ACTION="dev.gofastr.nativeui.OPEN_QUICK_ACTION"; static String actionRoute(Context c, Intent i){return "";} }
    static class WebLinks { static String route(String u, List<String> h){return "";} }
    static class HomeWidget { static final String ACTION_ID_EXTRA="gofastr.widget.actionId", OPEN_ACTION="dev.gofastr.nativeui.OPEN_WIDGET_ACTION"; static String actionRoute(Activity h, Intent i){throw new AssertionError("widget");} }
    static final class ReminderReceiver`+receiverBody+`
    static final class HarnessActivity extends Activity {
        static class Services { boolean isOAuthCallback(Intent i){return false;} }
        final Services services=new Services(); Object current; String pendingRoute="", connection="connection"; boolean started, acceptsReplies;
        final ArrayDeque<JSONObject> pendingReplies=new ArrayDeque<>(); final List<JSONObject> events=new ArrayList<>(); final List<String> navigated=new ArrayList<>(); final java.util.concurrent.Executor eventControl=Runnable::run;
        void command(JSONObject r){check("notification-reply".equals(r.optString("kind"))&&connection.equals(r.opt("connection")),"env"); events.add((JSONObject)r.opt("notificationReply"));}
        boolean incomingSharesEnabled(){return false;} boolean widgetsEnabled(){return false;} void captureIncomingShare(Intent i,Bundle s){} String urlScheme(){return "";} List<String> appLinkHosts(){return List.of();} void navigate(String r){navigated.add(r);}
        void coldLaunch(Bundle state, Intent li){setIntent(li); `+onCreatePending+`}`+onNewIntent+routeFrom+`
    }
    static void check(boolean ok, String m){if(!ok)throw new AssertionError(m);}
    static Notification deliver(HarnessActivity a, JSONObject r, long w) throws Exception { ReminderReceiver.schedule(a, r, w); ReminderReceiver.receive(a, a.alarms.last.intent, w); check(a.notifications.active != null, "posted"); return a.notifications.active.getNotification(); }
    static HarnessActivity recreate(HarnessActivity prev, Intent i) { HarnessActivity f = new HarnessActivity(); f.notifications = prev.notifications; prev.preferences.forEach((n, p) -> f.getSharedPreferences(n, 0).values.putAll(p.values)); f.coldLaunch(new Bundle(), i); f.started = f.acceptsReplies = true; f.flushNotificationReplies(); return f; }
    static void checkCleared(HarnessActivity a) { Intent r = a.getIntent(); check(r.data == null && r.results == null && r.extras.isEmpty(), "retained"); }
    public static void main(String[] args) throws Exception {
        TimeZone.setDefault(TimeZone.getTimeZone("UTC")); HarnessActivity a = new HarnessActivity();
        JSONArray actions = new JSONArray().put(JSON.object("id","open","label","Open","route","/notes/one")).put(JSON.object("id","snooze","label","Snooze","route","/notes/one?action=snooze"));
        JSONObject req = JSON.object("operation","schedule","identifier",ID,"title","Reminder","route","/notes/one","date","2100-01-01","time","10:15","actions",actions);
        long when = ReminderReceiver.firstTime(req, 0); Notification posted = deliver(a, req, when); check(posted.actions.size() == 2, "2 actions");
        Intent snooze = posted.actions.get(1).actionIntent.intent;
        a.coldLaunch(null, new Intent(Intent.ACTION_VIEW).setData(new Uri.Builder().scheme("gofastr-reminder").authority(a.getPackageName()).appendPath(ID).build()).putExtra("gofastr.reminder",true).putExtra("route","/notes/one"));
        check(a.notifications.cancelled.isEmpty(), "ext body"); deliver(a, req, ++when);
        a.onNewIntent(new Intent(Intent.ACTION_VIEW).setData(new Uri.Builder().scheme("gofastr-reminder").authority(a.getPackageName()).appendPath(ID).appendPath("action").appendPath("1").build()).putExtra("gofastr.reminder",true).putExtra("gofastr.reminder.action","snooze").putExtra("route","/notes/one?action=snooze"));
        check(a.notifications.cancelled.isEmpty(), "ext action");
        a.onNewIntent(snooze); check(a.notifications.active != null && a.notifications.cancelled.isEmpty(), "earlier");
        snooze = a.notifications.active.getNotification().actions.get(1).actionIntent.intent;
        a.coldLaunch(null, snooze); checkCleared(a); check("/notes/one?action=snooze".equals(a.pendingRoute) && a.navigated.isEmpty() && a.notifications.cancelled.equals(List.of(ID+":1")), "cold");
        a.notifications.cancelled.clear(); Bundle saved = new Bundle(); saved.strings.put("route", "/notes/saved");
        a.coldLaunch(saved, snooze); checkCleared(a); check("/notes/saved".equals(a.pendingRoute) && a.notifications.cancelled.isEmpty(), "saved");
        a.pendingRoute = ""; posted = deliver(a, req, ++when); a.onNewIntent(posted.actions.get(0).actionIntent.intent);
        check("/notes/one".equals(a.pendingRoute) && a.navigated.isEmpty() && a.notifications.cancelled.equals(List.of(ID+":1")), "starting");
        a.notifications.cancelled.clear(); a.pendingRoute = ""; a.current = new Object(); posted = deliver(a, req, ++when); a.onNewIntent(posted.actions.get(1).actionIntent.intent);
        check(a.navigated.equals(List.of("/notes/one?action=snooze")) && a.pendingRoute.isEmpty() && a.notifications.cancelled.equals(List.of(ID+":1")), "running");
        a.notifications.cancelled.clear(); a.navigated.clear(); posted = deliver(a, req, ++when); a.onNewIntent(posted.tap.intent);
        check(a.navigated.equals(List.of("/notes/one")) && a.notifications.cancelled.equals(List.of(ID+":1")), "tap");
        a.notifications.cancelled.clear(); a.navigated.clear();
        a.onNewIntent(new Intent(Intent.ACTION_VIEW).setData(new Uri.Builder().scheme("https").authority("unlisted.example.org").appendPath("x").build()).putExtra("gofastr.reminder",true).putExtra("route","/features/secure"));
        check(a.navigated.isEmpty() && a.notifications.cancelled.isEmpty() && posted.number == -1 && a.notifications.channel.showBadge, "spoof/badge");
        actions.put(JSON.object("id","reply","label","Reply","route","/notes/one","reply",JSON.object("placeholder","Your message","maxBytes",4))); req.put("badgeCount", 9999); a.current = null;
        for (int api : new int[]{24, 30, 31, 34}) {
            Build.VERSION.SDK_INT = api; posted = deliver(a, req, ++when); Notification.Action rep = posted.actions.get(2);
            check(posted.number == 9999 && "Your message".equals(rep.input.label) && ReminderReceiver.REPLY.equals(rep.input.key)
                && rep.actionIntent.flags == (PendingIntent.FLAG_UPDATE_CURRENT | (api >= 31 ? PendingIntent.FLAG_MUTABLE : 0))
                && (posted.tap.flags & PendingIntent.FLAG_IMMUTABLE) != 0 && (posted.actions.get(0).actionIntent.flags & PendingIntent.FLAG_IMMUTABLE) != 0, "api " + api);
        }
        Intent stale = posted.actions.get(2).actionIntent.intent; stale.results = new Bundle(); stale.results.putString(ReminderReceiver.REPLY, "old");
        posted = deliver(a, req.put("badgeCount", 0), ++when); check(posted.number == 0, "zero badge"); StatusBarNotification repl = a.notifications.active;
        a.onNewIntent(stale); Intent reply = posted.actions.get(2).actionIntent.intent; a.onNewIntent(reply);
        reply.results = new Bundle(); reply.results.putString("unrelated", "private"); reply.results.putString(ReminderReceiver.REPLY, "\ud83d\ude00");
        a.onNewIntent(reply.putExtra("route", "/different")); a.onNewIntent(reply.putExtra("route", "/notes/one").putExtra("gofastr.reminder.action", "open"));
        check(a.pendingReplies.isEmpty() && a.pendingRoute.isEmpty() && a.notifications.cancelled.isEmpty() && a.notifications.active == repl, "tampered");
        reply.putExtra("gofastr.reminder.action", "reply");
        for (String inv : new String[]{"abcde", "", " ", "\u00a0", "a\n", "\ud800", "\ud83d\ude00x"}) {
            reply.results.putString(ReminderReceiver.REPLY, inv); a.onNewIntent(reply);
            check(a.notifications.active == null && a.notifications.cancelled.equals(List.of(ID+":1")) && a.pendingReplies.isEmpty() && a.events.isEmpty() && a.pendingRoute.isEmpty(), "inv " + inv);
            a.notifications.cancelled.clear(); posted = deliver(a, req, ++when); reply = posted.actions.get(2).actionIntent.intent; reply.results = new Bundle();
        }
        reply.results.putString("unrelated", "private"); reply.results.putString(ReminderReceiver.REPLY, "\ud83d\ude00");
        a.coldLaunch(null, reply); checkCleared(a); check(a.pendingReplies.size() == 1 && a.notifications.active == null && "/notes/one".equals(a.pendingRoute), "cold reply");
        a.started = a.acceptsReplies = true; a.flushNotificationReplies(); a.coldLaunch(saved, reply); a.onNewIntent(reply);
        check(a.events.size() == 1 && a.pendingReplies.isEmpty() && a.events.get(0).values.equals(Map.of("identifier", ID, "actionId", "reply", "route", "/notes/one", "text", "\ud83d\ude00")), "cold replay");
        a.current = new Object(); a.events.clear(); posted = deliver(a, req, ++when); reply = posted.actions.get(2).actionIntent.intent; reply.results = new Bundle(); reply.results.putString(ReminderReceiver.REPLY, "warm");
        a.notifications.cancelled.clear(); a.notifications.deferRemoval = true; a.onNewIntent(reply); a.onNewIntent(reply);
        check(a.events.size() == 1 && "warm".equals(a.events.get(0).opt("text")) && a.navigated.equals(List.of("/notes/one")) && a.notifications.active != null && a.notifications.cancelled.equals(List.of(ID+":1")), "warm");
        checkCleared(a);
        HarnessActivity rec = recreate(a, reply); check(rec.events.isEmpty() && rec.pendingRoute.isEmpty(), "recreated");
        rec = recreate(a, reply.setFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY)); check(rec.events.isEmpty() && rec.pendingRoute.isEmpty(), "history"); checkCleared(rec);
        a.notifications.cancelled.clear(); posted = deliver(a, req, ++when); reply = posted.actions.get(2).actionIntent.intent; reply.results = new Bundle(); reply.results.putString(ReminderReceiver.REPLY, "new");
        rec = recreate(a, reply.setFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY)); rec.onNewIntent(posted.actions.get(0).actionIntent.intent.setFlags(Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY));
        check(rec.events.isEmpty() && rec.pendingRoute.isEmpty() && a.notifications.cancelled.isEmpty(), "history unclaimed"); checkCleared(rec);
        rec.onNewIntent(reply.setFlags(0)); check(rec.events.size() == 1, "unclaimed ok");
        SharedPreferences claims = rec.getSharedPreferences("gofastr.reminders.claimed", 0); check(claims.values.keySet().equals(Set.of(reply.getData().getFragment())), "claims");
        rec.notifications.deferRemoval = false; posted = deliver(rec, req, ++when); reply = posted.actions.get(2).actionIntent.intent; reply.results = new Bundle(); reply.results.putString(ReminderReceiver.REPLY, "fail");
        claims.failNext = true; rec.onNewIntent(reply); check(rec.events.size() == 1 && rec.notifications.active == null, "fail claim");
        for (String pkg : new String[]{null, "other.package"}) { PackageManager.launcher = pkg; check(deliver(a, req, ++when).actions.size() == 2, "unsafe launcher"); }
    }
}`)
}

func TestAndroidNotificationActionsHelloFallback(t *testing.T) {
	runAndroidHelloFixture(t, "NotificationActionsHelloChecks", "", `
    JSONObject run() throws Exception {
        return connect(avail("notifications/v1", "repeating-notifications/v1", "notification-actions/v1", "lifecycle/v1"),
            Map.of("deviceinfo/v1", List.of("info", "battery", "observe-battery"), "notifications/v1", List.of("status", "schedule", "cancel", "inline-reply", "badge-count", "attachment")));
    }
    public static void main(String[] args) throws Exception {
        var m = new NotificationActionsHelloChecks(); JSONObject rm = m.run(); check(m.calls == 1 && rm.getJSONObject("capabilities").has("notification-actions/v1") && List.of("status", "schedule", "cancel", "inline-reply", "badge-count", "attachment").equals(rm.getJSONObject("operations").get("notifications/v1")), "modern");
        var na = new NotificationActionsHelloChecks().rgop("notifications/v1", "attachment"); JSONObject rna = na.run(); check(na.calls == 2 && List.of("status", "schedule", "cancel", "inline-reply", "badge-count").equals(rna.getJSONObject("operations").get("notifications/v1")), "noAtt");
        var ne = new NotificationActionsHelloChecks().rgop("notifications/v1", "attachment", "inline-reply", "badge-count"); JSONObject rne = ne.run(); check(ne.calls == 3 && List.of("status", "schedule", "cancel").equals(rne.getJSONObject("operations").get("notifications/v1")), "noExt");
        var ln = new NotificationActionsHelloChecks().aop("notifications/v1", null); check(ln.run().has("error") && ln.calls == 3, "loopNotif");
        var nac = new NotificationActionsHelloChecks().rc("notification-actions/v1"); JSONObject rnac = nac.run(); check(nac.calls == 2 && !rnac.getJSONObject("capabilities").has("notification-actions/v1") && rnac.getJSONObject("capabilities").has("notifications/v1"), "noAct");
        var lg = new NotificationActionsHelloChecks().ac("notification-actions/v1"); check(lg.run().has("error") && lg.calls == 2, "loopAct");
        var nl = new NotificationActionsHelloChecks().rc("lifecycle/v1"); JSONObject rnl = nl.run(); check(nl.calls == 2 && !rnl.getJSONObject("capabilities").has("notification-actions/v1") && !rnl.getJSONObject("capabilities").has("lifecycle/v1") && List.of("status", "schedule", "cancel").equals(rnl.getJSONObject("operations").get("notifications/v1")), "noLife");
        var no = new NotificationActionsHelloChecks().ro(); JSONObject rno = no.run(); check(no.calls == 2 && !rno.getJSONObject("capabilities").has("notification-actions/v1") && !rno.has("operations"), "noOps");
    }`)
}

func TestAndroidNFCBuildGating(t *testing.T) {
	t.Parallel()
	const perm, feat, minSDK = `<uses-permission android:name="android.permission.NFC" />`, `<uses-feature android:name="android.hardware.nfc" android:required="false" />`, `android:minSdkVersion="24"`
	for _, enabled := range []bool{false, true} {
		a := nativeApp(t).forAndroid(34)
		a.AndroidNFC = enabled
		must(t, validateDeviceFeatures(a, "android-emu"))
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "Android NFC manifest", manifest)
		if bytes.Contains(manifest, []byte(perm)) != enabled || bytes.Contains(manifest, []byte(feat)) != enabled ||
			bytes.Contains(manifest, []byte("android.permission.NFC")) != enabled || !bytes.Contains(manifest, []byte(minSDK)) {
			t.Fatalf("opt-in=%t: unexpected NFC manifest", enabled)
		}
		assertContainsAll(t, "NativeActivity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), "boolean nfcEnabled() { return "+strconv.FormatBool(enabled)+"; }")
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
	outDir := filepath.Join(t.TempDir(), "nfc-out")
	assertCLI(t, 0, "", "build", "--platform", "android-emu", "--renderer", "native", "--android-nfc", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run")
	if code, _, _ := runCLI(t, "build", "--platform", "android-emu", "--renderer", "webview", "--android-nfc", "--pkg", "../../examples/notes/notesnative", "--out", outDir, "--dry-run"); code == 0 {
		t.Fatal("CLI accepted --android-nfc with webview")
	}
}

func TestAndroidNFCHostOwnership(t *testing.T) {
	t.Parallel()
	services, activity := readAndroidSource(t, "Services.java"), readAndroidSource(t, "GofastrActivity.java")
	assertAndroidJavaSections(t, []androidSectionCheck{
		{"dispatch", services, `else if(request.has("bluetoothLE"))`, `else if(request.has("secureStorage"))`, `else if(request.has("nfc")) nfc.perform(request.getJSONObject("nfc"),admittedAction,owner,taskCallback(this::finish));`},
		{"Back", services, "boolean back()", "void resume()", "nfc.cancel()"},
		{"pause", services, "void pause()", "void stopped()", "nfc.pause()"},
		{"stop", services, "void stopped()", "void ownerLost(", "nfc.cancel()"},
		{"owner loss", services, "void ownerLost(", "void save(", "nfc.ownerLost(owner)"},
		{"dispose", services, "void dispose()", "void activityResult(", "nfc.dispose()"},
		{"hello caps", activity, "Map<String,String> caps =", "Map<String,List<String>> operations =", `caps.put(NfcReader.CAPABILITY, nfc ? "available" : "unavailable")`},
		{"hello ops", activity, "Map<String,List<String>> operations =", "JSONObject reply = connect(", `operations.put(NfcReader.CAPABILITY, NfcReader.operations())`},
		{"legacy connect capability", activity, "private JSONObject connect(", "private JSONObject request(", `omitUnknownCapability(hello, NfcReader.CAPABILITY, message)`},
		{"legacy connect write-ndef", activity, "private JSONObject connect(", "private JSONObject request(", `omitCapabilityOperation(hello, NfcReader.CAPABILITY, nfcOps, NfcReader.WRITE_NDEF)`},
		{"frame disposal", activity, "void dispose() {", "\n    }", "services.ownerLost(this)"},
		{"current frame", activity, "private void apply(Frame ", "private void ack(", `services.run(service,admittedAction,f==current?f:null,`},
	})
}

func TestAndroidNFCLegacyHello(t *testing.T) {
	t.Parallel()
	runAndroidHelloFixture(t, "NfcLegacyHelloChecks", "", `
    public static void main(String[] args) throws Exception {
        Map<String, String> c = avail("navigation/v1", "nfc/v1"); Map<String, List<String>> o = Map.of("nfc/v1", List.of("read-ndef", "write-ndef"), "deviceinfo/v1", List.of("info"));
        var r1 = new NfcLegacyHelloChecks().rc("nfc/v1"); JSONObject a1 = r1.connect(c, o);
        check(r1.calls == 2 && !a1.getJSONObject("capabilities").has("nfc/v1") && !a1.getJSONObject("operations").has("nfc/v1"), "m1");
        var r2 = new NfcLegacyHelloChecks().ac("nfc/v1"); check(r2.connect(Map.of("navigation/v1", "available", "nfc/v1", "unavailable"), Map.of("deviceinfo/v1", List.of("info"))).has("error") && r2.calls == 2, "m2");
        var r3 = new NfcLegacyHelloChecks().ro(); JSONObject a3 = r3.connect(c, Map.of("nfc/v1", List.of("read-ndef", "write-ndef")));
        check(r3.calls == 2 && !a3.getJSONObject("capabilities").has("nfc/v1") && !a3.has("operations"), "m3");
        var r4 = new NfcLegacyHelloChecks().rc("lifecycle/v1"); JSONObject a4 = r4.connect(avail("navigation/v1", "lifecycle/v1", "nfc/v1"), Map.of("nfc/v1", List.of("read-ndef", "write-ndef"), "deviceinfo/v1", List.of("info", "battery", "locale")));
        check(r4.calls == 2 && !a4.getJSONObject("capabilities").has("nfc/v1") && !a4.getJSONObject("operations").has("nfc/v1"), "m4");
        for (var r : List.of(new NfcLegacyHelloChecks().rop("nfc/v1", "write-ndef"), new NfcLegacyHelloChecks().rgop("nfc/v1", "write-ndef"))) {
            JSONObject a = r.connect(c, o);
            check(r.calls == 2 && "available".equals(a.getJSONObject("capabilities").get("nfc/v1")) && List.of("read-ndef").equals(a.getJSONObject("operations").get("nfc/v1")), "m56");
        }
        var r7 = new NfcLegacyHelloChecks().aop("nfc/v1", "write-ndef"); check(r7.connect(c, Map.of("nfc/v1", List.of("read-ndef", "write-ndef"))).has("error") && r7.calls == 2, "m7");
    }`)
}

func TestAndroidNFCHelloOperationAdvertisement(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	activity := readAndroidSource(t, "GofastrActivity.java")
	helloBuild := androidJavaSection(t, activity, "Map<String,String> caps =", "JSONObject reply = connect(caps, operations);")
	passkeySupport := androidJavaSection(t, activity, "    private void applyPasskeySupport(", "    private JSONObject connect(")
	source := `import java.util.*;
class NfcHelloAdvertisementChecks {
    static class android { static class speech { static class SpeechRecognizer { static boolean isRecognitionAvailable(Object c){return false;} } } }
    static class AppSettings { static final String OPEN_APP="open-app"; static boolean available(Object h){return true;} }
    static class Browser { static boolean available(Object h){return false;} }
    static class StatusBar { static final String CAPABILITY="status-bar/v1"; static List<String> operations(){return List.of("light-icons","dark-icons","reset");} }
    static class StoreReview { static final String CAPABILITY="store-review/v1"; static boolean available(Object h){return false;} static List<String> operations(){return List.of("request");} }
    static class QuickActions { static final String CAPABILITY="quick-actions/v1"; static boolean available(Object h){return true;} }
    static class Speech { static boolean canSpeak(Object h){return false;} static boolean hasLocalRecognizer(Object h){return false;} }
    static class OAuthLogin { static final String CAPABILITY="oauth-web-login/v1", OPERATION="login"; }
    static class ScreenOrientation { static final String CAPABILITY="screen-orientation/v1"; static List<String> operations(){return List.of("portrait","landscape","reset");} }
    static class Push { static boolean available(){return false;} }
    static class Contacts { static List<String> modes(Object h, boolean p){return List.of();} }
    static class AudioObserver { static List<String> operations(Object h, boolean r){return List.of("observe-route");} }
    static class MediaControls { static List<String> operations(){throw new AssertionError("disabled");} }
    static class Geofences { static final String REGISTER="register-geofence", REMOVE="remove-geofence", LIST="list-geofences", OBSERVE="observe-geofences"; static boolean available(Object h){throw new AssertionError("disabled");} }
    static class BackgroundLocation { static final String AUTHORIZE="authorize-background", START="start-background", STOP="stop-background", OBSERVE="observe-background"; static boolean available(Object h){throw new AssertionError("disabled");} static List<String> operations(){throw new AssertionError("disabled");} }
    static class Passkeys { static final String CAPABILITY="passkeys/v1"; static List<String> operations(){throw new AssertionError("disabled");} }
    static class MotionSensors { static final String CAPABILITY="motion/v1"; static List<String> available(Object h){return List.of();} static List<String> available(Object h, boolean s){return List.of();} }
    static class SystemHandoff { static final String CAPABILITY="system-handoff/v1"; static List<String> operations(Object h){return List.of();} }
    static class Extensions { static boolean seedStaleNfcOp; static class Discovery { final Map<String,String> capabilities=Map.of(); final Map<String,List<String>> operations=new LinkedHashMap<>(); } static Discovery discover(Object h){Discovery r=new Discovery(); if(seedStaleNfcOp)r.operations.put(NfcReader.CAPABILITY,List.of(NfcReader.READ_NDEF)); return r;} }
    static class Grids { static final String CAPABILITY="grid/v1"; } static class RichText { static final String CAPABILITY="rich-text/v1"; }
    static class VideoPlayer { static final String CAPABILITY="video/v1", PICTURE_IN_PICTURE="picture-in-picture"; static List<String> operations(Object h, boolean p){return List.of("play-local","play-stream","seek");} }
    static class PhotoLibrary { static final String CAPABILITY="photos/v1", PICK_MEDIA="pick-media"; static boolean saveAvailable(){return false;} static List<String> mergeOperations(List<String> o,boolean p,boolean s,boolean pm){if(p||s||pm||o!=null)throw new AssertionError("disabled"); return List.of();} }
    static class PdfPrint { static boolean available(Object h){return false;} } static class StreamShare { static final String CAPABILITY="sharing/v1"; }
    static class DocumentBookmarks { static final String OPERATION="bookmarks"; } static class FolderImport { static final String OPERATION="folder-import"; } static class MultiImport { static final String OPERATION="multi-import"; }
    static class BluetoothLE { static final String CAPABILITY="bluetooth-le/v1", SCAN="scan"; static boolean available(Object h){return false;} static List<String> operations(){throw new AssertionError("disabled");} }
    static class NfcReader { static final String CAPABILITY="nfc/v1", READ_NDEF="read-ndef", WRITE_NDEF="write-ndef"; static boolean hardwareAvailable; static boolean available(Object h){return hardwareAvailable;} static List<String> operations(){return List.of(READ_NDEF, WRITE_NDEF);} }
    static class ThermalStatus { static boolean available(Object h){return false;} } static class WindowBrightness { static final String CAPABILITY="window-brightness/v1", SET="set", RESET="reset"; }
    static class ServicesStub { boolean supportsOAuth(){return false;} boolean supportsPasskeys(){return false;} List<String> iapOperations(){return List.of();} List<String> clipboardOperations(){return List.of("read","write");} List<String> sharingOperations(){return List.of("text","files");} boolean supportsFileStreams(){return false;} boolean supportsDocumentScan(){return false;} boolean supportsDocumentBookmarks(){return false;} boolean supportsFolderImport(){return false;} boolean supportsMultiImport(){return false;} boolean supportsMediaPick(){return false;} }
    final ServicesStub services = new ServicesStub();
    boolean microphoneEnabled(){return false;} boolean backgroundAudioEnabled(){return false;} boolean pictureInPictureEnabled(){return false;} boolean stepsEnabled(){return false;} boolean contactsProviderEnabled(){return false;} boolean geofencesEnabled(){return false;} boolean backgroundLocationEnabled(){return false;} boolean incomingSharesEnabled(){return false;} boolean locationEnabled(){return false;} boolean secureStorageEnabled(){return false;} boolean networkStatusEnabled(){return false;} boolean localNetworkEnabled(){return false;} boolean widgetsEnabled(){return false;} boolean backgroundRefreshEnabled(){return false;} Map<String,Integer> backgroundJobIDs(){return Map.of();} boolean calendarProviderEnabled(){return false;}
` + passkeySupport + `
    String buildHelloJson(boolean nfcAvail, boolean seedStale) {
        NfcReader.hardwareAvailable = nfcAvail; Extensions.seedStaleNfcOp = seedStale; ` + helloBuild + `
        if (nfcAvail) { if (!"available".equals(caps.get(NfcReader.CAPABILITY)) || !List.of(NfcReader.READ_NDEF, NfcReader.WRITE_NDEF).equals(operations.get(NfcReader.CAPABILITY))) throw new AssertionError("avail"); }
        else if (!"unavailable".equals(caps.get(NfcReader.CAPABILITY)) || operations.containsKey(NfcReader.CAPABILITY)) throw new AssertionError("unavail");
        StringBuilder sb = new StringBuilder("{\"minimum\":1,\"maximum\":1,\"renderer\":\"android\",\"capabilities\":{");
        boolean f = true; for (var e : caps.entrySet()) { if (!f) sb.append(','); f = false; sb.append('"').append(e.getKey()).append("\":\"").append(e.getValue()).append('"'); }
        sb.append("},\"operations\":{"); f = true;
        for (var e : operations.entrySet()) { if (!f) sb.append(','); f = false; sb.append('"').append(e.getKey()).append("\":["); boolean fo = true; for (String op : e.getValue()) { if (!fo) sb.append(','); fo = false; sb.append('"').append(op).append('"'); } sb.append(']'); }
        return sb.append("}}").toString();
    }
    public static void main(String[] args) { var h = new NfcHelloAdvertisementChecks(); System.out.println(h.buildHelloJson(false, false)); System.out.println(h.buildHelloJson(false, true)); System.out.println(h.buildHelloJson(true, false)); }
}`
	path := filepath.Join(t.TempDir(), "NfcHelloAdvertisementChecks.java")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command(java, javacheck.JavaArgs(path)...).CombinedOutput()
	if err != nil {
		t.Fatalf("NfcHelloAdvertisementChecks: %v\n%s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(lines))
	}
	for i, tc := range []struct {
		name      string
		available bool
	}{{"unavailable", false}, {"unavailable with pre-seeded extension op", false}, {"available", true}} {
		t.Run(tc.name, func(t *testing.T) {
			var hello nativeui.Hello
			if err := json.Unmarshal([]byte(lines[i]), &hello); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			contract, err := nativeui.Negotiate(hello)
			if err != nil {
				t.Fatalf("Negotiate: %v", err)
			}
			ops, hasKey := hello.Operations[nativeui.CapabilityNFC]
			wantSup := nativeui.SupportUnavailable
			if tc.available {
				wantSup = nativeui.SupportAvailable
			}
			if contract.Capabilities[nativeui.CapabilityNFC] != wantSup ||
				contract.OperationSupport(nativeui.CapabilityNFC, nfc.ReadNDEF) != wantSup ||
				contract.OperationSupport(nativeui.CapabilityNFC, nfc.WriteNDEF) != wantSup ||
				(tc.available && (!hasKey || !slices.Equal(ops, []string{nfc.ReadNDEF, nfc.WriteNDEF}))) ||
				(!tc.available && hasKey) {
				t.Fatalf("avail=%v cap=%q key=%v ops=%v", tc.available, contract.Capabilities[nativeui.CapabilityNFC], hasKey, ops)
			}
		})
	}
}

func TestAndroidNFCProvider(t *testing.T) {
	t.Parallel()
	fixture, prod := readTestdata(t, "NfcReaderFixture.java"), readAndroidSource(t, "NfcReader.java")
	var imports strings.Builder
	for _, line := range strings.Split(prod, "\n") {
		if strings.HasPrefix(line, "import java.") || strings.HasPrefix(line, "import javax.") {
			imports.WriteString(line + "\n")
		}
	}
	imports.WriteString("import java.util.ArrayList;\n")
	_, body, ok := strings.Cut(prod, "final class NfcReader")
	if !ok {
		t.Fatal("missing NfcReader")
	}
	source := imports.String() + fixture + "\nfinal class NfcReader" + body
	for _, group := range []string{"provider", "lifecycle", "cancel-during-connect", "write-provider", "write-lifecycle", "write-cancel-during-connect", "format-cancel-during-connect"} {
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
			runAndroidJavaFixture(t, "NfcReaderFixture", imports.String()+fixture+"\nfinal class NfcReader"+strings.Replace(body, tc.call, tc.hook+"\n            "+tc.call, 1), tc.group)
		})
	}
}
