package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	rendermacos "github.com/DonaldMurillo/gofastr-native/render/macos"
)

// The macOS build, like the iOS one, never touches an Xcode project:
//
//	gomobile bind -target=macos -> <Prefix>.xcframework
//	swiftc                      -> the host executable (App.swift and the
//	                               AppKit renderer, or for --renderer webview
//	                               WebApp.swift's WKWebView host, linked to
//	                               the framework)
//	Info.plist                  -> written from a template
//	codesign -s -               -> ad-hoc signature
//
// The app is built for this Mac's architecture.

// macHostOS is the operating system the build runs on; tests replace it.
var macHostOS = runtime.GOOS

// buildMacOS builds <Exe>.app for --platform macos.
func buildMacOS(r *runner, a app, out string) (string, error) {
	if macHostOS != "darwin" && !r.dryRun {
		return "", fmt.Errorf("--platform macos builds only on macOS (it needs Xcode's Swift compiler and SDK)")
	}
	if err := checkBindExports(r, a.PkgPath, a.Renderer, "", "darwin"); err != nil {
		return "", err
	}
	if a.Renderer == "webview" {
		// The web view loads the app from the same gofastr://app origin as
		// on iOS.
		a = a.forIOS()
	}
	work := filepath.Join(out, "work")
	bin := filepath.Join(work, "bin")
	if err := bootstrapGomobile(r, bin); err != nil {
		return "", err
	}
	sdk, err := r.output("find the macOS SDK", "<macosx-sdk>", "xcrun", "--sdk", "macosx", "--show-sdk-path")
	if err != nil {
		return "", fmt.Errorf("%w\n    (is Xcode installed and selected? xcode-select -p)", err)
	}
	xcf := filepath.Join(work, a.Prefix+".xcframework")
	bindArgs := append([]string{"bind", "-target=macos", "-macosversion=" + a.MacMinOS}, goLDFlags(false, false)...)
	bindArgs = append(bindArgs, "-o", xcf, a.PkgPath)
	if a.Renderer == "native" {
		bindArgs = append(bindArgs, "github.com/DonaldMurillo/gofastr-native/render/macos/macfilebind")
	}
	if err := r.run("bind the Go app as a macOS framework", filepath.Join(bin, "gomobile"), bindArgs...); err != nil {
		return "", err
	}
	slice := filepath.Join(xcf, "<macos-slice>")
	if !r.dryRun {
		if slice, err = macOSSlice(xcf, a.Prefix); err != nil {
			return "", err
		}
	}
	host := filepath.Join(work, "macos")
	sources, err := prepareMacOSHost(r, a, host)
	if err != nil {
		return "", err
	}
	appDir := filepath.Join(out, a.Exe+".app")
	contents := filepath.Join(appDir, "Contents")
	if err := r.do("create "+appDir, func() error {
		if err := os.RemoveAll(appDir); err != nil {
			return err
		}
		return os.MkdirAll(filepath.Join(contents, "MacOS"), 0o700)
	}); err != nil {
		return "", err
	}
	args := []string{"--sdk", "macosx", "swiftc",
		"-parse-as-library", "-O",
		// The executable shares the Go framework's name, so the module is
		// named apart from it (see buildIOSFor).
		"-module-name", "GofastrHost",
		"-target", macArch() + "-apple-macos" + a.MacMinOS, "-sdk", sdk,
		"-F", slice, "-framework", a.Prefix,
		// The Go runtime resolves DNS and verifies certificates through
		// these; a static framework does not carry its link flags.
		"-framework", "AppKit", "-framework", "Foundation", "-framework", "Security", "-framework", "CoreFoundation", "-lresolv",
		"-o", filepath.Join(contents, "MacOS", a.Exe)}
	if a.Renderer == "webview" {
		args = append(args, "-framework", "WebKit")
	}
	args = append(args, sources...)
	if err := r.run("compile the Swift host and link the Go framework", "xcrun", args...); err != nil {
		return "", err
	}
	if err := addMacIcon(r, a, contents, work); err != nil {
		return "", err
	}
	if err := r.do("write Info.plist into the bundle", func() error {
		return writeRendered("templates/macos/Info.plist.tmpl", filepath.Join(contents, "Info.plist"), a)
	}); err != nil {
		return "", err
	}
	if err := r.run("sign the bundle ad hoc", "codesign", "--force", "--sign", "-", "--timestamp=none", appDir); err != nil {
		return "", err
	}
	return appDir, nil
}

// prepareMacOSHost writes the generated host and copies the AppKit
// renderer, returning the Swift files to compile. The web host is one file.
func prepareMacOSHost(r *runner, a app, directory string) ([]string, error) {
	src := filepath.Join(directory, "App.swift")
	if a.Renderer == "webview" {
		err := r.do("generate the Swift web host", func() error {
			return writeRendered("templates/macos/WebApp.swift.tmpl", src, a)
		})
		return []string{src}, err
	}
	if err := r.do("generate the Swift host", func() error {
		return writeRendered("templates/macos/App.swift.tmpl", src, a)
	}); err != nil {
		return nil, err
	}
	renderer, err := copyIOSLibrary(r, rendermacos.Sources, filepath.Join(directory, "renderer"), "AppKit renderer")
	if err != nil {
		return nil, err
	}
	return append([]string{src}, renderer...), nil
}

// macOSSlice finds the framework directory gomobile wrote for macOS inside
// the xcframework.
func macOSSlice(xcf, prefix string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(xcf, "macos-*", prefix+".framework"))
	if err != nil {
		return "", err
	}
	if len(matches) != 1 {
		return "", fmt.Errorf("want one macOS slice in %s, found %d (gomobile bind -target=macos should have written one)", xcf, len(matches))
	}
	return filepath.Dir(matches[0]), nil
}

// runMacOS opens the built app.
func runMacOS(r *runner, a app, appDir string, opts runOpts) error {
	if opts.screenshot != "" {
		// A screen capture would include whatever else is on the screen.
		return fmt.Errorf("--screenshot is not supported for --platform macos yet")
	}
	if err := r.run("open the app", "open", "-n", appDir); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "\nRunning %s.\n  Logs:  log stream --predicate 'process == \"%s\"'\n", a.Name, a.Exe)
	return nil
}

// macArch is the architecture of this Mac, as swiftc names it.
func macArch() string {
	if runtime.GOARCH == "amd64" {
		return "x86_64"
	}
	return "arm64"
}
