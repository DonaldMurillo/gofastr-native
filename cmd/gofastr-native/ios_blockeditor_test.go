//gofastr:test-reads extension/blockeditor/

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const blockEditorPkg = "github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
const blockEditorBinding = "github.com/DonaldMurillo/gofastr-native/extension/blockeditor/blockeditorbind"

func TestIOSBlockEditorExtensionPackaging(t *testing.T) {
	t.Parallel()
	r := &runner{ctx: context.Background(), out: io.Discard}
	a, err := newApp(blockEditorPkg, "blockeditorapp", "dev.gofastr.blockeditorapp", "BlockEditor", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Renderer = "native"
	a.Extensions, err = discoverExtensions(r, a.PkgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !a.IOSBlockEditorBinding() {
		t.Fatal("IOSBlockEditorBinding() = false, want true")
	}
	if got := a.iosBindPackages(); !slices.Equal(got, []string{blockEditorPkg, iosFileBinding, blockEditorBinding}) {
		t.Fatalf("bindings = %v", got)
	}
	dir := filepath.Join(t.TempDir(), "host")
	sources, err := prepareIOSHost(r, a.forIOS(), dir)
	if err != nil {
		t.Fatal(err)
	}
	host, err := os.ReadFile(sources[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"GofastrBlockEditorComponent.bridge = IOSBlockEditorBridge(",
		"BlockeditorbindSave($0, $1, $2, $3)",
		"BlockeditorbindLeave($0, $1, $2, $3)",
		"BlockeditorbindCancel($0)",
	} {
		if !bytes.Contains(host, []byte(want)) {
			t.Errorf("native entry point omitted %s", want)
		}
	}
	catalog, err := os.ReadFile(filepath.Join(dir, "renderer", "GofastrCompiledExtensions.swift"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(catalog, []byte("MobileComponentExtensions.install([GofastrBlockEditorComponent.self])")) {
		t.Fatal("blockeditor factory missing from the catalog")
	}

	a.Renderer = "webview"
	if got := a.iosBindPackages(); !slices.Equal(got, []string{blockEditorPkg}) || a.IOSBlockEditorBinding() {
		t.Fatalf("WebView bindings = %v", got)
	}
}
