package transfers_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/transfers"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSManifestAndEmbeddedSource(t *testing.T) {
	t.Parallel()
	def := transfers.Definition()
	ios := def.Manifest.IOS
	if ios.Factory != "GofastrTransfers" || !slices.Equal(ios.Sources, []string{"GofastrTransfers.swift"}) ||
		!slices.Equal(def.Manifest.Capabilities, []string{transfers.Name}) {
		t.Fatalf("unexpected iOS manifest: %+v", def.Manifest)
	}
	source, err := def.Assets.ReadFile(ios.Sources[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(source, []byte(ios.Factory+": MobileServiceExtensionFactory")) ||
		!bytes.Contains(source, []byte(`static let name = "`+transfers.Name+`"`)) {
		t.Fatal("embedded service factory does not match the manifest")
	}
}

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
		if err := os.WriteFile(path, src, 0o600); err != nil {
			t.Fatal(err)
		}
		extras = append(extras, path)
	}
	def := transfers.Definition()
	for _, name := range def.Manifest.IOS.Sources {
		source, err := def.Assets.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		write(name, source)
	}
	write("Registration.swift", []byte("func registerTransfers() { MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self]) }"))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSDeviceSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	if err != nil {
		t.Fatalf("compile transfer extension with UIKit host: %v", err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	result, err := transfers.DecodeResult(string(raw))
	if err != nil {
		t.Fatalf("decode restored Swift status: %v", err)
	}
	if err := (transfers.Request{Operation: transfers.Status}).Accept(result); err != nil {
		t.Fatalf("accept restored Swift status: %v", err)
	}
}
