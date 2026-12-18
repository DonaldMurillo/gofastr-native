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
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/iap"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func TestReadPlayBillingConfig(t *testing.T) {
	t.Parallel()
	encodeKey := func(key any) string {
		t.Helper()
		der, err := x509.MarshalPKIXPublicKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(der)
	}
	rsaKey := func(bits uint) *rsa.PublicKey {
		// Parsing needs only a synthetic modulus of the required size.
		modulus := new(big.Int).Lsh(big.NewInt(1), bits-1)
		modulus.SetBit(modulus, 0, 1)
		return &rsa.PublicKey{N: modulus, E: 65537}
	}
	key := encodeKey(rsaKey(2048))
	products := []string{"demo.unlock", "demo.extra_1"}
	subs := []string{"demo.monthly", "demo.annual"}
	excess := make([]string, iap.MaxProductIDs+1)
	for i := range excess {
		excess[i] = fmt.Sprintf("demo.item_%d", i)
	}
	for _, test := range []struct {
		name, key     string
		products      []string
		subscriptions []string
		padding       string
		wantError     string
	}{
		{name: "valid non-consumables", key: key, products: products},
		{name: "valid subscriptions", key: key, subscriptions: subs},
		{name: "valid mixed catalog", key: key, products: products, subscriptions: subs},
		{name: "quote", key: key, products: []string{`demo."unlock`}, wantError: "invalid or duplicate"},
		{name: "backslash", key: key, products: []string{`demo.\unlock`}, wantError: "invalid or duplicate"},
		{name: "uppercase", key: key, products: []string{"demo.Unlock"}, wantError: "invalid or duplicate"},
		{name: "duplicate", key: key, products: []string{"demo.unlock", "demo.unlock"}, wantError: "invalid or duplicate"},
		{name: "duplicate across sections", key: key, products: []string{"demo.unlock"}, subscriptions: []string{"demo.unlock"}, wantError: "invalid or duplicate"},
		{name: "invalid subscription id", key: key, subscriptions: []string{"Demo.Monthly"}, wantError: "invalid or duplicate"},
		{name: "empty catalog", key: key, wantError: "must contain"},
		{name: "too many products", key: key, products: excess, wantError: "must contain"},
		{name: "too many combined products", key: key, products: excess[:60], subscriptions: excess[60:], wantError: "must contain"},
		{name: "non RSA key", key: encodeKey(make(ed25519.PublicKey, ed25519.PublicKeySize)), products: products, wantError: "2048-bit RSA"},
		{name: "short RSA key", key: encodeKey(rsaKey(1024)), products: products, wantError: "2048-bit RSA"},
		{name: "invalid Base64", key: "invalid base64", products: products, wantError: "Base64"},
		{name: "oversized file", key: key, products: products, padding: strings.Repeat(" ", 16<<10), wantError: "at most 16 KiB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "catalog.json")
			data, err := json.Marshal(playBillingConfig{LicenseKey: test.key, Products: test.products, Subscriptions: test.subscriptions})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, append(data, test.padding...), 0o600); err != nil {
				t.Fatal(err)
			}
			config, err := readPlayBillingConfig(file)
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("readPlayBillingConfig error = %v, want %s", err, test.wantError)
				}
			} else if err != nil || config.LicenseKey != key || !slices.Equal(config.Products, test.products) || !slices.Equal(config.Subscriptions, test.subscriptions) {
				t.Fatalf("valid configuration rejected or changed: %v", err)
			}
		})
	}
}

func TestAndroidPlayBillingFakeClient(t *testing.T) {
	t.Parallel()
	javac, java := jdkTool("javac"), jdkTool("java")
	if javac == "" || java == "" {
		t.Skip("JDK unavailable")
	}
	build := t.TempDir()
	src := filepath.Join("..", "..", "render", "android", "billing")
	run := func(executable string, args ...string) {
		t.Helper()
		if output, err := exec.Command(executable, args...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, output)
		}
	}
	run(javac, "--release", "11", "-encoding", "UTF-8", "-d", build, filepath.Join(src, "PlayPurchaseFlow.java"),
		filepath.Join(src, "PlayPurchaseVerifier.java"), filepath.Join("testdata", "PlayPurchaseFlowTest.java"))
	run(java, "-classpath", build, "dev.gofastr.nativeui.PlayPurchaseFlowTest")
}

func TestAndroidPlayBillingPurchaseGuards(t *testing.T) {
	t.Parallel()
	dir := filepath.Join("..", "..", "render", "android", "billing")
	adapter := readBillingTestFile(t, filepath.Join(dir, "PlayBilling.java"))
	extract := func(source, start, end string) string {
		t.Helper()
		_, body, found := strings.Cut(source, start)
		if !found {
			t.Fatalf("missing Play Billing fixture source %q", start)
		}
		if end != "" {
			var ended bool
			body, _, ended = strings.Cut(body, end)
			if !ended {
				t.Fatalf("missing Play Billing fixture boundary %q", end)
			}
		}
		return start + body
	}
	fixture := readBillingTestFile(t, filepath.Join("testdata", "PlayBillingGuards.java"))
	guards := extract(adapter, "public void perform(", "@Override public void close()") +
		extract(adapter, "private boolean configured(", "private static JSONObject wire(") +
		extract(adapter, "private List<Owned> purchases(", "private static Code response(")
	fixture = strings.Replace(fixture, "// Adapter guards", strings.ReplaceAll(guards, "@Override ", ""), 1)
	verifier := readBillingTestFile(t, filepath.Join(dir, "PlayPurchaseVerifier.java"))
	runAndroidJavaFixture(t, "PlayBillingGuards", fixture+"\n"+extract(verifier, "final class PlayPurchaseVerifier", ""))
}

func TestAndroidPlayBillingOptIn(t *testing.T) {
	t.Parallel()
	base := app{ID: "dev.test.billing", Name: "Billing test", Renderer: "native", JavaPkg: "app", JavaClass: "App", MinSDK: minSDK}.forAndroid(36)
	render := func(a app) (string, string, []string) {
		t.Helper()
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
	manifest, activity, sources := render(base)
	if strings.Contains(manifest, "com.android.vending.BILLING") || strings.Contains(activity, "PlayBilling") || len(androidLibraryInputs(base)) != 0 {
		t.Fatal("default native build includes Play Billing")
	}
	for _, source := range sources {
		if filepath.Base(source) == "PlayBilling.java" {
			t.Fatal("default native build compiles the Play SDK adapter")
		}
	}
	base.PlayBillingConfig = "catalog.json"
	base.PlayBillingLibs = "play-libs"
	base.PlayBilling.Products = []string{"demo.unlock"}
	base.PlayBilling.Subscriptions = []string{"demo.monthly"}
	_, activity, sources = render(base)
	if !strings.Contains(activity, "PlayBilling.create") ||
		!strings.Contains(activity, `java.util.Arrays.asList("demo.unlock"),`) ||
		!strings.Contains(activity, `java.util.Arrays.asList("demo.monthly"));`) {
		t.Fatal("opt-in activity must pass separate one-time and subscription IDs")
	}
	found := false
	for _, source := range sources {
		found = found || filepath.Base(source) == "PlayBilling.java"
	}
	if !found || base.MinSDK != 24 {
		t.Fatal("opt-in build did not preserve API 24 and include the provider")
	}
	if validateDeviceFeatures(base, "ios-sim") == nil {
		t.Fatal("accepted Play Billing on iOS")
	}
	base.PushConfig, base.PushLibraries = "firebase.json", "push-libs"
	seen := map[string]bool{}
	for _, input := range androidLibraryInputs(base) {
		coord := input.group + ":" + input.name
		if seen[coord] || coord == "androidx.collection:collection" {
			t.Fatalf("duplicate dependency in combined build: %s", coord)
		}
		seen[coord] = true
	}
	if !seen["com.android.billingclient:billing"] || !seen["com.google.firebase:firebase-messaging"] {
		t.Fatal("combined build lost a provider")
	}
}

func readBillingTestFile(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestAndroidPlayBillingDownloadRequiresLicenseAcceptance(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	out := filepath.Join(t.TempDir(), "libraries")
	code := playBillingLibrariesCommand(context.Background(), []string{"--out", out}, &stdout, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "Android SDK License") || stdout.Len() != 0 {
		t.Fatalf("unexpected license prompt: exit %d stderr %q", code, stderr.String())
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("created download directory before license acceptance")
	}
}

func TestAndroidPlayBillingAdapterWithStubSDK(t *testing.T) {
	t.Parallel()
	javac, java := jdkTool("javac"), jdkTool("java")
	if javac == "" || java == "" {
		t.Skip("JDK unavailable")
	}
	work := t.TempDir()
	stubs := filepath.Join(work, "stubs")
	classes := filepath.Join(work, "classes")
	androidSource := func(name string) string {
		return readBillingTestFile(t, filepath.Join("..", "..", "render", "android", name))
	}
	activity := androidSource("GofastrActivity.java")
	admission := androidJavaSection(t, activity, "    private void applyDeferred(", "    private void apply(Frame f,") +
		androidJavaSection(t, activity, "    BooleanSupplier foregroundAction(", "    private boolean clipboardWindowFocused(")
	admitted := androidJavaSection(t, activity, "        boolean admittedAction =", `        if(response.has("files"))`)
	apply := androidJavaSection(t, activity, "                services.run(service,", "            } else if (!id.isEmpty())")
	dispatch := androidJavaSection(t, androidSource("Services.java"), `            else if(request.has("iap")) {`, `            else if(request.has("contacts"))`)
	dispatch = strings.Replace(dispatch, "else if", "if", 1)
	writeStub := func(rel, content string) string {
		t.Helper()
		full := filepath.Join(stubs, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return full
	}
	stubFiles := []string{
		writeStub("android/content/Intent.java", `package android.content;
public class Intent {
    public Intent(String action) {}
    public Intent setPackage(String pkg) { return this; }
}
`),
		writeStub("android/util/Base64.java", `package android.util;
public final class Base64 {
    public static final int NO_WRAP = 2;
    public static byte[] decode(String str, int flags) { return java.util.Base64.getDecoder().decode(str); }
}
`),
		writeStub("org/json/JSONObject.java", `package org.json;
import java.util.*;
public class JSONObject {
    private final Map<String, Object> map = new LinkedHashMap<>();
    public JSONObject put(String key, Object value) { map.put(key, value); return this; }
    public String optString(String key) { Object v = map.get(key); return v instanceof String ? (String) v : ""; }
    public Object opt(String key) { return map.get(key); }
    public boolean has(String key) { return map.containsKey(key); }
    public JSONObject optJSONObject(String key) { Object v = map.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public JSONObject getJSONObject(String key) { return optJSONObject(key); }
    public String toString() {
        StringBuilder sb = new StringBuilder("{");
        boolean first = true;
        for (Map.Entry<String, Object> e : map.entrySet()) {
            if (!first) sb.append(',');
            first = false;
            sb.append(quote(e.getKey())).append(':').append(encode(e.getValue()));
        }
        return sb.append('}').toString();
    }
    static String quote(String s) {
        return "\"" + s.replace("\\", "\\\\").replace("\"", "\\\"") + "\"";
    }
    static String encode(Object v) {
        if (v == null) return "null";
        if (v instanceof String) return quote((String) v);
        if (v instanceof Number || v instanceof Boolean) return v.toString();
        return v.toString();
    }
}
`),
		writeStub("org/json/JSONArray.java", `package org.json;
import java.util.*;
public class JSONArray {
    private final List<Object> items = new ArrayList<>();
    public JSONArray() {}
    public JSONArray(Object... values) { items.addAll(Arrays.asList(values)); }
    public JSONArray put(Object value) { items.add(value); return this; }
    public int length() { return items.size(); }
    public String optString(int index) { Object v = items.get(index); return v instanceof String ? (String) v : ""; }
    public String toString() {
        StringBuilder sb = new StringBuilder("[");
        for (int i = 0; i < items.size(); i++) {
            if (i > 0) sb.append(',');
            sb.append(JSONObject.encode(items.get(i)));
        }
        return sb.append(']').toString();
    }
}
`),
		writeStub("dev/gofastr/nativeui/JSON.java", `package dev.gofastr.nativeui;
import org.json.*;
final class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject out = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) out.put((String) pairs[i], pairs[i + 1]);
        return out;
    }
    static JSONArray array(JSONObject obj, String key) {
        Object v = obj.opt(key);
        return v instanceof JSONArray ? (JSONArray) v : new JSONArray();
    }
}
`),
		writeStub("dev/gofastr/nativeui/Services.java", `package dev.gofastr.nativeui;
import java.util.List;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import org.json.JSONObject;
final class Services {
    final GofastrActivity host;
    final IAP iap;
    Consumer<JSONObject> reply;
    Services(GofastrActivity host, IAP iap) { this.host = host; this.iap = iap; }
    List<String> iapOperations() { return iap.operations(); }
    void finish(JSONObject result) { reply.accept(result); }
    Consumer<JSONObject> taskCallback(Consumer<JSONObject> callback) { return callback; }
    void run(JSONObject request, boolean admittedAction, Object owner, KeepAwake.Scope scope, BooleanSupplier clipboardOwner,
             long orientationLease, long actionGeneration, Consumer<JSONObject> callback) {
        reply = callback;
`+dispatch+`
    }
    static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}
`),
		writeStub("dev/gofastr/nativeui/GofastrActivity.java", `package dev.gofastr.nativeui;
import android.content.Intent;
import org.json.JSONObject;
import java.util.ArrayList;
import java.util.List;
import java.util.function.BooleanSupplier;
final class KeepAwake { static final class Scope {} }
final class WindowBrightness { static final long INELIGIBLE = -1; }
final class ScreenOrientation { static final long INELIGIBLE = -1; }
public class GofastrActivity {
    static final class Frame {
        String instance = "screen";
        boolean retired;
        JSONObject deferredResponse, deferredReply;
    }
    Frame current = new Frame();
    long foregroundGeneration;
    boolean foreground = true, destroyed, navigationPending;
    boolean isFinishing() { return false; }
    Services services;
    final List<JSONObject> replies = new ArrayList<>();
    void settleService(Frame frame, String id, JSONObject result, Long lease) { replies.add(result); }
    void pause() { foreground = false; foregroundGeneration++; }
    void resume() { foreground = true; }
    void purchase(String id) {
        apply(current, purchaseResponse(id), new JSONObject(), foregroundGeneration, -1, false, null, null, -1, false);
    }
    void deferredPurchase(String id) {
        current.deferredResponse = purchaseResponse(id);
        current.deferredReply = new JSONObject();
        applyDeferred(current);
    }
    private JSONObject purchaseResponse(String id) {
        return JSON.object("service", JSON.object("iap", JSON.object("operation", "purchase", "productId", id)));
    }
`+admission+`
    private void apply(Frame f, JSONObject response, JSONObject reply, long actionGeneration, long generation,
                       boolean brightnessResult, KeepAwake.Scope scope, BooleanSupplier clipboardOwner,
                       long orientationLease, boolean orientationReceipt) {
        JSONObject service = response.optJSONObject("service");
        Long lease = null;
`+admitted+apply+`
    }
    public static final class MainHandler {
        public void post(Runnable r) { r.run(); }
        public void postDelayed(Runnable r, long millis) {}
        public void removeCallbacks(Runnable r) {}
    }
    public static final class PackageManager {
        public Object resolveService(Intent intent, int flags) { return new Object(); }
    }
    public final MainHandler main = new MainHandler();
    private final String pkg;
    public GofastrActivity(String pkg) { this.pkg = pkg; }
    public String getPackageName() { return pkg; }
    public PackageManager getPackageManager() { return new PackageManager(); }
}
`),
		writeStub("com/android/billingclient/api/BillingResult.java", `package com.android.billingclient.api;
public class BillingResult {
    private final int code;
    public BillingResult(int code) { this.code = code; }
    public int getResponseCode() { return code; }
}
`),
		writeStub("com/android/billingclient/api/BillingClientStateListener.java", `package com.android.billingclient.api;
public interface BillingClientStateListener {
    void onBillingSetupFinished(BillingResult result);
    void onBillingServiceDisconnected();
}
`),
		writeStub("com/android/billingclient/api/PurchasesUpdatedListener.java", `package com.android.billingclient.api;
import java.util.List;
public interface PurchasesUpdatedListener {
    void onPurchasesUpdated(BillingResult result, List<Purchase> purchases);
}
`),
		writeStub("com/android/billingclient/api/PendingPurchasesParams.java", `package com.android.billingclient.api;
public class PendingPurchasesParams {
    public static Builder newBuilder() { return new Builder(); }
    public static class Builder {
        public Builder enableOneTimeProducts() { return this; }
        public PendingPurchasesParams build() { return new PendingPurchasesParams(); }
    }
}
`),
		writeStub("com/android/billingclient/api/QueryProductDetailsParams.java", `package com.android.billingclient.api;
import java.util.*;
public class QueryProductDetailsParams {
    public final List<Product> products;
    QueryProductDetailsParams(List<Product> products) { this.products = products; }
    public static Builder newBuilder() { return new Builder(); }
    public static class Builder {
        private List<Product> list = Collections.emptyList();
        public Builder setProductList(List<Product> list) {
            Set<String> types = new HashSet<>();
            for (Product p : list) types.add(p.type);
            if (types.size() > 1) throw new IllegalArgumentException("All products should be of the same product type.");
            this.list = list;
            return this;
        }
        public QueryProductDetailsParams build() { return new QueryProductDetailsParams(list); }
    }
    public static class Product {
        public final String id, type;
        Product(String id, String type) { this.id = id; this.type = type; }
        public static Builder newBuilder() { return new Builder(); }
        public static class Builder {
            private String id, type;
            public Builder setProductId(String id) { this.id = id; return this; }
            public Builder setProductType(String type) { this.type = type; return this; }
            public Product build() { return new Product(id, type); }
        }
    }
}
`),
		writeStub("com/android/billingclient/api/QueryProductDetailsResult.java", `package com.android.billingclient.api;
import java.util.List;
public class QueryProductDetailsResult {
    private final List<ProductDetails> list;
    public QueryProductDetailsResult(List<ProductDetails> list) { this.list = list; }
    public List<ProductDetails> getProductDetailsList() { return list; }
}
`),
		writeStub("com/android/billingclient/api/ProductDetailsResponseListener.java", `package com.android.billingclient.api;
public interface ProductDetailsResponseListener {
    void onProductDetailsResponse(BillingResult result, QueryProductDetailsResult details);
}
`),
		writeStub("com/android/billingclient/api/ProductDetails.java", `package com.android.billingclient.api;
import java.util.List;
public class ProductDetails {
    private final String pkg, type, id, name, desc;
    private final List<OneTimePurchaseOfferDetails> oneTimeOffers;
    private final List<SubscriptionOfferDetails> subOffers;
    public ProductDetails(String pkg, String type, String id, String name, String desc,
                          List<OneTimePurchaseOfferDetails> oneTimeOffers, List<SubscriptionOfferDetails> subOffers) {
        this.pkg = pkg; this.type = type; this.id = id; this.name = name; this.desc = desc;
        this.oneTimeOffers = oneTimeOffers; this.subOffers = subOffers;
    }
    public String getPackageName() { return pkg; }
    public String getProductType() { return type; }
    public String getProductId() { return id; }
    public String getName() { return name; }
    public String getDescription() { return desc; }
    public List<OneTimePurchaseOfferDetails> getOneTimePurchaseOfferDetailsList() { return oneTimeOffers; }
    public OneTimePurchaseOfferDetails getOneTimePurchaseOfferDetails() {
        return oneTimeOffers == null || oneTimeOffers.isEmpty() ? null : oneTimeOffers.get(0);
    }
    public List<SubscriptionOfferDetails> getSubscriptionOfferDetails() { return subOffers; }

    public static class OneTimePurchaseOfferDetails {
        private final String price, offerToken, offerId;
        private final Object rental, preorder;
        public OneTimePurchaseOfferDetails(String price, String offerToken, String offerId, Object rental, Object preorder) {
            this.price = price; this.offerToken = offerToken; this.offerId = offerId; this.rental = rental; this.preorder = preorder;
        }
        public String getFormattedPrice() { return price; }
        public String getOfferToken() { return offerToken; }
        public String getOfferId() { return offerId; }
        public Object getRentalDetails() { return rental; }
        public Object getPreorderDetails() { return preorder; }
    }
    public static class InstallmentPlanDetails {}
    public static class RecurrenceMode {
        public static final int INFINITE_RECURRING = 1, FINITE_RECURRING = 2, NON_RECURRING = 3;
    }
    public static class PricingPhase {
        private final int recurrenceMode;
        private final String formattedPrice;
        public PricingPhase(int recurrenceMode, String formattedPrice) {
            this.recurrenceMode = recurrenceMode; this.formattedPrice = formattedPrice;
        }
        public int getRecurrenceMode() { return recurrenceMode; }
        public String getFormattedPrice() { return formattedPrice; }
    }
    public static class PricingPhases {
        private final List<PricingPhase> list;
        public PricingPhases(List<PricingPhase> list) { this.list = list; }
        public List<PricingPhase> getPricingPhaseList() { return list; }
    }
    public static class SubscriptionOfferDetails {
        private final String basePlanId, offerId, offerToken;
        private final InstallmentPlanDetails installment;
        private final PricingPhases phases;
        public SubscriptionOfferDetails(String basePlanId, String offerId, String offerToken,
                                        InstallmentPlanDetails installment, PricingPhases phases) {
            this.basePlanId = basePlanId; this.offerId = offerId; this.offerToken = offerToken;
            this.installment = installment; this.phases = phases;
        }
        public String getBasePlanId() { return basePlanId; }
        public String getOfferId() { return offerId; }
        public String getOfferToken() { return offerToken; }
        public InstallmentPlanDetails getInstallmentPlanDetails() { return installment; }
        public PricingPhases getPricingPhases() { return phases; }
    }
}
`),
		writeStub("com/android/billingclient/api/BillingFlowParams.java", `package com.android.billingclient.api;
import java.util.List;
public class BillingFlowParams {
    public final List<ProductDetailsParams> productDetailsParamsList;
    BillingFlowParams(List<ProductDetailsParams> list) { this.productDetailsParamsList = list; }
    public static Builder newBuilder() { return new Builder(); }
    public static class Builder {
        private List<ProductDetailsParams> list;
        public Builder setProductDetailsParamsList(List<ProductDetailsParams> list) { this.list = list; return this; }
        public BillingFlowParams build() { return new BillingFlowParams(list); }
    }
    public static class ProductDetailsParams {
        public final ProductDetails productDetails;
        public final String offerToken;
        ProductDetailsParams(ProductDetails details, String token) { this.productDetails = details; this.offerToken = token; }
        public static Builder newBuilder() { return new Builder(); }
        public static class Builder {
            private ProductDetails details;
            private String token;
            public Builder setProductDetails(ProductDetails d) { this.details = d; return this; }
            public Builder setOfferToken(String t) { this.token = t; return this; }
            public ProductDetailsParams build() { return new ProductDetailsParams(details, token); }
        }
    }
}
`),
		writeStub("com/android/billingclient/api/QueryPurchasesParams.java", `package com.android.billingclient.api;
public class QueryPurchasesParams {
    public final String type;
    QueryPurchasesParams(String type) { this.type = type; }
    public static Builder newBuilder() { return new Builder(); }
    public static class Builder {
        private String type;
        public Builder setProductType(String type) { this.type = type; return this; }
        public QueryPurchasesParams build() { return new QueryPurchasesParams(type); }
    }
}
`),
		writeStub("com/android/billingclient/api/PurchasesResponseListener.java", `package com.android.billingclient.api;
import java.util.List;
public interface PurchasesResponseListener {
    void onQueryPurchasesResponse(BillingResult result, List<Purchase> purchases);
}
`),
		writeStub("com/android/billingclient/api/Purchase.java", `package com.android.billingclient.api;
import java.util.List;
public class Purchase {
    public static class PurchaseState {
        public static final int UNSPECIFIED_STATE = 0, PURCHASED = 1, PENDING = 2;
    }
    public static class Product {
        private final String id;
        private final int qty;
        private final Boolean autoRenewing;
        public Product(String id, int qty, Boolean autoRenewing) { this.id = id; this.qty = qty; this.autoRenewing = autoRenewing; }
        public String getProductId() { return id; }
        public int getQuantity() { return qty; }
        public Boolean isAutoRenewing() { return autoRenewing; }
    }
    private final String pkg, token, originalJson, signature;
    private final int state;
    private final long time;
    private final boolean acknowledged;
    private final List<Product> products;
    public Purchase(String pkg, String token, int state, long time, boolean acknowledged,
                    String originalJson, String signature, List<Product> products) {
        this.pkg = pkg; this.token = token; this.state = state; this.time = time;
        this.acknowledged = acknowledged; this.originalJson = originalJson; this.signature = signature;
        this.products = products;
    }
    public List<Product> getProductsList() { return products; }
    public String getPackageName() { return pkg; }
    public String getPurchaseToken() { return token; }
    public int getPurchaseState() { return state; }
    public long getPurchaseTime() { return time; }
    public boolean isAcknowledged() { return acknowledged; }
    public String getOriginalJson() { return originalJson; }
    public String getSignature() { return signature; }
}
`),
		writeStub("com/android/billingclient/api/AcknowledgePurchaseParams.java", `package com.android.billingclient.api;
public class AcknowledgePurchaseParams {
    public final String token;
    AcknowledgePurchaseParams(String token) { this.token = token; }
    public static Builder newBuilder() { return new Builder(); }
    public static class Builder {
        private String token;
        public Builder setPurchaseToken(String token) { this.token = token; return this; }
        public AcknowledgePurchaseParams build() { return new AcknowledgePurchaseParams(token); }
    }
}
`),
		writeStub("com/android/billingclient/api/AcknowledgePurchaseResponseListener.java", `package com.android.billingclient.api;
public interface AcknowledgePurchaseResponseListener {
    void onAcknowledgePurchaseResponse(BillingResult result);
}
`),
		writeStub("com/android/billingclient/api/BillingClient.java", `package com.android.billingclient.api;
import java.util.*;
import java.util.function.BiFunction;
public class BillingClient {
    public static class ProductType {
        public static final String INAPP = "inapp";
        public static final String SUBS = "subs";
    }
    public static class BillingResponseCode {
        public static final int OK = 0, USER_CANCELED = 1, BILLING_UNAVAILABLE = 3,
                FEATURE_NOT_SUPPORTED = -2, ITEM_ALREADY_OWNED = 7, ERROR = 6;
    }
    public static class Stub {
        public static List<ProductDetails> inappProducts = Collections.emptyList();
        public static List<ProductDetails> subsProducts = Collections.emptyList();
        public static List<Purchase> inappPurchases = Collections.emptyList();
        public static List<Purchase> subsPurchases = Collections.emptyList();
        public static int inappQueryCode = BillingResponseCode.OK;
        public static int subsQueryCode = BillingResponseCode.OK;
        public static int subsDetailsCode = BillingResponseCode.OK;
        public static List<String> queriedProductTypes = new ArrayList<>();
        public static List<String> queriedOwnershipTypes = new ArrayList<>();
        public static List<String> ackTokens = new ArrayList<>();
        public static int connectCount, launchCount, endCount;
        public static BiFunction<BillingClient, BillingFlowParams, BillingResult> onLaunch;
        public static java.util.function.Consumer<Runnable> detailsCallback = Runnable::run;
        public static void reset() {
            inappProducts = Collections.emptyList();
            subsProducts = Collections.emptyList();
            inappPurchases = Collections.emptyList();
            subsPurchases = Collections.emptyList();
            inappQueryCode = BillingResponseCode.OK;
            subsQueryCode = BillingResponseCode.OK;
            subsDetailsCode = BillingResponseCode.OK;
            queriedProductTypes = new ArrayList<>();
            queriedOwnershipTypes = new ArrayList<>();
            ackTokens = new ArrayList<>();
            connectCount = 0; launchCount = 0; endCount = 0;
            onLaunch = null;
            detailsCallback = Runnable::run;
        }
    }
    public final PurchasesUpdatedListener listener;
    BillingClient(PurchasesUpdatedListener listener) { this.listener = listener; }
    public static Builder newBuilder(Object context) { return new Builder(); }
    public static class Builder {
        private PurchasesUpdatedListener listener;
        public Builder setListener(PurchasesUpdatedListener l) { this.listener = l; return this; }
        public Builder enablePendingPurchases(PendingPurchasesParams p) { return this; }
        public BillingClient build() { return new BillingClient(listener); }
    }
    public void startConnection(BillingClientStateListener l) {
        Stub.connectCount++;
        l.onBillingSetupFinished(new BillingResult(BillingResponseCode.OK));
    }
    public void queryProductDetailsAsync(QueryProductDetailsParams params, ProductDetailsResponseListener l) {
        String type = params.products.get(0).type;
        Stub.queriedProductTypes.add(type);
        Set<String> wanted = new HashSet<>();
        for (QueryProductDetailsParams.Product p : params.products) wanted.add(p.id);
        List<ProductDetails> source = ProductType.INAPP.equals(type) ? Stub.inappProducts : Stub.subsProducts;
        List<ProductDetails> matched = new ArrayList<>();
        for (ProductDetails d : source) if (wanted.contains(d.getProductId())) matched.add(d);
        int code = ProductType.INAPP.equals(type) ? BillingResponseCode.OK : Stub.subsDetailsCode;
        Stub.detailsCallback.accept(() -> l.onProductDetailsResponse(new BillingResult(code), new QueryProductDetailsResult(matched)));
    }
    public BillingResult launchBillingFlow(Object activity, BillingFlowParams params) {
        Stub.launchCount++;
        if (Stub.onLaunch != null) return Stub.onLaunch.apply(this, params);
        return new BillingResult(BillingResponseCode.ERROR);
    }
    public void queryPurchasesAsync(QueryPurchasesParams params, PurchasesResponseListener l) {
        Stub.queriedOwnershipTypes.add(params.type);
        boolean isInapp = ProductType.INAPP.equals(params.type);
        int code = isInapp ? Stub.inappQueryCode : Stub.subsQueryCode;
        List<Purchase> source = isInapp ? Stub.inappPurchases : Stub.subsPurchases;
        l.onQueryPurchasesResponse(new BillingResult(code), code == BillingResponseCode.OK ? source : Collections.emptyList());
    }
    public void acknowledgePurchase(AcknowledgePurchaseParams params, AcknowledgePurchaseResponseListener l) {
        Stub.ackTokens.add(params.token);
        l.onAcknowledgePurchaseResponse(new BillingResult(BillingResponseCode.OK));
    }
    public void endConnection() { Stub.endCount++; }
}
`),
	}
	if err := os.MkdirAll(classes, 0o700); err != nil {
		t.Fatal(err)
	}
	androidDir := filepath.Join("..", "..", "render", "android")
	billingDir := filepath.Join(androidDir, "billing")
	compileArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-d", classes}, stubFiles...)
	compileArgs = append(compileArgs,
		filepath.Join(androidDir, "IAP.java"),
		filepath.Join(billingDir, "PlayPurchaseVerifier.java"),
		filepath.Join(billingDir, "PlayPurchaseFlow.java"),
		filepath.Join(billingDir, "PlayBilling.java"),
		filepath.Join("testdata", "PlayBillingAdapterTest.java"),
	)
	if output, err := exec.Command(javac, compileArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compile PlayBilling with Billing Library stubs: %v\n%s", err, output)
	}
	var wire bytes.Buffer
	for _, scenario := range []string{"expired", "legacy", "mixed"} {
		t.Run(scenario, func(t *testing.T) {
			output, err := exec.Command(java, "-classpath", classes, "dev.gofastr.nativeui.PlayBillingAdapterTest", scenario).CombinedOutput()
			if err != nil {
				t.Fatalf("run PlayBillingAdapterTest: %v\n%s", err, output)
			}
			wire.Write(output)
		})
	}
	if t.Failed() {
		return
	}

	// Verify every wire JSON emitted by PlayBilling.java passes Go's device/iap.Request.Accept
	// and never leaks raw purchase tokens or receipts.
	output := wire.String()
	if strings.Contains(output, "secret-inapp-token-value") || strings.Contains(output, "secret-sub-token-value") {
		t.Fatalf("raw purchase token leaked into wire output:\n%s", output)
	}
	observed := map[string]nativeui.ServiceResult{}
	for _, line := range strings.Split(strings.TrimSpace(output), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "WIRE|") {
			continue
		}
		parts := strings.SplitN(line, "|", 3)
		if len(parts) != 3 {
			t.Fatalf("malformed wire line %q", line)
		}
		var res nativeui.ServiceResult
		if err := json.Unmarshal([]byte(parts[2]), &res); err != nil {
			t.Fatalf("%s: unmarshal %s: %v", parts[1], parts[2], err)
		}
		observed[parts[1]] = res
	}

	checkWire := func(tag string, req iap.Request, wantStatus nativeui.EffectStatus, inspect func(nativeui.ServiceResult)) {
		t.Helper()
		res, ok := observed[tag]
		if !ok {
			t.Fatalf("missing wire output for %s", tag)
		}
		if res.Status != wantStatus {
			t.Fatalf("%s: status = %q, want %q (message=%q)", tag, res.Status, wantStatus, res.Message)
		}
		if wantStatus == nativeui.EffectCompleted {
			if res.IAP == nil {
				t.Fatalf("%s: missing IAP payload", tag)
			}
			if err := req.Accept(*res.IAP); err != nil {
				t.Fatalf("%s: device/iap.Request.Accept rejected PlayBilling wire output: %v (payload=%+v)", tag, err, *res.IAP)
			}
		} else if res.IAP != nil {
			t.Fatalf("%s: non-completed result carried IAP payload", tag)
		}
		if inspect != nil {
			inspect(res)
		}
	}

	checkWire("products", iap.Request{Operation: iap.Products, ProductIDs: []string{"demo.unlock", "demo.monthly", "demo.broken", "demo.annual", "demo.unlisted"}},
		nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
			if len(res.IAP.Products) != 2 {
				t.Fatalf("products len = %d, want 2: %+v", len(res.IAP.Products), res.IAP.Products)
			}
			if res.IAP.Products[0].ID != "demo.unlock" || res.IAP.Products[0].Type != iap.NonConsumable || res.IAP.Products[0].DisplayPrice != "$2.99" {
				t.Fatalf("unexpected INAPP product: %+v", res.IAP.Products[0])
			}
			if res.IAP.Products[1].ID != "demo.monthly" || res.IAP.Products[1].Type != iap.AutoRenewable || res.IAP.Products[1].DisplayPrice != "$4.99" {
				t.Fatalf("unexpected SUBS product: %+v", res.IAP.Products[1])
			}
		})
	checkWire("purchase_sub", iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if res.IAP.PurchaseState != iap.Purchased || res.IAP.Transaction == nil || res.IAP.Transaction.Type != iap.AutoRenewable {
			t.Fatalf("unexpected subscription purchase result: %+v", res.IAP)
		}
	})
	checkWire("purchase_sub_pending", iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if res.IAP.PurchaseState != iap.Pending || res.IAP.Transaction != nil {
			t.Fatalf("unexpected pending subscription result: %+v", res.IAP)
		}
	})
	checkWire("purchase_sub_cancelled", iap.Request{Operation: iap.Purchase, ProductID: "demo.monthly"}, nativeui.EffectCancelled, nil)
	checkWire("entitlements", iap.Request{Operation: iap.Entitlements}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if len(res.IAP.Transactions) != 2 {
			t.Fatalf("entitlements len = %d, want 2: %+v", len(res.IAP.Transactions), res.IAP.Transactions)
		}
		if res.IAP.Transactions[0].Type != iap.NonConsumable || res.IAP.Transactions[1].Type != iap.AutoRenewable {
			t.Fatalf("unexpected entitlement types: %+v", res.IAP.Transactions)
		}
	})
	checkWire("sub_status_renewing", iap.Request{Operation: iap.SubscriptionStatus, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if len(res.IAP.Subscriptions) != 1 || res.IAP.Subscriptions[0].State != iap.Subscribed || !res.IAP.Subscriptions[0].AutoRenews {
			t.Fatalf("unexpected renewing subscriptionStatus: %+v", res.IAP.Subscriptions)
		}
	})
	checkWire("sub_status_nonrenewing", iap.Request{Operation: iap.SubscriptionStatus, ProductID: "demo.monthly"}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if len(res.IAP.Subscriptions) != 1 || res.IAP.Subscriptions[0].State != iap.Subscribed || res.IAP.Subscriptions[0].AutoRenews {
			t.Fatalf("unexpected non-renewing subscriptionStatus: %+v", res.IAP.Subscriptions)
		}
	})
	for _, tag := range []string{"sub_status_pending", "sub_status_unowned", "sub_status_unknown"} {
		productID := "demo.monthly"
		if tag == "sub_status_unowned" {
			productID = "demo.annual"
		} else if tag == "sub_status_unknown" {
			productID = "demo.unlisted"
		}
		checkWire(tag, iap.Request{Operation: iap.SubscriptionStatus, ProductID: productID}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
			if len(res.IAP.Subscriptions) != 0 {
				t.Fatalf("%s: expected empty subscriptions, got %+v", tag, res.IAP.Subscriptions)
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
	checkWire("products_inapp_only", iap.Request{Operation: iap.Products, ProductIDs: []string{"demo.unlock"}}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if len(res.IAP.Products) != 1 || res.IAP.Products[0].ID != "demo.unlock" || res.IAP.Products[0].Type != iap.NonConsumable {
			t.Fatalf("unexpected one-time product lookup: %+v", res.IAP.Products)
		}
	})
	checkWire("legacy_products", iap.Request{Operation: iap.Products, ProductIDs: []string{"demo.unlock"}}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if len(res.IAP.Products) != 1 || res.IAP.Products[0].ID != "demo.unlock" || res.IAP.Products[0].Type != iap.NonConsumable {
			t.Fatalf("unexpected legacy product lookup: %+v", res.IAP.Products)
		}
	})
	checkWire("legacy_purchase", iap.Request{Operation: iap.Purchase, ProductID: "demo.unlock"}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if res.IAP.PurchaseState != iap.Purchased || res.IAP.Transaction == nil || res.IAP.Transaction.Type != iap.NonConsumable {
			t.Fatalf("unexpected legacy purchase: %+v", res.IAP)
		}
	})
	legacyTxID := observed["legacy_purchase"].IAP.Transaction.ID
	checkWire("legacy_entitlements", iap.Request{Operation: iap.Entitlements}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if len(res.IAP.Transactions) != 1 || res.IAP.Transactions[0].ID != legacyTxID {
			t.Fatalf("unexpected legacy entitlements: %+v", res.IAP.Transactions)
		}
	})
	checkWire("legacy_finish", iap.Request{Operation: iap.Finish, TransactionID: legacyTxID}, nativeui.EffectCompleted, nil)
	checkWire("legacy_sub_status", iap.Request{Operation: iap.SubscriptionStatus, ProductID: "demo.unlock"}, nativeui.EffectCompleted, func(res nativeui.ServiceResult) {
		if len(res.IAP.Subscriptions) != 0 {
			t.Fatalf("unexpected subscriptions for a one-time product: %+v", res.IAP.Subscriptions)
		}
	})
}
