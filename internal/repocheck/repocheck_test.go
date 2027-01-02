//gofastr:test-reads **

package repocheck

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestTreeIsClean is the check that runs with every go test ./...: it fails
// on anything in the working tree a commit would carry that should not ship.
func TestTreeIsClean(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	findings, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		t.Error(f)
	}
	if len(findings) > 0 {
		t.Logf("fix each finding, or add %q to a line that must keep its match (a fixture or a placeholder)", AllowMarker)
	}
}

func TestRules(t *testing.T) {
	// The fixtures are split so this file does not match its own rules.
	home := "/Us" + "ers/"
	cases := []struct {
		file, line, want string // want "" means no finding
	}{
		{"docs/a.md", "cd " + home + "alex/src/app", "home-directory"},
		{"docs/a.md", "cd " + home + "you/src/app", ""},
		{"a.go", `x := "C:\\Us` + `ers\\alex\\data"`, "home-directory"},
		{"a.go", `x := "C:\Us` + `ers\someone\data"`, ""},
		{"a.go", "/ho" + "me/sam/.config", "home-directory"},
		{"docs/a.md", "GOCACHE=/t" + "mp/build-cache.IUXdIL go test", "temp-directory"},
		{"docs/a.md", `GOCACHE="$(mktemp -d /t` + `mp/build-cache.XXXXXX)"`, ""},
		{"docs/a.md", "/t" + "mp/notes.backup", ""},
		{"docs/a.md", "see /var/fol" + "ders/zz/abc123/T/x", "temp-directory"},
		{"docs/a.md", "screenshot at `/t" + "mp/run/shot.png`", "local-evidence-file"},
		{"a.go", "// /t" + "mp/run/shot.png", ""},
		{"docs/a.md", "SIM_SHOTS=/t" + "mp/shots go test", ""},
		{"docs/a.md", "checked in the T" + "3 Code device panel", "tool-name"},
		{"docs/a.md", "computer" + "-use failed", "tool-name"},
		{"docs/a.md", "asked Cl" + "aude to fix it", "tool-name"},
		{"AGENTS.md", "Cl" + "aude reads this file", ""},
		{".claude/skills/release/SKILL.md", "Cl" + "aude skill", ""},
		{"docs/a.md", "not changed in this contin" + "uation", "session-phrasing"},
		{"a.go", `"draft kept for this session"`, ""},
		{"docs/a.md", "mail dev" + "@corp.io", "email-address"},
		{"a.go", "a" + "@example.com", ""},
		{"docs/a.md", "git" + "@github.com:org/repo.git", ""},
		{"a.go", "-----BEGIN RSA PRI" + "VATE KEY-----", "credential"},
		{"a.go", "token gh" + "p_" + strings.Repeat("a1", 18), "credential"},
		{"docs/a.md", "gofastr-native has no publi" + "shed version yet", "stale-release-claim"},
		{"docs/a.md", "cd " + home + "alex/x " + AllowMarker, ""},
	}
	for _, c := range cases {
		got := CheckFile(c.file, []byte(c.line))
		switch {
		case c.want == "" && len(got) > 0:
			t.Errorf("%s %q: unexpected %v", c.file, c.line, got)
		case c.want != "" && (len(got) == 0 || got[0].Rule != c.want):
			t.Errorf("%s %q: want %s, got %v", c.file, c.line, c.want, got)
		}
	}
}

func TestSigningFiles(t *testing.T) {
	for _, f := range []string{"keys/upload.p12", "ios/dev.mobileprovision", "android/release.jks", ".env", "app/.env.local"} {
		if got := CheckFile(f, []byte("x")); len(got) == 0 || got[0].Rule != "signing-file" {
			t.Errorf("%s: want signing-file, got %v", f, got)
		}
	}
	if got := CheckFile("docs/keys.md", []byte("x")); len(got) != 0 {
		t.Errorf("docs/keys.md: unexpected %v", got)
	}
}

func TestLayout(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("LICENSE", "MIT")
	write("README.md", "# x\n\n## License\n\nMIT. Data in `vendored/data` is used under its own terms.\n")
	write("CHANGELOG.md", "# Changelog\n")
	write("go.mod", "module "+ModulePath+"\n\ngo 1.24\n")
	write("tui/go.mod", "module "+ModulePath+"/tui\n\ngo 1.24\n\nreplace example.com/x => ../x\n")
	write("examples/demo/go.mod", "module "+ModulePath+"/examples/demo\n\ngo 1.24\n\nreplace "+ModulePath+" => ../..\n")
	write("tools/go.mod", "module "+ModulePath+"/tools\n\ngo 1.24\n")
	write("examples/wrong/go.mod", "module example.com/wrong\n\ngo 1.24\n")
	write("vendored/data/table.txt", "# Copyright 2020 Someone Else\n")
	write("third/font.txt", "Copyright (c) 2019 Font Maker\n")

	findings, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range findings {
		got[f.File+" "+f.Rule] = true
	}
	for _, want := range []string{
		"tui/go.mod released-replace",
		"tools/go.mod module-layout",
		"examples/wrong/go.mod module-layout",
		"third/font.txt third-party-notice",
	} {
		if !got[want] {
			t.Errorf("missing %s in %v", want, findings)
		}
	}
	for _, unwanted := range []string{"examples/demo/go.mod released-replace", "vendored/data/table.txt third-party-notice", "README.md release-file"} {
		if got[unwanted] {
			t.Errorf("unexpected %s", unwanted)
		}
	}
}

func TestClassifyLicense(t *testing.T) {
	cases := map[string]string{
		"MIT License\n\nPermission is hereby granted, free of charge, to any person":                                     "MIT",
		"Apache License\n Version 2.0, January 2004":                                                                     "Apache-2.0",
		"Redistribution and use in source and binary forms ... Neither the name of Google":                               "BSD-3-Clause",
		"Redistribution and use in source and binary forms, with or without modification":                                "BSD-2-Clause",
		"Permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby": "ISC",
		"GNU GENERAL PUBLIC LICENSE Version 3":                                                                           "GPL",
		"GNU LESSER GENERAL PUBLIC LICENSE":                                                                              "LGPL",
		"Mozilla Public License Version 2.0":                                                                             "MPL-2.0",
		"All rights reserved.":                                                                                           "unknown",
	}
	for text, want := range cases {
		if got := ClassifyLicense(text); got != want {
			t.Errorf("ClassifyLicense(%.40q) = %s, want %s", text, got, want)
		}
	}
}

func newFixtureRepo(t *testing.T) (string, func(rel, body string)) {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("LICENSE", "MIT\n")
	write("README.md", "# x\n\n## License\n\nMIT.\n")
	write("CHANGELOG.md", "# Changelog\n")
	write("go.mod", "module "+ModulePath+"\n\ngo 1.24\n")
	return root, write
}

func checkFindings(t *testing.T, root string) []Finding {
	t.Helper()
	findings, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	return findings
}

func hasFinding(findings []Finding, file, rule, hintSubstr string) bool {
	for _, f := range findings {
		if f.File == file && f.Rule == rule && strings.Contains(f.Hint, hintSubstr) {
			return true
		}
	}
	return false
}

func TestTestSprawl(t *testing.T) {
	t.Run("pkgCapAndSmallSiblingsAndExemptions", func(t *testing.T) {
		root, write := newFixtureRepo(t)
		big := "package p\n" + strings.Repeat("var _ = 1\n", 180)
		for _, f := range []string{"pkgcap/a_test.go", "pkgcap/b_test.go", "pkgcap/c_test.go", "pkgcap/d_test.go", "pkgcap/e_test.go"} {
			write(f, big)
		}
		for _, f := range []string{"pkgok/a_test.go", "pkgok/b_test.go", "pkgok/c_test.go", "pkgok/d_test.go"} {
			write(f, big)
		}
		write("pkgok/plat_test.go", "//go:build linux\n\n"+big)
		write("pkgok/plat_darwin_test.go", big)
		write("pkgok/plat_android_test.go", big)
		write("pkgok/plat_ios_test.go", big)

		write("smallfit/one_test.go", "package s\nvar _ = 1\n")
		write("smallfit/two_test.go", "package s\nvar _ = 1\n")

		write("smallnofit/one_test.go", "package s\n"+strings.Repeat("var _ = 1\n", 99))
		write("smallnofit/two_test.go", "package s\n"+strings.Repeat("var _ = 1\n", 549))

		write("smalltag/one_test.go", "package s\nvar _ = 1\n")
		write("smalltag/two_test.go", "//go:build integration\n\npackage s\nvar _ = 1\n")

		write("smallgen/one_test.go", "package s\nvar _ = 1\n")
		write("smallgen/two_test.go", "// Code generated by tool. DO NOT EDIT.\npackage s\nvar _ = 1\n")

		write("smalldata/testdata/one_test.go", "package s\nvar _ = 1\n")
		write("smalldata/testdata/two_test.go", "package s\nvar _ = 1\n")

		write("smallext/one_test.go", "package s\nvar _ = 1\n")
		write("smallext/two_test.go", "package s_test\nvar _ = 1\n")

		findings := checkFindings(t, root)
		if !hasFinding(findings, "pkgcap", "test-file-sprawl", "has 5 *_test.go files (max 4)") {
			t.Errorf("missing pkgcap per-package cap finding in %v", findings)
		}
		if !hasFinding(findings, "smallfit", "test-file-sprawl", "small (<150-line)") {
			t.Errorf("missing smallfit small-sibling finding in %v", findings)
		}
		for _, okDir := range []string{"pkgok", "smallnofit", "smalltag", "smallgen", "smalldata/testdata", "smallext"} {
			if hasFinding(findings, okDir, "test-file-sprawl", "") {
				t.Errorf("unexpected test-file-sprawl finding on %s: %v", okDir, findings)
			}
		}
	})

	t.Run("totalRepoTestFileCap", func(t *testing.T) {
		root, write := newFixtureRepo(t)
		for i := range maxRepoTestFiles + 1 {
			write(filepath.ToSlash(filepath.Join("p"+strings.Repeat("0", 3-len(itoa(i)))+itoa(i), "a_test.go")), "package p\nvar _ = 1\n")
		}
		findings := checkFindings(t, root)
		if !hasFinding(findings, ".", "test-file-sprawl", "repository has 351 *_test.go files (max 350)") {
			t.Errorf("missing total repo test-file cap finding in %v", findings)
		}
		if err := os.Remove(filepath.Join(root, "p350", "a_test.go")); err != nil {
			t.Fatal(err)
		}
		if findings := checkFindings(t, root); len(findings) != 0 {
			t.Errorf("expected zero findings at exact cap %d, got %v", maxRepoTestFiles, findings)
		}
	})

	t.Run("testProdRatiosWholeRepoAndPerFolder", func(t *testing.T) {
		root, write := newFixtureRepo(t)
		write("other/prod.go", "package other\n"+strings.Repeat("var _ = 1\n", 999))
		write("other/big_test.go", "package other\n"+strings.Repeat("var _ = 1\n", 1199))
		findings := checkFindings(t, root)
		if !hasFinding(findings, ".", "test-prod-ratio", "exceeds ceiling") {
			t.Errorf("missing whole-repo test-prod-ratio finding in %v", findings)
		}

		root2, write2 := newFixtureRepo(t)
		write2("other/prod.go", "package other\n"+strings.Repeat("var _ = 1\n", 4999))
		write2("cmd/app/prod.go", "package app\n"+strings.Repeat("var _ = 1\n", 999))
		write2("cmd/app/big_test.go", "package app\n"+strings.Repeat("var _ = 1\n", 1399))
		findings2 := checkFindings(t, root2)
		if !hasFinding(findings2, "cmd", "test-prod-ratio", "exceeds ceiling") {
			t.Errorf("missing per-folder cmd test-prod-ratio finding in %v", findings2)
		}
		if hasFinding(findings2, ".", "test-prod-ratio", "") {
			t.Errorf("unexpected whole-repo test-prod-ratio finding: %v", findings2)
		}

		write2("cmd/app/big_test.go", "package app\n"+strings.Repeat("var _ = 1\n", 999))
		if findings3 := checkFindings(t, root2); len(findings3) != 0 {
			t.Errorf("expected zero findings within ratio ceilings, got %v", findings3)
		}
	})

	t.Run("testCommentRatioAndNoProdCommentCap", func(t *testing.T) {
		root, write := newFixtureRepo(t)
		write("pkg/prod.go", "package pkg\n"+strings.Repeat("// why comment\n", 600)+strings.Repeat("var _ = 1\n", 600))
		write("pkg/a_test.go", "package pkg\n"+strings.Repeat("//go:build !none\n", 30)+strings.Repeat("// note\n", 5)+strings.Repeat("var _ = 1\n", 994))
		if findings := checkFindings(t, root); len(findings) != 0 {
			t.Errorf("expected prod comments and directive lines to pass, got %v", findings)
		}
		write("pkg/a_test.go", "package pkg\n"+strings.Repeat("// note\n", 15)+strings.Repeat("var _ = 1\n", 984))
		findings := checkFindings(t, root)
		if !hasFinding(findings, ".", "comment-ratio", "test comment ratio") {
			t.Errorf("missing test comment-ratio finding in %v", findings)
		}
	})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestLayerImports(t *testing.T) {
	for _, tc := range []struct {
		file, dep string
		block     bool
	}{
		{"behavior/a.go", "device/files", true},
		{"device/files/a.go", "behavior", true},
		{"internal/privatefile/a.go", "nativeui", true},
		{"extension/a.go", "extension/canvas", true},
		{"nativeui/a.go", "extension", false},
		{"nativeui/a.go", "extension/media", true},
		{"nativeui/a.go", "internal/companion", true},
		{"render/nativeframe/a_windows.go", "render/windows", true},
		{"render/nativeframe/a.go", "nativeui", false},
		{"render/tui/a.go", "tui/view", false},
		{"render/linux/a.go", "examples/gallery", true},
		{"extension/camera/a.go", "cmd/gofastr-native", true},
		{"mobilehost/a.go", "nativeui/nativeuitest", true},
		{"tui/view/a.go", "nativeui", true},
		{"device/a_test.go", "nativeui", false},
		{"device/testdata/a.go", "nativeui", false},
	} {
		src := "//go:build windows\n\npackage p\nimport _ `" + ModulePath + "/" + tc.dep + "`\n"
		got := checkLayers(tc.file, []byte(src))
		if (len(got) != 0) != tc.block || tc.block && (len(got) != 1 || got[0].Line != 4 || got[0].Rule != "layer-import") {
			t.Errorf("%s importing %s: %v, want blocked=%v", tc.file, tc.dep, got, tc.block)
		}
	}
	if allowedImport(runtimeUI, "github.com/DonaldMurillo/gofastr/framework") || !allowedImport(runtimeUI, "github.com/DonaldMurillo/gofastr-other") {
		t.Fatal("framework boundary must match complete path segments")
	}
}

func TestCoverageFloors(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux CI script")
	}
	profile := filepath.Join(t.TempDir(), "cover.out")
	t.Setenv("COVERPROFILE", profile)
	t.Setenv("GOFASTR_TEST_ALL", "0")
	pkg := ModulePath + "/nativeui"
	for _, tc := range []struct{ blocks, failure string }{
		{"/a.go:1.1,2.1 99 1\n" + pkg + "/b.go:1.1,2.1 1 0", ""},
		{"/a.go:1.1,2.1 1 1\n" + pkg + "/b.go:1.1,2.1 99 0", "below"},
		{"/devtrace/a.go:1.1,2.1 10 1", "missing statements"},
	} {
		if err := os.WriteFile(profile, []byte("mode: set\n"+pkg+tc.blocks+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("bash", "../../scripts/coverage-floors.sh", pkg).CombinedOutput()
		if (err != nil) != (tc.failure != "") || !strings.Contains(string(out), tc.failure) {
			t.Errorf("profile %q: %v, %s", tc.blocks, err, out)
		}
	}
}

func TestCoverageScopes(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux CI script")
	}
	profile := filepath.Join(t.TempDir(), "cover.out")
	if err := os.WriteFile(profile, []byte("mode: set\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("COVERPROFILE", profile)
	t.Setenv("GOFASTR_TEST_ALL", "1")
	for _, tc := range []struct {
		scope           string
		core, extension bool
	}{
		{"core", true, false},
		{"extension", false, true},
		{"all", true, true},
		{"invalid", false, false},
	} {
		t.Setenv("COVER_SCOPE", tc.scope)
		out, err := exec.Command("bash", "../../scripts/coverage-floors.sh").CombinedOutput()
		if err == nil || strings.Contains(string(out), ModulePath+"/nativeui ") != tc.core ||
			strings.Contains(string(out), ModulePath+"/extension/") != tc.extension {
			t.Errorf("scope %s with no statements: %v, %s", tc.scope, err, out)
		}
	}
}

// Go may move a stack while Windows holds an address in it. The directive
// keeps a pointer converted in the argument list on the heap.
func TestUintptrWrappersKeepPointersOnHeap(t *testing.T) {
	root := filepath.Join("..", "..")
	files, err := Files(root)
	if err != nil {
		t.Fatal(err)
	}
	isCall := func(e ast.Expr, name string) (ast.Expr, bool) {
		c, ok := e.(*ast.CallExpr)
		if !ok || len(c.Args) != 1 || types.ExprString(c.Fun) != name {
			return nil, false
		}
		return c.Args[0], true
	}
	converted := func(e ast.Expr) (ast.Expr, bool) {
		inner, ok := isCall(e, "uintptr")
		if !ok {
			return nil, false
		}
		return isCall(inner, "unsafe.Pointer")
	}
	bare, passed, wrappers := map[string]string{}, map[string]bool{}, 0
	fset := token.NewFileSet()
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil || !strings.HasSuffix(file, ".go") || !bytes.Contains(data, []byte("uintptr")) {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, data, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				params := n.Type.Params.List
				if len(params) == 0 || types.ExprString(params[len(params)-1].Type) != "...uintptr" {
					break
				}
				wrappers++
				if n.Doc == nil || !slices.ContainsFunc(n.Doc.List, func(c *ast.Comment) bool { return c.Text == "//go:uintptrescapes" }) {
					bare[fset.Position(n.Pos()).String()] = path.Dir(file) + "." + n.Name.Name
				}
			case *ast.CallExpr:
				name := types.ExprString(n.Fun)
				name = name[strings.LastIndex(name, ".")+1:]
				if slices.ContainsFunc(n.Args, func(e ast.Expr) bool { _, ok := converted(e); return ok }) {
					passed[path.Dir(file)+"."+name] = true
				}
			case *ast.AssignStmt:
				for _, e := range n.Rhs {
					arg, _ := converted(e)
					if addr, ok := arg.(*ast.UnaryExpr); ok && addr.Op == token.AND {
						if _, local := addr.X.(*ast.Ident); local {
							t.Errorf("%s: convert the address in the call's argument list; a saved uintptr goes stale when the stack moves", fset.Position(n.Pos()))
						}
					}
				}
			}
			return true
		})
	}
	for pos, name := range bare {
		if passed[name] {
			t.Errorf("%s: %s takes converted pointers, so it needs //go:uintptrescapes", pos, name)
		}
	}
	if wrappers == 0 {
		t.Error("found no uintptr wrappers")
	}
}
