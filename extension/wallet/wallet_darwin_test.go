package wallet_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/wallet"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSWalletSwiftPolicyAndCallbacks(t *testing.T) {
	t.Parallel()
	swiftc, err := exec.LookPath("swiftc")
	if err != nil {
		t.Skip("Swift compiler unavailable")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "wallet")
	registry, err := os.ReadFile("../../render/ios/GofastrServiceExtensions.swift")
	mustErr(t, err)
	source := strings.ReplaceAll(string(registry), "\r\n", "\n")
	source = strings.Replace(source, "#if canImport(UIKit)\nimport UIKit", "#if true", 1)
	factory := filepath.Join(dir, "ServiceExtensions.swift")
	mustErr(t, os.WriteFile(factory, []byte(source), 0600))
	if output, err := exec.Command(swiftc, "GofastrWallet.swift", factory,
		"testdata/WalletFixtures.swift", "testdata/main.swift", "-o", binary).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift wallet checks: %v\n%s", err, output)
	}
	cmd := exec.Command(binary)
	for _, req := range []wallet.Request{validCanPay(), validPay()} {
		op, err := wallet.Service(req)
		mustErr(t, err)
		cmd.Args = append(cmd.Args, op.Payload)
	}
	cmd.Args = append(cmd.Args, invalidWalletTokens...)
	output, err := cmd.CombinedOutput()
	mustErrIf(t, err != nil, "Swift wallet checks: %v\n%s", err, output)
	var replies []string
	if err := json.Unmarshal(output, &replies); err != nil || len(replies) != 2 {
		t.Fatalf("expected readiness and payment replies: %v", err)
	}
	for i, req := range []wallet.Request{validCanPay(), validPay()} {
		res, err := wallet.ParseResult(replies[i])
		if err != nil || req.Accept(res) != nil {
			t.Fatalf("invalid Swift %s reply", req.Operation)
		}
		mustErrIf(t, req.Operation == wallet.CanPay && (!res.IsReady() || res.Provider != wallet.ProviderApplePay), "expected Apple Pay readiness")
		mustErrIf(t, req.Operation == wallet.Pay && (res.Payment.Provider != wallet.ProviderApplePay || res.Payment.Network != wallet.NetworkVisa || !res.Payment.ProcessorAuthorized ||
			res.Payment.TokenJSON != "" || res.Payment.Last4 != "" || strings.Contains(replies[i], "tokenJSON")),
			"unexpected payment projection")
	}
}

func TestIOSWalletSDKCompilation(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires macOS")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	catalog := filepath.Join(dir, "WalletCatalog.swift")
	def := mustDefinition(t, validConfig())
	mustErr(t, os.WriteFile(catalog, []byte("func installWallet() { MobileServiceExtensions.install(["+
		def.Manifest.IOS.Factory+".self]) }\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile wallet with UIKit host")
	extras := append([]string{catalog}, def.Manifest.IOS.Sources...)
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile wallet with UIKit host: %v", err)
	}
}
