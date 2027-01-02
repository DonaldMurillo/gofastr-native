//gofastr:test-reads extension/arkit/GofastrAR.swift extension/maps/GofastrMaps.swift extension/media/GofastrMedia.swift nativeui/testdata/text_input_fit.json cmd/gofastr-native/templates/ios/App.swift.tmpl render/webview/

package ios

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func mustVal[T any](v T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	must(t, os.WriteFile(path, data, 0o600))
}

func writeJSON(t *testing.T, dir, name string, v any) string {
	t.Helper()
	path := filepath.Join(dir, name)
	writeFile(t, path, mustVal(json.Marshal(v))(t))
	return path
}

func copyExtSwift(t *testing.T, dir, rel string) string {
	t.Helper()
	dst := filepath.Join(dir, filepath.Base(rel))
	writeFile(t, dst, mustVal(os.ReadFile(rel))(t))
	return dst
}

func newTestRuntime(t *testing.T, initial string, routes ...nativeui.Route) *nativeui.Runtime {
	t.Helper()
	app := mustVal(nativeui.New(initial, routes...))(t)
	return mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
}

func sharedSwiftModuleCache(t *testing.T, target, _ string) string {
	t.Helper()
	return swiftcheck.ModuleCache(t, target)
}

func uikitCatalystBaseSpec(t *testing.T) swiftcheck.BaseSpec {
	t.Helper()
	sdk, err := swiftcheck.SDKPath("macosx")
	if err != nil {
		t.Fatalf("find Mac Catalyst SDK: %v", err)
	}
	frameworks := filepath.Join(sdk, "System", "iOSSupport", "System", "Library", "Frameworks")
	return swiftcheck.BaseSpec{
		SDK: "macosx", Partition: "maccatalyst",
		Target:      simulatorArchitecture() + "-apple-ios16.0-macabi",
		ModuleName:  "UIKitChecks",
		CompileArgs: []string{"-F", frameworks}, LinkArgs: []string{"-F", frameworks},
		Sources: swiftcheck.SourcesFromFS(t, Sources),
	}
}

var ciMarked = sync.OnceValue(func() map[string]bool {
	marked := map[string]bool{}
	files, _ := filepath.Glob("*_test.go")
	for _, file := range files {
		src, _ := os.ReadFile(file)
		for _, m := range regexp.MustCompile(`(?m)^//gofastr:(?:ci-uikit|ci-uikit-optimized|no-ci)\r?\nfunc (Test\w+)\(`).FindAllSubmatch(src, -1) {
			marked[string(m[1])] = true
		}
	}
	return marked
})

// requireMac skips elsewhere. What comes after it runs in no Linux job, so
// the test must say whether the macOS jobs run it.
func requireMac(t *testing.T, reason string) {
	t.Helper()
	if runtime.GOOS == "darwin" {
		return
	}
	name, _, _ := strings.Cut(t.Name(), "/")
	if !ciMarked()[name] {
		t.Errorf("no macOS job runs %s: put //gofastr:ci-uikit above it, or //gofastr:no-ci to leave it out", name)
	}
	t.Skip(reason)
}

func requireSwift(t *testing.T) {
	t.Helper()
	requireMac(t, "executable Swift Foundation checks require macOS")
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("the Swift toolchain is not installed")
	}
}

var rendererSourceFiles = []string{
	"GofastrComponents.swift", "GofastrComponentExtensions.swift", "GofastrActions.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrBookmarks.swift", "GofastrFolderImport.swift", "GofastrMediaPicker.swift",
	"GofastrPresentation.swift", "GofastrImages.swift", "GofastrAttachments.swift", "GofastrServices.swift", "GofastrServiceExtensions.swift", "GofastrExtensionHost.swift", "GofastrSwiftUIBridge.swift",
	"GofastrIncomingShares.swift", "GofastrSecureStorage.swift", "GofastrCalendar.swift", "GofastrWidgets.swift", "GofastrQuickActions.swift", "GofastrSpotlight.swift", "GofastrLiveActivities.swift", "GofastrLocation.swift", "GofastrScanner.swift", "GofastrBackgroundRefresh.swift", "GofastrBackgroundJobs.swift", "GofastrIAPWire.swift",
	"GofastrDeviceSnapshots.swift", "GofastrSpeechSession.swift",
	"GofastrWebLinks.swift", "GofastrARPlacement.swift", "GofastrPushInbox.swift", "GofastrNotifications.swift", "GofastrClipboard.swift",
	"GofastrPDFPreview.swift", "GofastrPrint.swift",
	"GofastrStoreReview.swift", "GofastrPasskeys.swift", "GofastrAudio.swift",
	"GofastrSystemHandoff.swift", "GofastrKeepAwake.swift", "GofastrScreenOrientation.swift", "GofastrStatusBar.swift", "GofastrWindowBrightness.swift", "GofastrBluetoothLE.swift", "GofastrBluetoothLEGatt.swift", "GofastrNFC.swift", "GofastrMotion.swift", "GofastrMediaControls.swift", "GofastrVideo.swift",
}

func readSource(t *testing.T, fsys fs.FS, name string) string {
	t.Helper()
	return string(mustVal(fs.ReadFile(fsys, name))(t))
}

func swiftSources(t *testing.T, directory string, fsys fs.FS, names ...string) []string {
	t.Helper()
	paths := make([]string, 0, len(names))
	for _, name := range names {
		path := filepath.Join(directory, name)
		writeFile(t, path, []byte(readSource(t, fsys, name)))
		paths = append(paths, path)
	}
	return paths
}

func swiftDirectorySources(t *testing.T, directory string, sources fs.FS) []string {
	t.Helper()
	var names []string
	for _, entry := range mustVal(fs.ReadDir(sources, "."))(t) {
		if strings.HasSuffix(entry.Name(), ".swift") {
			names = append(names, entry.Name())
		}
	}
	return swiftSources(t, directory, sources, names...)
}

func draftDTOs(t *testing.T) string {
	t.Helper()
	native := readSource(t, Sources, "GofastrNative.swift")
	start := strings.Index(native, "struct MobileDraft:")
	end := strings.Index(native, "final class MobileHost {")
	if start < 0 || end <= start {
		t.Fatal("missing actual renderer DTO boundary")
	}
	return native[start:end]
}

func compileRunChecks(t *testing.T, directory, name, checks, compileErr, runErr string, pre, post []string) string {
	t.Helper()
	checksPath := filepath.Join(directory, name+".swift")
	writeFile(t, checksPath, []byte(checks))
	executable := filepath.Join(directory, name)

	var flags, swiftFiles []string
	for _, arg := range pre {
		if strings.HasSuffix(arg, ".swift") && !strings.HasPrefix(arg, "-") {
			swiftFiles = append(swiftFiles, arg)
		} else {
			flags = append(flags, arg)
		}
	}
	baseSet := make(map[string]bool, len(rendererSourceFiles))
	for _, n := range rendererSourceFiles {
		baseSet[n] = true
	}
	var matchedBase, extraSwift []string
	for _, f := range swiftFiles {
		if bn := filepath.Base(f); baseSet[bn] && filepath.Dir(f) == directory {
			matchedBase = append(matchedBase, bn)
		} else {
			extraSwift = append(extraSwift, f)
		}
	}
	if len(matchedBase) == len(rendererSourceFiles) && slices.Equal(matchedBase, rendererSourceFiles) {
		prepCtx, prepCancel := context.WithTimeout(t.Context(), 5*time.Minute)
		precompiled, err := swiftcheck.Prepare(prepCtx, t, swiftcheck.BaseSpec{
			SDK: "macosx", Partition: "macosx", ModuleName: "GofastrFoundationChecks",
			CompileArgs: flags, Sources: swiftcheck.SourcesFromFS(t, Sources, rendererSourceFiles...),
		})
		prepCancel()
		if err != nil {
			t.Fatalf("%s: %v", compileErr, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
		defer cancel()
		if err := precompiled.LinkExecutable(ctx, directory, executable, true, nil, append(extraSwift, checksPath)...); err != nil {
			t.Fatalf("%s: %v", compileErr, err)
		}
		if runErr != "" {
			if output, err := exec.CommandContext(ctx, executable, post...).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", runErr, err, output)
			}
		}
		return executable
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	arguments := append([]string{"--sdk", "macosx", "swiftc", "-parse-as-library", "-j", strconv.Itoa(swiftcheck.Jobs()), "-module-cache-path", sharedSwiftModuleCache(t, "macosx", directory)}, pre...)
	arguments = append(arguments, checksPath, "-o", executable)
	if output, err := exec.CommandContext(ctx, "xcrun", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", compileErr, err, output)
	}
	if runErr != "" {
		if output, err := exec.CommandContext(ctx, executable, post...).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", runErr, err, output)
		}
	}
	return executable
}

func runFoundationChecks(t *testing.T, name, extraImports, body, compileErr, runErr string, extraFlags []string, post ...string) {
	t.Helper()
	requireSwift(t)
	directory := t.TempDir()
	pre := append(slices.Clone(extraFlags), swiftSources(t, directory, Sources, rendererSourceFiles...)...)
	compileRunChecks(t, directory, name, "import Foundation\n"+extraImports+draftDTOs(t)+body, compileErr, runErr, pre, post)
}

func runExecutableScenarios(t *testing.T, executable, failFmt string, scenarios ...string) {
	t.Helper()
	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.CommandContext(t.Context(), executable, scenario).CombinedOutput(); err != nil {
				t.Fatalf(failFmt, scenario, err, output)
			}
		})
	}
}

func simulatorArchitecture() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return runtime.GOARCH
}

func uikitSimulatorArguments(t *testing.T, directory string, flags ...string) []string {
	t.Helper()
	requireMac(t, "UIKit compilation requires Xcode on macOS")
	sdk, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output()
	if err != nil {
		t.Skipf("no iOS simulator SDK: %v", err)
	}
	return append([]string{"--sdk", "iphonesimulator", "swiftc"},
		append(flags,
			"-target", simulatorArchitecture()+"-apple-ios16.0-simulator",
			"-sdk", strings.TrimSpace(string(sdk)),
			"-module-cache-path", sharedSwiftModuleCache(t, "iphonesimulator", directory))...)
}

func requireXcrun(t *testing.T, fail string, arguments ...string) {
	t.Helper()
	if output, err := exec.Command("xcrun", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", fail, err, output)
	}
}

func checkStrictFoundation(t *testing.T, sdk, failMsg string, files ...string) {
	t.Helper()
	dir := t.TempDir()
	var args []string
	if sdk == "macosx" {
		requireSwift(t)
		args = []string{"--sdk", "macosx", "swiftc", "-parse-as-library", "-typecheck", "-warnings-as-errors",
			"-module-cache-path", sharedSwiftModuleCache(t, "macosx", dir)}
	} else {
		args = uikitSimulatorArguments(t, dir, "-parse-as-library", "-typecheck", "-warnings-as-errors")
	}
	args = append(args, swiftSources(t, dir, Sources, files...)...)
	requireXcrun(t, failMsg, args...)
}

func checkSimZeroWarnings(t *testing.T, failMsg string, extraFlags []string, watched ...string) {
	t.Helper()
	dir := t.TempDir()
	flags := append([]string{"-parse-as-library", "-typecheck"}, extraFlags...)
	args := append(uikitSimulatorArguments(t, dir, flags...), swiftDirectorySources(t, dir, Sources)...)
	output, err := exec.CommandContext(t.Context(), "xcrun", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", failMsg, err, output)
	}
	for line := range strings.SplitSeq(string(output), "\n") {
		if !strings.Contains(line, "warning:") {
			continue
		}
		for _, file := range watched {
			if strings.Contains(line, file) {
				t.Fatalf("unexpected Swift warning in %s:\n%s", file, line)
			}
		}
	}
}

func compileExtUIKitLib(t *testing.T, moduleName, extRel, catalogSwift, libName, failMsg string) {
	t.Helper()
	dir := t.TempDir()
	args := append(uikitSimulatorArguments(t, dir, "-O", "-parse-as-library", "-emit-library", "-module-name", moduleName),
		swiftDirectorySources(t, dir, Sources)...)
	catalog := filepath.Join(dir, "Catalog.swift")
	writeFile(t, catalog, []byte(catalogSwift))
	args = append(args, copyExtSwift(t, dir, extRel), catalog, "-o", filepath.Join(dir, libName))
	requireXcrun(t, failMsg, args...)
}

func requireTokens(t *testing.T, source, message string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if !strings.Contains(source, token) {
			t.Errorf("%s: %s", message, token)
		}
	}
}

func requireTokenMap(t *testing.T, checks map[string][]string, format string) {
	t.Helper()
	for name, tokens := range checks {
		requireTokens(t, readSource(t, Sources, name), fmt.Sprintf(format, name), tokens...)
	}
}

func forbidTokens(t *testing.T, source, message string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if strings.Contains(source, token) {
			t.Errorf("%s: %s", message, token)
		}
	}
}

func runUIKitCatalystChecks(t *testing.T, program string) {
	t.Helper()
	runUIKitCatalystCommandChecks(t, program, nil)
}

func catalystBundleID(prefix, directory string) string {
	var suffix strings.Builder
	for _, r := range filepath.Base(filepath.Dir(directory)) + "-" + filepath.Base(directory) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			suffix.WriteRune(r)
		} else {
			suffix.WriteByte('-')
		}
	}
	return prefix + "." + strings.Trim(suffix.String(), "-")
}

func runUIKitCatalystCommandChecks(t *testing.T, program string, command func(string) (string, error), arguments ...string) {
	t.Helper()
	requireSwift(t)
	dir := t.TempDir()
	fixture := filepath.Join(dir, "UIKitChecks.swift")
	writeFile(t, fixture, []byte(program))
	runUIKitCatalystFileChecks(t, dir, "dev.gofastr.uikit-checks", "UIKitChecks", fixture, "compile UIKit check", "run UIKit check", command, arguments...)
}

func runUIKitCatalystFileChecks(t *testing.T, dir, bundlePrefix, appName, swiftPath, compileErr, runErr string, command func(string) (string, error), arguments ...string) {
	t.Helper()
	requireSwift(t)
	contents := filepath.Join(dir, appName+".app", "Contents")
	must(t, os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700))
	info := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleExecutable</key><string>%s</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`, catalystBundleID(bundlePrefix, dir), appName)
	writeFile(t, filepath.Join(contents, "Info.plist"), []byte(info))
	executable := filepath.Join(contents, "MacOS", appName)
	prepCtx, prepCancel := context.WithTimeout(t.Context(), 5*time.Minute)
	pre, err := swiftcheck.Prepare(prepCtx, t, uikitCatalystBaseSpec(t))
	prepCancel()
	if err != nil {
		t.Fatalf("%s: %v", compileErr, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Minute)
	defer cancel()
	if err := pre.LinkExecutable(ctx, dir, executable, true, nil, swiftPath); err != nil {
		t.Fatalf("%s: %v", compileErr, err)
	}
	run, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	process := exec.CommandContext(run, executable, arguments...)
	if command == nil {
		if output, err := process.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", runErr, err, output)
		}
		return
	}
	input := mustVal(process.StdinPipe())(t)
	output := mustVal(process.StdoutPipe())(t)
	var diagnostics bytes.Buffer
	process.Stderr = &diagnostics
	must(t, process.Start())
	lines := bufio.NewScanner(output)
	for lines.Scan() {
		reply, err := command(lines.Text())
		if err == nil {
			_, err = fmt.Fprintln(input, reply)
		}
		if err != nil {
			t.Error(err)
			break
		}
	}
	if err := lines.Err(); err != nil {
		t.Error(err)
	}
	_ = input.Close()
	if err := process.Wait(); err != nil {
		t.Fatalf("run UIKit command check: %v\n%s", err, diagnostics.String())
	}
}

func handleIOSFileBindStream(line, defaultDir, okJSON string, onBegin func(string), onWrite func()) (string, bool, error) {
	if !strings.HasPrefix(line, "STREAM:") {
		return "", false, nil
	}
	var req struct {
		Op        string `json:"op"`
		ID        string `json:"id"`
		Dir       string `json:"dir"`
		Name      string `json:"name"`
		MediaType string `json:"mediaType"`
		Data      string `json:"data"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "STREAM:")), &req); err != nil {
		return "", true, err
	}
	dir := defaultDir
	if dir == "" {
		dir = req.Dir
	}
	var callErr error
	switch req.Op {
	case "beginImport":
		if onBegin != nil {
			onBegin(req.ID)
		}
		callErr = iosfilebind.BeginImport(req.ID, dir, req.Name, req.MediaType)
	case "writeImport":
		raw, decErr := base64.StdEncoding.DecodeString(req.Data)
		if decErr != nil {
			callErr = decErr
		} else {
			if onWrite != nil {
				onWrite()
			}
			callErr = iosfilebind.WriteImport(req.ID, raw)
		}
	case "finishImport":
		callErr = iosfilebind.FinishImport(req.ID)
	case "finishMultiImport":
		callErr = iosfilebind.FinishMultiImport(req.ID)
	case "check":
		callErr = iosfilebind.Check(req.ID)
	case "cancel":
		iosfilebind.Cancel(req.ID)
	case "release":
		iosfilebind.Release(req.ID)
	default:
		callErr = errors.New("unknown stream op")
	}
	if callErr != nil {
		b, _ := json.Marshal(map[string]string{"error": callErr.Error()})
		return string(b), true, nil
	}
	return okJSON, true, nil
}
