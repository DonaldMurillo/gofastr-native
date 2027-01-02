package watch_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/watch"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

func TestIOSWatchCompileAgainstSDK(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "darwin" {
		t.Skip("iOS SDK compilation requires Xcode on macOS")
	}
	if _, err := swiftcheck.SDKPath("iphonesimulator"); err != nil {
		t.Skipf("iOS simulator SDK unavailable: %v", err)
	}
	dir := t.TempDir()
	def := watch.Definition()
	catalog := filepath.Join(dir, "WatchCatalog.swift")
	mustErr(t, os.WriteFile(catalog, []byte("func installWatch() {\n"+
		"    MobileServiceExtensions.install(["+def.Manifest.IOS.Factory+".self])\n"+
		"    GofastrWatch.activate()\n"+
		"    _ = GofastrWatch.deliverInboundMessage(topic: \"ping\", payload: \"\")\n"+
		"    GofastrWatch.teardown()\n"+
		"}\n"), 0o600))
	pre, err := swiftcheck.Prepare(t.Context(), t, swiftcheck.IOSSimulatorSpec(swiftcheck.SourcesFromFS(t, renderios.Sources)))
	mustErrf(t, err, "compile WatchConnectivity adapter with UIKit host")
	extras := append([]string{catalog}, def.Manifest.IOS.Sources...)
	if _, err := pre.CompileExtras(t.Context(), dir, true, nil, extras...); err != nil {
		t.Fatalf("compile WatchConnectivity adapter with UIKit host: %v", err)
	}
}
