//gofastr:test-reads extension/rtc/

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

const rtcPkg = "github.com/DonaldMurillo/gofastr-native/extension/rtc"
const rtcBinding = "github.com/DonaldMurillo/gofastr-native/extension/rtc/rtcbind"

func TestIOSRTCExtensionPackaging(t *testing.T) {
	t.Parallel()
	r := &runner{ctx: context.Background(), out: io.Discard}
	a, err := newApp(rtcPkg, "rtcapp", "dev.gofastr.rtcapp", "RTCStage", "")
	if err != nil {
		t.Fatal(err)
	}
	a.Renderer = "native"
	a.Extensions, err = discoverExtensions(r, a.PkgPath)
	if err != nil {
		t.Fatal(err)
	}
	if !a.IOSRTCBinding() {
		t.Fatal("IOSRTCBinding() = false, want true")
	}
	if got := a.iosBindPackages(); !slices.Equal(got, []string{rtcPkg, iosFileBinding, rtcBinding}) {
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
		"GofastrRTCComponent.bridge = IOSRTCBridge(",
		"RtcbindConnect($0)",
		"RtcbindSend($0, $1)",
		"RtcbindPoll($0)",
		"RtcbindClose($0)",
	} {
		if !bytes.Contains(host, []byte(want)) {
			t.Errorf("native entry point omitted %s", want)
		}
	}
	catalog, err := os.ReadFile(filepath.Join(dir, "renderer", "GofastrCompiledExtensions.swift"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(catalog, []byte("MobileComponentExtensions.install([GofastrRTCComponent.self])")) {
		t.Fatal("rtc factory missing from the catalog")
	}

	a.Renderer = "webview"
	if got := a.iosBindPackages(); !slices.Equal(got, []string{rtcPkg}) || a.IOSRTCBinding() {
		t.Fatalf("WebView bindings = %v", got)
	}
}
