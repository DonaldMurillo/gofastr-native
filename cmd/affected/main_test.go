package main

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"
)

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
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer

	// Editing a render/ios Swift file must select render/ios, extension/camera,
	// extension/canvas, extension/medialibrary, cmd/gofastr-native, and internal/repocheck.
	pkgs, err := compute(options{
		root:   root,
		files:  []string{"render/ios/GofastrNative.swift"},
		format: "dir",
		stderr: &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"./render/ios",
		"./extension/camera",
		"./extension/canvas",
		"./extension/medialibrary",
		"./cmd/gofastr-native",
		"./internal/repocheck",
	} {
		if !slices.Contains(pkgs, want) {
			t.Errorf("expected %s to be affected by render/ios/GofastrNative.swift; got %v", want, pkgs)
		}
	}
	// Editing a Swift file in render/ios must NOT select unrelated packages like render/macos.
	if slices.Contains(pkgs, "./render/macos") {
		t.Errorf("did not expect ./render/macos to be affected by render/ios/GofastrNative.swift")
	}

	// Editing ViewTree.java / GofastrViewTreeControls.swift / webview.js must select nativeui.
	for _, f := range []string{
		"render/android/ViewTree.java",
		"render/ios/GofastrViewTreeControls.swift",
		"render/webview/webview.js",
	} {
		got, err := compute(options{root: root, files: []string{f}, format: "dir", stderr: &stderr})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(got, "./nativeui") {
			t.Errorf("expected ./nativeui to be affected by %s; got %v", f, got)
		}
		if !slices.Contains(got, "./cmd/gofastr-native") {
			t.Errorf("expected ./cmd/gofastr-native to be affected by %s; got %v", f, got)
		}
	}

	// Editing ocr.png must select render/desktop (and render/windows on windows).
	ocrPkgs, err := compute(options{
		root:   root,
		files:  []string{"examples/gallery/gallery/testdata/ocr.png"},
		format: "dir",
		stderr: &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ocrPkgs, "./render/desktop") {
		t.Errorf("expected ./render/desktop to be affected by ocr.png; got %v", ocrPkgs)
	}

	// Scaffold-imported packages must select cmd/gofastr-native.
	for _, f := range []string{
		"nativeui/nativeuitest/session.go",
		"browsersim/sim.go",
		"mobilehost/host.go",
	} {
		got, err := compute(options{root: root, files: []string{f}, format: "dir", stderr: &stderr})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(got, "./cmd/gofastr-native") {
			t.Errorf("expected ./cmd/gofastr-native to be affected by %s; got %v", f, got)
		}
	}

	// Editing any sibling under examples/notes/ must select examples/notes/notesnative.
	for _, f := range []string{
		"examples/notes/notesmobile/main.go",
		"examples/notes/README.md",
	} {
		got, err := compute(options{root: root, files: []string{f}, format: "dir", stderr: &stderr})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(got, "./examples/notes/notesnative") {
			t.Errorf("expected ./examples/notes/notesnative to be affected by %s; got %v", f, got)
		}
	}

	// Editing a docs-only file must still select internal/repocheck, and not render/ios.
	docPkgs, err := compute(options{
		root:   root,
		files:  []string{"docs/README.md"},
		format: "dir",
		stderr: &stderr,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(docPkgs, "./internal/repocheck") {
		t.Errorf("expected ./internal/repocheck on docs edit; got %v", docPkgs)
	}
	if slices.Contains(docPkgs, "./render/ios") {
		t.Errorf("did not expect ./render/ios on docs edit; got %v", docPkgs)
	}
}
