package repocheck

import (
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
)

// The portable layers in ARCHITECTURE.md form a closed set. Include their
// internal helpers so an indirect import cannot bypass a boundary.
type layer int

const (
	unrestricted layer = iota
	shared
	behavior
	device
	extensionAPI
	runtimeUI
	frame
	terminal
	adapter
)

func packageLayer(dir string) layer {
	top, _, _ := strings.Cut(dir, "/")
	switch top {
	case "behavior":
		return behavior
	case "device":
		return device
	case "nativeui":
		return runtimeUI
	case "tui":
		return terminal
	}
	switch dir {
	case "internal/actionorigin", "internal/uitext", "internal/filebridge", "internal/privatefile", "internal/localzone":
		return shared
	case "internal/ocrbridge", "internal/sharebridge":
		return device
	case "extension":
		return extensionAPI
	case "render/nativeframe":
		return frame
	}
	switch top {
	case "extension", "render", "mobilehost":
		return adapter
	}
	return unrestricted
}

func allowedImport(from layer, dep string) bool {
	if from != adapter && (dep == "github.com/DonaldMurillo/gofastr" || strings.HasPrefix(dep, "github.com/DonaldMurillo/gofastr/")) {
		return false
	}
	dir, local := strings.CutPrefix(dep, ModulePath+"/")
	if !local {
		return dep != ModulePath
	}
	if dir == "nativeui/nativeuitest" {
		return false
	}
	if from == adapter {
		top, _, _ := strings.Cut(dir, "/")
		return top != "cmd" && top != "examples"
	}
	to := packageLayer(dir)
	switch from {
	case terminal:
		return to == terminal
	case behavior, device:
		return to == shared || to == from
	default:
		return to >= shared && to <= from
	}
}

// Inspect imports without evaluating build tags. A Linux check also covers
// files compiled only for phones, macOS or Windows. Tests may compose layers.
func checkLayers(file string, data []byte) []Finding {
	if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") || isTestdataPath(file) {
		return nil
	}
	from := packageLayer(path.Dir(file))
	if from == unrestricted {
		return nil
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, data, parser.ImportsOnly)
	if err != nil {
		return []Finding{{File: file, Rule: "layer-import", Hint: err.Error()}}
	}
	var findings []Finding
	for _, spec := range f.Imports {
		dep, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !allowedImport(from, dep) {
			findings = append(findings, Finding{
				File: file, Line: fset.PositionFor(spec.Path.Pos(), false).Line,
				Rule: "layer-import", Text: spec.Path.Value,
				Hint: "dependency crosses a portable package boundary (see ARCHITECTURE.md)",
			})
		}
	}
	return findings
}
