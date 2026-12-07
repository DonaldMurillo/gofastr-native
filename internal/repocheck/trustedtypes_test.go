package repocheck

import (
	"path"
	"path/filepath"
	"testing"

	"github.com/DonaldMurillo/gofastr/core-ui/check"
)

// GoFastr's default Content-Security-Policy requires Trusted Types, so a
// raw string assigned to innerHTML (or passed to another HTML or script
// sink) throws in the pages this repository's JavaScript runs in. Every
// shipped script goes through GoFastr's own sink check: build markup with
// DOM methods, or pass a server-rendered string through the runtime's
// policy (window.__gofastr._html).
func TestScriptsUseTrustedTypes(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	files, err := Files(root)
	if err != nil {
		t.Fatal(err)
	}
	var scripts []string
	for _, file := range files {
		if path.Ext(file) == ".js" {
			scripts = append(scripts, filepath.Join(root, filepath.FromSlash(file)))
		}
	}
	if len(scripts) == 0 {
		t.Fatal("no JavaScript files found")
	}
	result, err := check.LintTrustedTypesSinks(scripts...)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range result.Violations {
		t.Errorf("%s:%d: %s", v.File, v.Line, v.Message)
	}
}
