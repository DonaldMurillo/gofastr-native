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
)

func TestReadPlayBillingConfig(t *testing.T) {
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
	excess := make([]string, iap.MaxProductIDs+1)
	for i := range excess {
		excess[i] = fmt.Sprintf("demo.item_%d", i)
	}
	for _, test := range []struct {
		name, key string
		products  []string
		padding   string
		wantError string
	}{
		{name: "valid", key: key, products: products},
		{name: "quote", key: key, products: []string{`demo."unlock`}, wantError: "invalid or duplicate"},
		{name: "backslash", key: key, products: []string{`demo.\unlock`}, wantError: "invalid or duplicate"},
		{name: "uppercase", key: key, products: []string{"demo.Unlock"}, wantError: "invalid or duplicate"},
		{name: "duplicate", key: key, products: []string{"demo.unlock", "demo.unlock"}, wantError: "invalid or duplicate"},
		{name: "empty catalog", key: key, wantError: "must contain"},
		{name: "too many products", key: key, products: excess, wantError: "must contain"},
		{name: "non RSA key", key: encodeKey(make(ed25519.PublicKey, ed25519.PublicKeySize)), products: products, wantError: "2048-bit RSA"},
		{name: "short RSA key", key: encodeKey(rsaKey(1024)), products: products, wantError: "2048-bit RSA"},
		{name: "invalid Base64", key: "invalid base64", products: products, wantError: "Base64"},
		{name: "oversized file", key: key, products: products, padding: strings.Repeat(" ", 16<<10), wantError: "at most 16 KiB"},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "catalog.json")
			data, err := json.Marshal(playBillingConfig{LicenseKey: test.key, Products: test.products})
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
			} else if err != nil || config.LicenseKey != key || !slices.Equal(config.Products, products) {
				t.Fatalf("valid configuration rejected or changed: %v", err)
			}
		})
	}
}

func TestAndroidPlayBillingFakeClient(t *testing.T) {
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
		extract(adapter, "private List<Owned> purchases(", "private static Code response(")
	fixture = strings.Replace(fixture, "// Adapter guards", guards, 1)
	verifier := readBillingTestFile(t, filepath.Join(dir, "PlayPurchaseVerifier.java"))
	runAndroidJavaFixture(t, "PlayBillingGuards", fixture+"\n"+extract(verifier, "final class PlayPurchaseVerifier", ""))
}

func TestAndroidPlayBillingOptIn(t *testing.T) {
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
	_, activity, sources = render(base)
	if !strings.Contains(activity, "PlayBilling.create") || !strings.Contains(activity, `"demo.unlock"`) {
		t.Fatal("opt-in activity did not wire the configured adapter")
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
