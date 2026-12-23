//gofastr:test-reads extension/arkit/GofastrAR.swift extension/maps/GofastrMaps.swift extension/media/GofastrMedia.swift nativeui/testdata/text_input_fit.json cmd/gofastr-native/templates/ios/App.swift.tmpl render/webview/

package ios

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
)

// sharedSwiftModuleCache returns a process- and cross-package-shared
// Clang/Swift module cache directory partitioned by target kind ("macosx",
// "iphonesimulator", "maccatalyst") so repeated swiftc invocations reuse
// compiled SDK modules.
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
		SDK:         "macosx",
		Partition:   "maccatalyst",
		Target:      simulatorArchitecture() + "-apple-ios16.0-macabi",
		ModuleName:  "UIKitChecks",
		CompileArgs: []string{"-F", frameworks},
		LinkArgs:    []string{"-F", frameworks},
		Sources:     swiftcheck.SourcesFromFS(t, Sources),
	}
}

// requireSwift skips executable Swift checks unless the macOS toolchain is present.
func requireSwift(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("executable Swift Foundation checks require macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("the Swift toolchain is not installed")
	}
}

// rendererSourceFiles lists every renderer Swift source compiled by the executable Foundation checks.
var rendererSourceFiles = []string{
	"GofastrComponents.swift", "GofastrComponentExtensions.swift", "GofastrActions.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrBookmarks.swift", "GofastrFolderImport.swift", "GofastrMediaPicker.swift",
	"GofastrPresentation.swift", "GofastrImages.swift", "GofastrAttachments.swift", "GofastrServices.swift", "GofastrServiceExtensions.swift", "GofastrExtensionHost.swift", "GofastrSwiftUIBridge.swift",
	"GofastrIncomingShares.swift", "GofastrSecureStorage.swift", "GofastrCalendar.swift", "GofastrWidgets.swift", "GofastrLocation.swift", "GofastrScanner.swift", "GofastrBackgroundRefresh.swift", "GofastrIAPWire.swift",
	"GofastrDeviceSnapshots.swift", "GofastrSpeechSession.swift",
	"GofastrWebLinks.swift", "GofastrARPlacement.swift", "GofastrPushInbox.swift", "GofastrNotifications.swift", "GofastrClipboard.swift",
	"GofastrPDFPreview.swift", "GofastrPrint.swift",
	"GofastrStoreReview.swift", "GofastrPasskeys.swift", "GofastrAudio.swift",
	"GofastrSystemHandoff.swift",
}

// readSource returns one source file of fsys as a string.
func readSource(t *testing.T, fsys fs.FS, name string) string {
	t.Helper()
	source, err := fs.ReadFile(fsys, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(source)
}

// swiftSources materializes the named sources into directory and returns their paths.
func swiftSources(t *testing.T, directory string, fsys fs.FS, names ...string) []string {
	t.Helper()
	paths := make([]string, 0, len(names))
	for _, name := range names {
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, []byte(readSource(t, fsys, name)), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	return paths
}

// swiftDirectorySources materializes every .swift file of sources into directory.
func swiftDirectorySources(t *testing.T, directory string, sources fs.FS) []string {
	t.Helper()
	entries, err := fs.ReadDir(sources, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".swift") {
			names = append(names, entry.Name())
		}
	}
	return swiftSources(t, directory, sources, names...)
}

// draftDTOs returns the binding-independent DTO slice of GofastrNative.swift.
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

// compileRunChecks compiles checks (after the pre source paths and swiftc flags)
// into the executable named name inside directory, then runs it with post
// arguments. compileErr and runErr keep each check's failure wording; an empty
// runErr skips execution and only the executable path is returned.
func compileRunChecks(t *testing.T, directory, name, checks, compileErr, runErr string, pre, post []string) string {
	t.Helper()
	checksPath := filepath.Join(directory, name+".swift")
	if err := os.WriteFile(checksPath, []byte(checks), 0o600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(directory, name)

	// When pre includes the full rendererSourceFiles base, reuse precompiled
	// object files from the shared Swift object cache instead of recompiling
	// all 35 Foundation sources per test.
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
	var matchedBase []string
	var extraSwift []string
	for _, f := range swiftFiles {
		bn := filepath.Base(f)
		if baseSet[bn] && filepath.Dir(f) == directory {
			matchedBase = append(matchedBase, bn)
		} else {
			extraSwift = append(extraSwift, f)
		}
	}
	if len(matchedBase) == len(rendererSourceFiles) && slices.Equal(matchedBase, rendererSourceFiles) {
		prepCtx, prepCancel := context.WithTimeout(t.Context(), 5*time.Minute)
		precompiled, err := swiftcheck.Prepare(prepCtx, t, swiftcheck.BaseSpec{
			SDK:         "macosx",
			Partition:   "macosx",
			ModuleName:  "GofastrFoundationChecks",
			CompileArgs: flags,
			Sources:     swiftcheck.SourcesFromFS(t, Sources, rendererSourceFiles...),
		})
		prepCancel()
		if err != nil {
			t.Fatalf("%s: %v", compileErr, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
		defer cancel()
		allExtras := append(extraSwift, checksPath)
		if err := precompiled.LinkExecutable(ctx, directory, executable, true, nil, allExtras...); err != nil {
			t.Fatalf("%s: %v", compileErr, err)
		}
		if runErr != "" {
			if output, err := exec.CommandContext(ctx, executable, post...).CombinedOutput(); err != nil {
				t.Fatalf("%s: %v\n%s", runErr, err, output)
			}
		}
		return executable
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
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

// simulatorArchitecture maps the host architecture onto the Swift target triple.
func simulatorArchitecture() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return runtime.GOARCH
}

// uikitSimulatorArguments builds the shared iOS simulator swiftc argument
// header around the per-check flags; it skips unless the simulator SDK exists.
func uikitSimulatorArguments(t *testing.T, directory string, flags ...string) []string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("UIKit compilation requires Xcode on macOS")
	}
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

// requireXcrun runs xcrun with arguments and fails with fail as the message.
func requireXcrun(t *testing.T, fail string, arguments ...string) {
	t.Helper()
	if output, err := exec.Command("xcrun", arguments...).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", fail, err, output)
	}
}

// requireTokens fails when source no longer contains any token.
func requireTokens(t *testing.T, source, message string, tokens ...string) {
	t.Helper()
	for _, token := range tokens {
		if !strings.Contains(source, token) {
			t.Errorf("%s: %s", message, token)
		}
	}
}

// requireTokenMap applies requireTokens to every checked source file; format
// receives the file name as its single argument.
func requireTokenMap(t *testing.T, checks map[string][]string, format string) {
	t.Helper()
	for name, tokens := range checks {
		requireTokens(t, readSource(t, Sources, name), fmt.Sprintf(format, name), tokens...)
	}
}

// runUIKitCatalystChecks executes UIKit on the macOS test host with a real application bundle.
func runUIKitCatalystChecks(t *testing.T, program string) {
	t.Helper()
	runUIKitCatalystCommandChecks(t, program, nil)
}

func catalystBundleID(prefix, directory string) string {
	// Derive an isolated CFBundleIdentifier per test TempDir so parallel
	// Catalyst processes do not share a UserDefaults domain or Application
	// Support directory.
	var suffix strings.Builder
	for _, r := range filepath.Base(filepath.Dir(directory)) + "-" + filepath.Base(directory) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-':
			suffix.WriteRune(r)
		default:
			suffix.WriteByte('-')
		}
	}
	return prefix + "." + strings.Trim(suffix.String(), "-")
}

func runUIKitCatalystCommandChecks(t *testing.T, program string, command func(string) (string, error), arguments ...string) {
	t.Helper()
	requireSwift(t)
	directory := t.TempDir()
	contents := filepath.Join(directory, "UIKitChecks.app", "Contents")
	if err := os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700); err != nil {
		t.Fatal(err)
	}
	info := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleExecutable</key><string>UIKitChecks</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>`, catalystBundleID("dev.gofastr.uikit-checks", directory))
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(info), 0o600); err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(directory, "UIKitChecks.swift")
	if err := os.WriteFile(fixture, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	executable := filepath.Join(contents, "MacOS", "UIKitChecks")
	prepCtx, prepCancel := context.WithTimeout(t.Context(), 5*time.Minute)
	pre, err := swiftcheck.Prepare(prepCtx, t, uikitCatalystBaseSpec(t))
	prepCancel()
	if err != nil {
		t.Fatalf("compile UIKit check: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	if err := pre.LinkExecutable(ctx, directory, executable, true, nil, fixture); err != nil {
		t.Fatalf("compile UIKit check: %v", err)
	}
	run, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	process := exec.CommandContext(run, executable, arguments...)
	if command == nil {
		if output, err := process.CombinedOutput(); err != nil {
			t.Fatalf("run UIKit check: %v\n%s", err, output)
		}
		return
	}
	input, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var diagnostics bytes.Buffer
	process.Stderr = &diagnostics
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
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
