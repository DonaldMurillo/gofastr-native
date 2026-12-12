package wallet_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/wallet"
)

func TestIOSWalletAssetsAndCodes(t *testing.T) {
	def := mustDefinition(t, validConfig())
	if !slices.Equal(def.Manifest.IOS.Sources, []string{"GofastrWallet.swift"}) {
		t.Fatalf("unexpected iOS sources: %v", def.Manifest.IOS.Sources)
	}
	source, err := def.Assets.ReadFile("GofastrWallet.swift")
	if err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile("GofastrWallet.swift")
	if err != nil || !bytes.Equal(source, disk) {
		t.Fatalf("embedded wallet adapter differs from source: %v", err)
	}
	// Compare every assigned and unassigned code, including exponents.
	tables := regexp.MustCompile(`(?s)([023]: )?codes\("""(.*?)"""`).FindAllSubmatch(source, -1)
	if len(tables) != 4 {
		t.Fatalf("expected country and three currency tables, got %d", len(tables))
	}
	codes := map[string]int{}
	for _, table := range tables {
		exp := -1
		if len(table[1]) > 0 {
			exp = int(table[1][0] - '0')
		}
		for _, code := range strings.Fields(string(table[2])) {
			if _, exists := codes[code]; exists {
				t.Fatalf("duplicate Swift code %q", code)
			}
			codes[code] = exp
		}
	}
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, a := range letters {
		for _, b := range letters {
			country := string([]rune{a, b})
			if exp, ok := codes[country]; ok != wallet.ValidCountryCode(country) || ok && exp != -1 {
				t.Errorf("country mismatch for %s", country)
			}
			for _, c := range letters {
				currency := country + string(c)
				want, valid := wallet.CurrencyMinorUnits(currency)
				if exp, ok := codes[currency]; ok != valid || exp != want {
					t.Errorf("currency mismatch for %s", currency)
				}
			}
		}
	}
}

// Exercise the same original token bytes in the Swift processor gate and
// in Go's token-bearing (Google Pay) result. Apple Pay never returns a token.
var invalidWalletTokens = []string{
	`{"data":"opaque",}`, `{"data":[{"a":1}, ]}`,
	`{"x":/*comment*/1}`, `//comment` + "\n{}", "junk{}", "{}junk", "{}{}",
	"\uFEFF{}", "{}\u00a0", `{"x":01}`, `{"x":1.}`, `{"x":NaN}`,
}

func TestIOSWalletResultContract(t *testing.T) {
	for _, token := range invalidWalletTokens {
		raw, err := json.Marshal(wallet.Result{Operation: wallet.Pay, Payment: &wallet.PaymentResult{
			Provider: wallet.ProviderGooglePay, Network: wallet.NetworkVisa, TokenJSON: token,
		}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wallet.ParseResult(string(raw)); err == nil {
			t.Errorf("accepted malformed token %q", token)
		}
	}
	approved := wallet.PaymentResult{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true}
	if err := validPay().Accept(wallet.Result{Operation: wallet.Pay, Payment: &approved}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []wallet.PaymentResult{
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa},
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, TokenJSON: "{}"},
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true, TokenJSON: "{}"},
		{Provider: wallet.ProviderApplePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true, Last4: "1234"},
		{Provider: wallet.ProviderGooglePay, Network: wallet.NetworkVisa, ProcessorAuthorized: true, TokenJSON: "{}"},
	} {
		if err := validPay().Accept(wallet.Result{Operation: wallet.Pay, Payment: &p}); err == nil {
			t.Errorf("accepted ambiguous payment %v", p)
		}
	}
}

func TestIOSWalletSwiftPolicyAndCallbacks(t *testing.T) {
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler unavailable")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "wallet")
	// Compile the real factory dispatch with the fixture's UIKit stand-ins.
	registry, err := os.ReadFile("../../render/ios/GofastrServiceExtensions.swift")
	if err != nil {
		t.Fatal(err)
	}
	source := strings.ReplaceAll(string(registry), "\r\n", "\n")
	source = strings.Replace(source, "#if canImport(UIKit)\nimport UIKit", "#if true", 1)
	factory := filepath.Join(dir, "ServiceExtensions.swift")
	if err := os.WriteFile(factory, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command(swiftc, "GofastrWallet.swift", factory,
		"testdata/WalletFixtures.swift", "testdata/main.swift", "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift wallet checks: %v\n%s", err, output)
	}
	// Drive the adapter with wire payloads produced by the Go API and check
	// its exact completed payloads through the Go acceptance policy.
	cmd := exec.Command(binary)
	for _, req := range []wallet.Request{validCanPay(), validPay()} {
		op, err := wallet.Service(req)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Args = append(cmd.Args, op.Payload)
	}
	cmd.Args = append(cmd.Args, invalidWalletTokens...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Swift wallet checks: %v\n%s", err, output)
	}
	var replies []string
	if err := json.Unmarshal(output, &replies); err != nil || len(replies) != 2 {
		t.Fatalf("expected readiness and payment replies: %v", err)
	}
	for i, req := range []wallet.Request{validCanPay(), validPay()} {
		res, err := wallet.ParseResult(replies[i])
		if err != nil || req.Accept(res) != nil {
			t.Fatalf("invalid Swift %s reply", req.Operation)
		}
		if req.Operation == wallet.CanPay && (!res.IsReady() || res.Provider != wallet.ProviderApplePay) {
			t.Fatal("expected Apple Pay readiness")
		}
		if req.Operation == wallet.Pay && (res.Payment.Provider != wallet.ProviderApplePay ||
			res.Payment.Network != wallet.NetworkVisa || !res.Payment.ProcessorAuthorized ||
			res.Payment.TokenJSON != "" || res.Payment.Last4 != "" || strings.Contains(replies[i], "tokenJSON")) {
			t.Fatal("unexpected payment projection")
		}
	}
}

func TestIOSWalletSDKCompilation(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires macOS")
	}
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x86_64"
	}
	host, err := filepath.Glob("../../render/ios/*.swift")
	if err != nil || len(host) == 0 {
		t.Fatalf("locate UIKit sources: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "WalletCatalog.swift")
	def := mustDefinition(t, validConfig())
	if err := os.WriteFile(catalog, []byte("func installWallet() { MobileServiceExtensions.install(["+
		def.Manifest.IOS.Factory+".self]) }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--sdk", "iphonesimulator", "swiftc", "-parse-as-library", "-emit-module",
		"-module-name", "GofastrHost", "-emit-module-path", filepath.Join(dir, "GofastrHost.swiftmodule"),
		"-target", arch + "-apple-ios16.0-simulator", "-sdk", strings.TrimSpace(string(sdk)), catalog}
	args = append(args, host...)
	args = append(args, def.Manifest.IOS.Sources...)
	if output, err := exec.Command("xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile wallet with UIKit host: %v\n%s", err, output)
	}
}
