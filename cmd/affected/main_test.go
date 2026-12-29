package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func TestNoVCSStamp(t *testing.T) {
	if got := noVCSStamp(""); got != "-buildvcs=false" {
		t.Fatalf("empty: got %q", got)
	}
	if got := noVCSStamp("-mod=readonly"); got != "-mod=readonly -buildvcs=false" {
		t.Fatalf("mod=readonly: got %q", got)
	}
	if got := noVCSStamp("-mod=readonly -buildvcs=true"); got != "-mod=readonly -buildvcs=true" {
		t.Fatalf("explicit buildvcs: got %q", got)
	}
}

func TestReadPattern(t *testing.T) {
	cases := []struct {
		pat  string
		path string
		want bool
	}{
		{"**", "anything/at/all.md", true},
		{"render/ios/", "render/ios/GofastrNative.swift", true},
		{"render/ios/", "render/ios/sub/file.swift", true},
		{"render/ios/", "render/macos/GofastrMac.swift", false},
		{"nativeui/testdata/text_input_fit.json", "nativeui/testdata/text_input_fit.json", true},
		{"nativeui/testdata/text_input_fit.json", "nativeui/testdata/other.json", false},
	}
	for _, tc := range cases {
		re, err := readPattern(tc.pat)
		if err != nil {
			t.Fatalf("readPattern(%q): %v", tc.pat, err)
		}
		if got := re.MatchString(tc.path); got != tc.want {
			t.Errorf("pattern %q vs %q: got %v, want %v", tc.pat, tc.path, got, tc.want)
		}
	}
}

func TestAffectedSelectionRepo(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	mustErr(t, err)
	var stderr bytes.Buffer
	pkgs, err := compute(options{root: root, files: []string{"render/ios/GofastrNative.swift"}, format: "dir", stderr: &stderr})
	mustErr(t, err)
	for _, want := range []string{
		"./render/ios",
		"./extension/camera",
		"./extension/canvas",
		"./extension/medialibrary",
		"./cmd/gofastr-native",
		"./internal/repocheck",
	} {
		mustErrLogIf(t, !slices.Contains(pkgs, want), "expected %s to be affected by render/ios/GofastrNative.swift; got %v", want, pkgs)
	}
	mustErrLogIf(t, slices.Contains(pkgs, "./render/macos"), "did not expect ./render/macos to be affected by render/ios/GofastrNative.swift")
	for _, f := range []string{
		"render/android/ViewTree.java",
		"render/ios/GofastrViewTreeControls.swift",
		"render/webview/webview.js",
	} {
		got, err := compute(options{root: root, files: []string{f}, format: "dir", stderr: &stderr})
		mustErr(t, err)
		mustErrLogIf(t, !slices.Contains(got, "./nativeui"), "expected ./nativeui to be affected by %s; got %v", f, got)
		mustErrLogIf(t, !slices.Contains(got, "./cmd/gofastr-native"), "expected ./cmd/gofastr-native to be affected by %s; got %v", f, got)
	}
	ocrPkgs, err := compute(options{root: root, files: []string{"examples/gallery/gallery/testdata/ocr.png"}, format: "dir", stderr: &stderr})
	mustErr(t, err)
	mustErrLogIf(t, !slices.Contains(ocrPkgs, "./render/desktop"), "expected ./render/desktop to be affected by ocr.png; got %v", ocrPkgs)
	for _, f := range []string{
		"nativeui/nativeuitest/session.go",
		"browsersim/sim.go",
		"mobilehost/host.go",
	} {
		got, err := compute(options{root: root, files: []string{f}, format: "dir", stderr: &stderr})
		mustErr(t, err)
		mustErrLogIf(t, !slices.Contains(got, "./cmd/gofastr-native"), "expected ./cmd/gofastr-native to be affected by %s; got %v", f, got)
	}
	for _, f := range []string{
		"examples/notes/notesmobile/main.go",
		"examples/notes/README.md",
	} {
		got, err := compute(options{root: root, files: []string{f}, format: "dir", stderr: &stderr})
		mustErr(t, err)
		mustErrLogIf(t, !slices.Contains(got, "./examples/notes/notesnative"), "expected ./examples/notes/notesnative to be affected by %s; got %v", f, got)
	}
	docPkgs, err := compute(options{root: root, files: []string{"docs/README.md"}, format: "dir", stderr: &stderr})
	mustErr(t, err)
	mustErrLogIf(t, !slices.Contains(docPkgs, "./internal/repocheck"), "expected ./internal/repocheck on docs edit; got %v", docPkgs)
	mustErrLogIf(t, slices.Contains(docPkgs, "./render/ios"), "did not expect ./render/ios on docs edit; got %v", docPkgs)
}

func TestCoreTestInputsWidenSelection(t *testing.T) {
	for _, file := range []string{"Makefile", "scripts/coverage-floors.sh"} {
		if widensToAll([]string{file}, nil) != file {
			t.Errorf("changes to %s must exercise the complete package selection", file)
		}
	}
}
