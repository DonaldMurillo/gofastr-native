package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestIOSPhotoLibraryPurposeInGeneratedHost(t *testing.T) {
	const pkg = "github.com/DonaldMurillo/gofastr-native/extension/medialibrary"
	r := &runner{ctx: context.Background(), out: io.Discard}
	extensions, err := discoverExtensions(r, pkg)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, option, want string
	}{
		{"picker only", "", ""},
		{"blank", "--photo-library-usage=  ", ""},
		{"browse", "--photo-library-usage=  Browse <albums> & photos.  ", "Browse &lt;albums&gt; &amp; photos."},
	} {
		t.Run(test.name, func(t *testing.T) {
			flags := registerBuildFlags(flag.NewFlagSet("build", flag.ContinueOnError))
			args := []string{"--platform", "ios-sim", "--renderer", "native", "--pkg", pkg}
			if test.option != "" {
				args = append(args, test.option)
			}
			if err := flags.fs.Parse(args); err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			if flags.validate("build", &stderr) != 0 {
				t.Fatal(stderr.String())
			}
			a, code := flags.resolveApp(r, &stderr)
			if code != 0 {
				t.Fatal(stderr.String())
			}
			a.Extensions = extensions
			out := t.TempDir()
			if _, err := prepareIOSHost(r, a.forIOS(), out); err != nil {
				t.Fatal(err)
			}
			catalog := readCaptureFile(t, filepath.Join(out, "renderer", "GofastrCompiledExtensions.swift"))
			if !bytes.Contains(catalog, []byte("GofastrMediaLibrary.self")) {
				t.Fatal("missing media library registration")
			}
			plist := readCaptureFile(t, filepath.Join(out, "Info.plist"))
			wellFormed(t, "Info.plist", plist)
			_, value, present := strings.Cut(string(plist), "<key>NSPhotoLibraryUsageDescription</key>")
			if present != (test.want != "") || present && !strings.HasPrefix(strings.TrimSpace(value), "<string>"+test.want+"</string>") {
				t.Fatalf("unexpected photo library purpose in %s", plist)
			}
		})
	}
}

func TestIOSPhotoLibraryPurposeValidation(t *testing.T) {
	for _, purpose := range []string{strings.Repeat("x", 513), "bad\npurpose", string([]byte{0xff})} {
		code, _, stderr := runCLI(t, "build", "--platform", "ios-device", "--pkg", nativePkg, "--photo-library-usage", purpose, "--dry-run")
		if code != 2 || !strings.Contains(stderr, "--photo-library-usage") {
			t.Fatalf("invalid purpose returned %d, %s", code, stderr)
		}
	}
}
