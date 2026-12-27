package repocheck

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const (
	maxTestFilesPerPkg  = 4
	smallTestFileLines  = 150
	mergeableSuiteLines = 600
	maxRepoTestFiles    = 350
	maxProdCommentBps   = 820
	maxTestCommentBps   = 100
)

var (
	osArchTestSuffix = regexp.MustCompile(`_(linux|darwin|windows|unix|bsd|freebsd|openbsd|netbsd|amd64|arm64|386|wasm)_test\.go$`)
	goDirectiveLine  = regexp.MustCompile(`^//(go:|gofastr:|nolint|line |export | ?\+build)`)
)

type testFileMetrics struct {
	name  string
	lines int
}

type pkgTestStats struct {
	total  int
	groups map[string][]testFileMetrics
}

type treeLineStats struct {
	prodLines    int
	testLines    int
	prodComments int
	testComments int
	prodNonBlank int
	testNonBlank int
}

// checkTestSprawl enforces per-package test-file caps, blocks new small
// drive-by sibling test files, and ratchets test-to-prod and comment ratios.
func checkTestSprawl(root string, files []string) []Finding {
	pkgs := map[string]*pkgTestStats{}
	trees := map[string]*treeLineStats{}
	totalTestFiles := 0

	for _, rel := range files {
		if !strings.HasSuffix(rel, ".go") || isTestdataPath(rel) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || isGeneratedGo(data) {
			continue
		}
		lines := countGoLines(data)
		comments, nonBlank := countGoComments(data)
		isTest := strings.HasSuffix(rel, "_test.go")
		top := topTree(rel)
		addTreeLines(trees, ".", isTest, lines, comments, nonBlank)
		if top != "." {
			addTreeLines(trees, top, isTest, lines, comments, nonBlank)
		}
		if !isTest {
			continue
		}
		totalTestFiles++
		recordPkgTestFile(pkgs, rel, data, lines)
	}

	var findings []Finding
	findings = append(findings, checkPkgSprawl(pkgs)...)
	if totalTestFiles > maxRepoTestFiles {
		findings = append(findings, Finding{
			File: ".",
			Rule: "test-file-sprawl",
			Hint: fmt.Sprintf("repository has %d *_test.go files (max %d): extend existing test suites instead of spawning new files", totalTestFiles, maxRepoTestFiles),
		})
	}
	findings = append(findings, checkTreeRatios(trees)...)
	findings = append(findings, checkCommentRatios(trees["."])...)
	return findings
}

func isTestdataPath(rel string) bool {
	return strings.HasPrefix(rel, "testdata/") || strings.Contains(rel, "/testdata/")
}

func isGeneratedGo(data []byte) bool {
	head := data[:min(len(data), 512)]
	return bytes.Contains(head, []byte("Code generated")) && bytes.Contains(head, []byte("DO NOT EDIT."))
}

func countGoLines(data []byte) int {
	if len(data) == 0 {
		return 0
	}
	n := bytes.Count(data, []byte("\n"))
	if data[len(data)-1] != '\n' {
		n++
	}
	return n
}

func topTree(rel string) string {
	dir, _, ok := strings.Cut(rel, "/")
	if !ok {
		return "."
	}
	return dir
}

func countGoComments(data []byte) (comments, nonBlank int) {
	for raw := range bytes.Lines(data) {
		line := bytes.TrimLeft(raw, " \t\r\n")
		if len(line) == 0 {
			continue
		}
		nonBlank++
		if bytes.HasPrefix(line, []byte("//")) && !goDirectiveLine.Match(line) {
			comments++
		}
	}
	return comments, nonBlank
}

func addTreeLines(trees map[string]*treeLineStats, key string, isTest bool, lines, comments, nonBlank int) {
	st := trees[key]
	if st == nil {
		st = &treeLineStats{}
		trees[key] = st
	}
	if isTest {
		st.testLines += lines
		st.testComments += comments
		st.testNonBlank += nonBlank
	} else {
		st.prodLines += lines
		st.prodComments += comments
		st.prodNonBlank += nonBlank
	}
}

func checkCommentRatios(st *treeLineStats) []Finding {
	if st == nil {
		return nil
	}
	var out []Finding
	if st.prodNonBlank >= 1000 && st.prodComments*10000/st.prodNonBlank > maxProdCommentBps {
		out = append(out, Finding{
			File: ".",
			Rule: "comment-ratio",
			Hint: fmt.Sprintf("production comment ratio %.2f%% exceeds %.2f%% ceiling",
				float64(st.prodComments*10000/st.prodNonBlank)/100, float64(maxProdCommentBps)/100),
		})
	}
	if st.testNonBlank >= 1000 && st.testComments*10000/st.testNonBlank > maxTestCommentBps {
		out = append(out, Finding{
			File: ".",
			Rule: "comment-ratio",
			Hint: fmt.Sprintf("test comment ratio %.2f%% exceeds %.2f%% ceiling",
				float64(st.testComments*10000/st.testNonBlank)/100, float64(maxTestCommentBps)/100),
		})
	}
	return out
}

func recordPkgTestFile(pkgs map[string]*pkgTestStats, rel string, data []byte, lines int) {
	dir := path.Dir(rel)
	st := pkgs[dir]
	if st == nil {
		st = &pkgTestStats{groups: map[string][]testFileMetrics{}}
		pkgs[dir] = st
	}
	st.total++
	base := path.Base(rel)
	if osArchTestSuffix.MatchString(base) || hasBuildTag(data) {
		return
	}
	if pkg := parsePkgName(rel, data); pkg != "" {
		st.groups[pkg] = append(st.groups[pkg], testFileMetrics{name: base, lines: lines})
	}
}

func hasBuildTag(data []byte) bool {
	head := data[:min(len(data), 512)]
	return bytes.Contains(head, []byte("//go:build")) || bytes.Contains(head, []byte("// +build"))
}

func parsePkgName(rel string, data []byte) string {
	f, err := parser.ParseFile(token.NewFileSet(), rel, data, parser.PackageClauseOnly)
	if err != nil || f.Name == nil {
		return ""
	}
	return f.Name.Name
}

func checkPkgSprawl(pkgs map[string]*pkgTestStats) []Finding {
	dirs := make([]string, 0, len(pkgs))
	for d := range pkgs {
		dirs = append(dirs, d)
	}
	slices.Sort(dirs)
	var findings []Finding
	for _, dir := range dirs {
		st := pkgs[dir]
		limit := maxTestFilesPerPkg
		if base, ok := testFileCapBaseline[dir]; ok {
			limit = base
		}
		if st.total > limit {
			findings = append(findings, Finding{
				File: dir,
				Rule: "test-file-sprawl",
				Hint: fmt.Sprintf("has %d *_test.go files (max %d): append to an existing test suite instead of creating a new file", st.total, limit),
			})
		}
		findings = append(findings, checkSmallSiblings(dir, st.groups)...)
	}
	return findings
}

func checkSmallSiblings(dir string, groups map[string][]testFileMetrics) []Finding {
	names := make([]string, 0, len(groups))
	for p := range groups {
		names = append(names, p)
	}
	slices.Sort(names)
	var findings []Finding
	for _, pkg := range names {
		fs := groups[pkg]
		if len(fs) < 2 {
			continue
		}
		mergeable := 0
		for i, f := range fs {
			if f.lines < smallTestFileLines && hasRoomySibling(fs, i) {
				mergeable++
			}
		}
		limit := smallTestSiblingBaseline[dir+":"+pkg]
		if mergeable > limit {
			findings = append(findings, Finding{
				File: dir,
				Rule: "test-file-sprawl",
				Hint: fmt.Sprintf("package %s has %d small (<%d-line) *_test.go file(s) that fit in a sibling suite (max %d): append to the existing test file", pkg, mergeable, smallTestFileLines, limit),
			})
		}
	}
	return findings
}

func hasRoomySibling(fs []testFileMetrics, idx int) bool {
	for j, other := range fs {
		if j != idx && other.lines+fs[idx].lines <= mergeableSuiteLines {
			return true
		}
	}
	return false
}

func checkTreeRatios(trees map[string]*treeLineStats) []Finding {
	var findings []Finding
	for _, c := range testProdRatioCeilings {
		st := trees[c.tree]
		if st == nil || st.prodLines < 1000 {
			continue
		}
		gotBps := st.testLines * 10000 / st.prodLines
		if gotBps > c.maxBps {
			findings = append(findings, Finding{
				File: c.tree,
				Rule: "test-prod-ratio",
				Hint: fmt.Sprintf("test/prod line ratio %.1f%% (%d/%d) exceeds ceiling %.1f%%: prefer table-driven tests and shared fixtures over copy-pasted boilerplate",
					float64(gotBps)/100, st.testLines, st.prodLines, float64(c.maxBps)/100),
			})
		}
	}
	return findings
}

var testFileCapBaseline = map[string]int{
	"cmd/gofastr-native":      21,
	"nativeui":                94,
	"render/android":          6,
	"render/desktop":          14,
	"render/internal/winhost": 5,
	"render/ios":              8,
	"render/linux":            5,
	"render/macos":            6,
	"render/nativeframe":      5,
	"render/windows":          6,
}

var smallTestSiblingBaseline = map[string]int{
	"internal/repocheck:repocheck": 1,
	"nativeui/devtrace:devtrace":   2,
	"nativeui:nativeui":            18,
	"nativeui:nativeui_test":       4,
}

var testProdRatioCeilings = []struct {
	tree   string
	maxBps int
}{
	{".", 11500},
	{"cmd", 13000},
	{"device", 9500},
	{"examples", 5500},
	{"extension", 12500},
	{"internal", 9000},
	{"nativeui", 17500},
	{"render", 12500},
	{"tui", 5500},
}
