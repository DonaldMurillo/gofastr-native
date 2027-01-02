package transfers_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/transfers"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSTransfersCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS compilation requires macOS and Xcode")
	}
	if _, err := swiftcheck.SDKPath("iphoneos"); err != nil {
		t.Skipf("no iOS SDK: %v", err)
	}
	dir := t.TempDir()
	var extras []string
	write := func(name string, src []byte) {
		path := filepath.Join(dir, name)
		mustErr(t, os.WriteFile(path, src, 0o600))
		extras = append(extras, path)
	}
	def := transfers.Definition()
	for _, name := range def.Manifest.IOS.Sources {
		source, err := def.Assets.ReadFile(name)
		mustErr(t, err)
		write(name, source)
	}
	write("Registration.swift", []byte("func registerTransfers() { MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self]) }"))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile transfer extension with UIKit host")
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile transfer extension with UIKit host: %v", err)
	}
}

func TestIOSTransfersSwiftPolicy(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("executable Foundation checks require macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Swift toolchain unavailable")
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "checks")
	if out, err := exec.Command("xcrun", "--sdk", "macosx", "swiftc", "-parse-as-library", "-o", binary,
		"GofastrTransfers.swift", filepath.Join("testdata", "TransfersChecks.swift")).CombinedOutput(); err != nil {
		t.Fatalf("compile Swift policy checks: %v\n%s", err, out)
	}
	if out, err := exec.Command(binary, dir).CombinedOutput(); err != nil {
		t.Fatalf("run Swift policy checks: %v\n%s", err, out)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "status.json"))
	mustErr(t, err)
	result, err := transfers.DecodeResult(string(raw))
	mustErrf(t, err, "decode restored Swift status")
	mustErrf(t, (transfers.Request{Operation: transfers.Status}).Accept(result), "accept restored Swift status")
}
