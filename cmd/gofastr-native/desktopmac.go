package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	rendermacos "github.com/DonaldMurillo/gofastr-native/render/macos"
)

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
	bindArgs := append(append([]string{"bind", "-target=macos", "-macosversion=" + a.MacMinOS}, goLDFlags(false, false)...), "-o", xcf, a.PkgPath)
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
	sources, err := prepareMacOSHost(r, a, filepath.Join(work, "macos"))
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
	args := []string{"--sdk", "macosx", "swiftc", "-parse-as-library"}
	// Always optimize: macOS has no release profile yet, so this is the app people ship.
	args = append(args, swiftCompileFlags("macosx", true, r.dryRun)...)
	args = append(args, "-module-name", "GofastrHost",
		"-target", macArch()+"-apple-macos"+a.MacMinOS, "-sdk", sdk, "-F", slice, "-framework", a.Prefix,
		"-framework", "AppKit", "-framework", "Foundation", "-framework", "Security", "-framework", "CoreFoundation", "-lresolv",
		"-o", filepath.Join(contents, "MacOS", a.Exe))
	if a.Renderer == "webview" {
		args = append(args, "-framework", "WebKit")
	}
	if err := r.run("compile the Swift host and link the Go framework", "xcrun", append(args, sources...)...); err != nil {
		return "", err
	}
	if err := finalizeMacBundle(r, a, appDir, contents, work); err != nil {
		return "", err
	}
	return appDir, nil
}

func prepareMacOSHost(r *runner, a app, directory string) ([]string, error) {
	src := filepath.Join(directory, "App.swift")
	if a.Renderer == "webview" {
		err := r.do("generate the Swift web host", func() error { return writeRendered("templates/macos/WebApp.swift.tmpl", src, a) })
		return []string{src}, err
	}
	if err := r.do("generate the Swift host", func() error { return writeRendered("templates/macos/App.swift.tmpl", src, a) }); err != nil {
		return nil, err
	}
	renderer, err := copyIOSLibrary(r, rendermacos.Sources, filepath.Join(directory, "renderer"), "AppKit renderer")
	if err != nil {
		return nil, err
	}
	return append([]string{src}, renderer...), nil
}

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

func runMacOS(r *runner, a app, appDir string, opts runOpts) error {
	if opts.screenshot != "" {
		return fmt.Errorf("--screenshot is not supported for --platform macos yet")
	}
	if err := r.run("open the app", "open", "-n", appDir); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "\nRunning %s.\n  Logs:  log stream --predicate 'process == \"%s\"'\n", a.Name, a.Exe)
	return nil
}

func macArch() string { return simArch() }
