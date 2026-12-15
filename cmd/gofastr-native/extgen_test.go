package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const extGenSource = `package badge

// Props is the component payload.
//
//gofastr:extgen
type Props struct {
	Title  string   ` + "`json:\"title\"`" + `
	Count  *int     ` + "`json:\"count,omitempty\"`" + `
	Labels []string ` + "`json:\"labels\"`" + `
}
`

const extGenManifest = `{"name":"example.badge/v1","api":2,"kind":"component","capabilities":["example.badge/v1"],"ios":{"factory":"BadgeFactory","sources":["BadgeFactory.swift","BadgeWire.swift"]},"android":{"factory":"com.example.badge.BadgeFactory","sources":["BadgeFactory.java","BadgeWire.java"]}}`

func extGenPackage(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"badge.go": extGenSource, "gofastr-native.extension.json": extGenManifest} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runExtGen(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append([]string{"extension", "gen"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestExtGenWritesAndChecks(t *testing.T) {
	dir := extGenPackage(t)

	// Nothing generated yet: --check fails and writes nothing.
	code, stdout, _ := runExtGen(t, "--pkg", dir, "--check")
	if code != 1 || !strings.Contains(stdout, "BadgeWire.swift is missing") || !strings.Contains(stdout, "BadgeWire.java is missing") {
		t.Fatalf("check before gen: code %d\n%s", code, stdout)
	}
	if _, err := os.Stat(filepath.Join(dir, "BadgeWire.swift")); err == nil {
		t.Fatal("--check wrote a file")
	}

	code, stdout, stderr := runExtGen(t, "--pkg", dir, "--dry-run", "--skeleton")
	if code != 0 || !strings.Contains(stdout, "would write "+filepath.Join(dir, "BadgeFactory.swift")) {
		t.Fatalf("dry run: code %d\n%s%s", code, stdout, stderr)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Fatal("--dry-run wrote files")
	}

	code, stdout, stderr = runExtGen(t, "--pkg", dir, "--skeleton")
	if code != 0 {
		t.Fatalf("gen: code %d\n%s%s", code, stdout, stderr)
	}
	for _, name := range []string{"BadgeWire.swift", "BadgeWire.java", "BadgeFactory.swift", "BadgeFactory.java"} {
		if !strings.Contains(stdout, "wrote "+filepath.Join(dir, name)) {
			t.Errorf("gen did not write %s:\n%s", name, stdout)
		}
	}
	swift, err := os.ReadFile(filepath.Join(dir, "BadgeWire.swift"))
	if err != nil {
		t.Fatal(err)
	}
	java, err := os.ReadFile(filepath.Join(dir, "BadgeWire.java"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"enum BadgeWire {", "struct Props: Codable, Equatable {", "var count: Int?", "var labels: [String]"} {
		if !strings.Contains(string(swift), want) {
			t.Errorf("Swift missing %q", want)
		}
	}
	for _, want := range []string{"package com.example.badge;", "public final class BadgeWire {", "public Long count;", "public List<String> labels;"} {
		if !strings.Contains(string(java), want) {
			t.Errorf("Java missing %q", want)
		}
	}

	code, stdout, _ = runExtGen(t, "--pkg", dir, "--check", "--skeleton")
	if code != 0 || !strings.Contains(stdout, "PASS: generated files are up to date") || strings.Contains(stdout, "BadgeFactory") {
		t.Fatalf("check after gen: code %d\n%s", code, stdout)
	}

	// Hand edits to a skeleton survive another run; generated files are
	// rewritten only when they change.
	skeleton := filepath.Join(dir, "BadgeFactory.swift")
	if err := os.WriteFile(skeleton, []byte("// mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = runExtGen(t, "--pkg", dir, "--skeleton")
	if content, _ := os.ReadFile(skeleton); code != 0 || string(content) != "// mine\n" || !strings.Contains(stdout, "kept "+skeleton) || !strings.Contains(stdout, "unchanged "+filepath.Join(dir, "BadgeWire.swift")) {
		t.Fatalf("rerun: code %d\n%s", code, stdout)
	}

	// A Go change makes the generated files stale.
	changed := strings.Replace(extGenSource, "Labels []string", "Labels []int32", 1)
	if err := os.WriteFile(filepath.Join(dir, "badge.go"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, _ = runExtGen(t, "--pkg", dir, "--check")
	if code != 1 || !strings.Contains(stdout, "BadgeWire.swift is out of date") || !strings.Contains(stdout, "BadgeWire.java is out of date") {
		t.Fatalf("check after Go change: code %d\n%s", code, stdout)
	}

	// --lang and --out select what is written and where.
	out := filepath.Join(t.TempDir(), "generated")
	code, stdout, _ = runExtGen(t, "--pkg", dir, "--lang", "swift", "--types", "Props", "--namespace", "BadgeTypes", "--out", out)
	if entries, _ := os.ReadDir(out); code != 0 || len(entries) != 1 || entries[0].Name() != "BadgeTypes.swift" {
		t.Fatalf("--lang swift --out: code %d, %v\n%s", code, entries, stdout)
	}

	if swiftc, err := exec.LookPath("swiftc"); err == nil {
		if output, err := exec.Command(swiftc, "-parse", filepath.Join(dir, "BadgeWire.swift"), filepath.Join(out, "BadgeTypes.swift")).CombinedOutput(); err != nil {
			t.Fatalf("swiftc -parse: %v\n%s", err, output)
		}
	} else {
		t.Log("NOT RUN: swiftc -parse (swiftc is not on PATH)")
	}
}

func TestExtGenRejectsBadArguments(t *testing.T) {
	dir := extGenPackage(t)
	for _, test := range []struct {
		args []string
		code int
		want string
	}{
		{nil, 2, "extension gen requires --pkg <directory>"},
		{[]string{"--pkg", filepath.Join(dir, "missing")}, 2, "is not a directory"},
		{[]string{"--pkg", dir, "--lang", "rust"}, 2, `--lang must be swift, kotlin, java, all or a comma list of them, not "rust"`},
		{[]string{"--pkg", dir, "--lang", "swift,go"}, 2, `not "swift,go"`},
		{[]string{"--pkg", dir, "--types", "Missing"}, 1, "extgen: package badge has no type Missing"},
		{[]string{"--pkg", dir, "--java-package", "Bad.Package"}, 1, `extgen: invalid Java package "Bad.Package"`},
		{[]string{"--pkg", dir, "extra"}, 2, "unexpected extension arguments"},
	} {
		code, _, stderr := runExtGen(t, test.args...)
		if code != test.code || !strings.Contains(stderr, test.want) {
			t.Errorf("%q: code %d, stderr %q; want %d and %q", test.args, code, stderr, test.code, test.want)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"extension", "help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "gofastr-native extension gen --pkg <directory>") {
		t.Fatalf("help: %d\n%s", code, stdout.String())
	}
}
