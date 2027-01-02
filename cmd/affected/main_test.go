//gofastr:test-reads *_test.go
//gofastr:test-reads .github/workflows/verification.yml

package main

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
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
	t.Run("darwin-ios-extensions", func(t *testing.T) {
		t.Setenv("GOOS", "darwin")
		t.Setenv("CGO_ENABLED", "0")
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
			mustErrLogIf(t, !slices.Contains(pkgs, want), "expected %s to be affected by render/ios/GofastrNative.swift on darwin; got %v", want, pkgs)
		}
		mustErrLogIf(t, slices.Contains(pkgs, "./render/macos"), "did not expect ./render/macos to be affected by render/ios/GofastrNative.swift")
	})
	t.Run("linux-ios-skips-darwin-extensions", func(t *testing.T) {
		t.Setenv("GOOS", "linux")
		t.Setenv("CGO_ENABLED", "0")
		pkgs, err := compute(options{root: root, files: []string{"render/ios/GofastrNative.swift"}, format: "dir", stderr: &stderr})
		mustErr(t, err)
		for _, want := range []string{"./render/ios", "./cmd/gofastr-native", "./internal/repocheck"} {
			mustErrLogIf(t, !slices.Contains(pkgs, want), "expected %s to be affected on linux; got %v", want, pkgs)
		}
		for _, skip := range []string{"./extension/camera", "./extension/canvas", "./extension/medialibrary", "./render/macos"} {
			mustErrLogIf(t, slices.Contains(pkgs, skip), "did not expect %s to be affected on linux by render/ios/GofastrNative.swift; got %v", skip, pkgs)
		}
	})
	t.Run("test-only-edit-no-fanout", func(t *testing.T) {
		pkgs, err := compute(options{root: root, files: []string{"nativeui/view_test.go"}, format: "dir", stderr: &stderr})
		mustErr(t, err)
		mustErrLogIf(t, !slices.Contains(pkgs, "./nativeui"), "expected ./nativeui on nativeui/view_test.go edit; got %v", pkgs)
		for _, skip := range []string{"./render/ios", "./render/macos", "./cmd/gofastr-native", "./extension/camera"} {
			mustErrLogIf(t, slices.Contains(pkgs, skip), "did not expect %s to fan out from nativeui/view_test.go; got %v", skip, pkgs)
		}
	})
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
	for _, file := range []string{"Makefile", "scripts/coverage-floors.sh", ".github/workflows/verification.yml"} {
		if widensToAll([]string{file}, nil) != file {
			t.Errorf("changes to %s must exercise the complete package selection", file)
		}
	}
}

func TestVerificationWorkflowKeepsCoverage(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "verification.yml"))
	mustErr(t, err)
	workflow := strings.ReplaceAll(string(src), "\r\n", "\n")
	_, group, _ := strings.Cut(workflow, "\n  group: ")
	group, _, _ = strings.Cut(group, "\n")
	mustErrLogIf(t, !strings.Contains(group, "${{ github.event_name }}"), "a push to main would cancel the scheduled fuzz and audit run: group %q", group)
	_, audio, _ := strings.Cut(workflow, "- name: Windows audio\n")
	_, paths, _ := strings.Cut(audio, "git diff --name-only $env:GOFASTR_AFFECTED_BASE HEAD -- ")
	paths, _, _ = strings.Cut(paths, "|")
	for _, want := range []string{"examples/chordharp", "tui", ".github/workflows/verification.yml"} {
		mustErrLogIf(t, !slices.Contains(strings.Fields(paths), want), "a change to %s skips the only Windows build of tui: paths %q", want, paths)
	}
	for _, step := range []string{"id: gate\n", "id: scope\n"} {
		_, body, _ := strings.Cut(workflow, step)
		body, _, _ = strings.Cut(body, "\n      - ")
		mustErrLogIf(t, !strings.Contains(body, ".github/workflows/verification.yml"), "editing the workflow skips the step gated by %q", strings.TrimSpace(step))
	}
}

// A _darwin_test.go file is not built on Linux, so a macOS job must run each
// of its tests, or the test must say that none does.
func TestEveryDarwinExtensionTestHasAJob(t *testing.T) {
	root := filepath.Join("..", "..")
	src, err := os.ReadFile(filepath.Join(root, ".github", "workflows", "ci.yml"))
	mustErr(t, err)
	_, job, _ := strings.Cut(string(src), "\n  macos-extensions:")
	listed, run, ok := strings.Cut(job, `"${ext_pkgs[@]}" \`)
	match := regexp.MustCompile(`-run '([^']+)'`).FindStringSubmatch(run)
	mustErrLogIf(t, !ok || match == nil, "ci.yml no longer runs the extension tests the way this test reads it")
	inJob := regexp.MustCompile(match[1])
	files, err := filepath.Glob(filepath.Join(root, "extension", "*", "*_darwin_test.go"))
	mustErr(t, err)
	mustErrLogIf(t, len(files) == 0, "no Darwin extension tests found")
	for _, file := range files {
		src, err := os.ReadFile(file)
		mustErr(t, err)
		dir := "./extension/" + filepath.Base(filepath.Dir(file)) + "\n"
		for _, m := range regexp.MustCompile(`(?m)^(//gofastr:(?:ci-uikit|no-ci)\r?\n)?func (Test\w+)\(`).FindAllStringSubmatch(string(src), -1) {
			if m[2] != "TestMain" && m[1] == "" && !(strings.Contains(listed, dir) && inJob.MatchString(m[2])) {
				t.Errorf("%s: no CI job runs %s", file, m[2])
			}
		}
	}
}

func TestRecordedReadsSelectTheirReader(t *testing.T) {
	logDir := os.Getenv("GOFASTR_TESTLOG_DIR")
	if logDir == "" {
		t.Skip("GOFASTR_TESTLOG_DIR is unset; scripts/test-reads-audit.sh records the logs this audits")
	}
	root, err := gitOutput(".", "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err)
	}
	root = strings.TrimSpace(root)
	all, err := listPackages(root, "")
	if err != nil {
		t.Fatal(err)
	}
	ls, err := exec.Command("git", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Fatal(err)
	}
	tracked := map[string]bool{}
	for _, f := range bytes.Split(ls, []byte{0}) {
		tracked[string(f)] = true
	}
	byDir := map[string]*pkg{}
	for i := range all {
		byDir[all[i].Dir] = &all[i]
	}

	logs, err := filepath.Glob(filepath.Join(logDir, "*.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) == 0 {
		t.Fatalf("no test logs in %s: the recording run wrote nothing", logDir)
	}
	closures := map[string]map[string]bool{}
	audited := 0
	for _, log := range logs {
		dir, err := os.ReadFile(strings.TrimSuffix(log, ".log") + ".dir")
		if err != nil {
			t.Fatal(err)
		}
		d := strings.TrimSpace(string(dir))
		p := byDir[d]
		if p == nil {
			if real, err := filepath.EvalSymlinks(d); err == nil {
				p = byDir[real]
			}
		}
		if p == nil {
			t.Errorf("%s: a test log names a directory go list does not know, so its reads went unaudited", d)
			continue
		}
		raw, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}

		status, err := os.ReadFile(strings.TrimSuffix(log, ".log") + ".status")
		if s := strings.TrimSpace(string(status)); err != nil || s != "0" && s != "1" {
			t.Errorf("%s: its test binary exited with status %q before Go flushed the log, so its reads went unaudited", p.ImportPath, s)
			continue
		}
		var missed []string
		for _, f := range recordedReads(root, p.Dir, raw, tracked) {
			audited++
			if widensToAll([]string{f}, nil) != "" {
				continue
			}
			owners := ownerDirs(root, []string{f}, all)
			key := strings.Join(slices.Sorted(maps.Keys(owners)), "\n")
			if closures[key] == nil {
				closures[key] = closure(all, owners, nil)
			}
			if closures[key][p.ImportPath] {
				continue
			}
			var named map[string]bool
			if len(p.reads.importersOf) > 0 {
				named = namedImports(root, "", []string{f}, owners, all)
			}
			if !p.reads.matches([]string{f}, owners, all, named) {
				missed = append(missed, f)
			}
		}
		if len(missed) > 0 {
			t.Errorf("%s: its tests read %d file(s) whose change does not select it; declare them with //gofastr:test-reads:\n  %s",
				p.ImportPath, len(missed), strings.Join(missed, "\n  "))
		}
	}
	if audited == 0 {
		t.Fatal("the logs name no tracked file: the recording run read nothing, or the logs are not Go test logs")
	}
}

func recordedReads(root, pkgDir string, log []byte, tracked map[string]bool) []string {
	pwd := pkgDir
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(string(log), "\n") {
		op, name, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		switch op {
		case "chdir":
			pwd = name
			continue
		case "open", "stat":
		default:
			continue
		}
		if !filepath.IsAbs(name) {
			name = filepath.Join(pwd, name)
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if tracked[rel] && !seen[rel] {
			seen[rel] = true
			out = append(out, rel)
		}
	}
	return out
}
