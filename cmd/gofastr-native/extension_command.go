package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/internal/kotlintoolchain"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
)

const extensionUsage = `Usage:
  gofastr-native extension check --pkg <Go package> [--android] [--swift] [--dry-run]
  gofastr-native extension init --name <namespace/v1> --out <new-directory> [--kind file|component|service]
                                [--package <go-package>] [--android-lang java|kotlin] [--dry-run]
  gofastr-native extension gen --pkg <directory> [--lang swift,kotlin,java|all] [--types A,B] [--out <directory>]
                               [--namespace <Name>] [--java-package <package>] [--skeleton] [--check] [--dry-run]

check finds every extension in the package's dependency graph and checks its
manifest, assets, adapter API version, core capabilities, Swift, Java and
Kotlin factory declarations and (with Node installed) its WebView
registration. With --android and an Android SDK it also compiles the
library's Java and Kotlin against the renderer; Kotlin uses $GOFASTR_KOTLINC,
kotlinc on PATH, or the pinned compiler (see gofastr-native kotlin-toolchain).
--java is the older name for --android. With --swift on a Mac with Xcode it
type-checks the library's Swift against the UIKit renderer and the iOS
simulator SDK. It does not run adapters or prove that an app selects the
extension.

init creates a library package inside an existing Go module that requires
gofastr-native. --package defaults to the --out directory name. The Swift type
and Android class are derived from --name: acme.badge/v1 as a component
becomes AcmeBadgeV1Component in package acme.badge.v1. --android-lang kotlin
writes the Android adapter as a .kt file instead of .java.

gen reads the Go package in --pkg and writes Swift Codable structs, Kotlin
data classes and Java classes with org.json helpers for its payload structs,
named after their json tags. --lang takes swift, kotlin, java, all, or a
comma list; the default is Swift plus the manifest's Android language (Kotlin
when its Android sources are .kt files). It starts from --types, or from
structs whose doc comment has a //gofastr:extgen line, or from every exported
struct, and includes the structs and enums they reference. --out defaults to
--pkg. The Swift enum and Kotlin object or Java class holding the types
default to the package name plus "Wire"; the Android package defaults to the
manifest's Android factory package. --skeleton also writes a service or
component adapter for each factory in the manifest, only when the file does
not exist. --check writes nothing and fails when a generated file is missing
or out of date.
`

func extensionCommand(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, extensionUsage)
		return 0
	}
	flags := flag.NewFlagSet("extension "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, extensionUsage) }
	dry := flags.Bool("dry-run", false, "print steps without commands or writes")
	var pkg, name, directory, kind, goPackage, androidLang string
	var android, java, swift bool
	var gen extensionGenFlags
	switch args[0] {
	case "check":
		flags.StringVar(&pkg, "pkg", "", "compiled Go package")
		flags.BoolVar(&android, "android", false, "also compile Android Java and Kotlin against the SDK and renderer")
		flags.BoolVar(&java, "java", false, "older name for --android")
		flags.BoolVar(&swift, "swift", false, "also type-check Swift against the UIKit renderer (macOS with Xcode)")
	case "init":
		flags.StringVar(&name, "name", "", "versioned extension identity")
		flags.StringVar(&directory, "out", "", "new library directory")
		flags.StringVar(&kind, "kind", "file", "file, component or service")
		flags.StringVar(&goPackage, "package", "", "Go package name (default: the --out directory name)")
		flags.StringVar(&androidLang, "android-lang", "java", "Android adapter language: java or kotlin")
	case "gen":
		flags.StringVar(&pkg, "pkg", "", "Go package directory")
		flags.StringVar(&gen.lang, "lang", "", "swift, kotlin, java, all or a comma list (default: Swift plus the manifest's Android language)")
		flags.StringVar(&gen.types, "types", "", "comma-separated root struct names")
		flags.StringVar(&directory, "out", "", "output directory (default: --pkg)")
		flags.StringVar(&gen.namespace, "namespace", "", "Swift enum and Kotlin or Java class name (default: <Package>Wire)")
		flags.StringVar(&gen.javaPackage, "java-package", "", "Kotlin and Java package (default: the manifest's Android factory package)")
		flags.BoolVar(&gen.skeleton, "skeleton", false, "also write adapter skeletons that do not exist yet")
		flags.BoolVar(&gen.check, "check", false, "fail when generated files are missing or out of date; write nothing")
	default:
		fmt.Fprintf(stderr, "unknown extension command %q\n%s", args[0], extensionUsage)
		return 2
	}
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "unexpected extension arguments:", flags.Args())
		return 2
	}
	if args[0] == "gen" {
		gen.pkg, gen.out, gen.dryRun = pkg, directory, *dry
		return extensionGen(gen, stdout, stderr)
	}
	runner := &runner{ctx: ctx, out: stdout, dryRun: *dry}
	if args[0] == "init" {
		if androidLang != "java" && androidLang != "kotlin" {
			fmt.Fprintf(stderr, "extension init: --android-lang must be java or kotlin, not %q\n", androidLang)
			return 2
		}
		if err := scaffoldExtension(runner, name, kind, directory, goPackage, androidLang); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if pkg == "" || strings.HasPrefix(pkg, "-") {
		fmt.Fprintln(stderr, "extension check requires --pkg <Go package>, not a go list flag")
		return 2
	}
	definitions, err := discoverAllExtensions(runner, pkg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *dry {
		fmt.Fprintln(stdout, "NOT RUN: manifest, asset, identity, capability and factory checks (dry run; no commands or writes)")
		return 0
	}
	if len(definitions) == 0 {
		fmt.Fprintf(stdout, "FAIL: no compiled extensions in the dependency graph of %s; check --pkg\n", pkg)
		return 1
	}
	printExtensionReport(stdout, definitions)
	failures := lintExtensions(ctx, stdout, definitions)
	if android || java {
		failures += compileExtensionAndroid(ctx, stdout, definitions)
	} else {
		fmt.Fprintln(stdout, "NOT CHECKED: Android compilation (pass --android with an Android SDK)")
	}
	if swift {
		failures += checkExtensionSwift(ctx, stdout, definitions)
	} else {
		fmt.Fprintln(stdout, "NOT CHECKED: Swift compilation (pass --swift on a Mac with Xcode)")
	}
	fmt.Fprintln(stdout, "NOT CHECKED: adapter behavior on a device and per-app selection; build the consuming app for each renderer")
	if failures > 0 {
		fmt.Fprintf(stdout, "FAIL: %d problem(s)\n", failures)
		return 1
	}
	fmt.Fprintf(stdout, "PASS: %d compiled extension(s)\n", len(definitions))
	return 0
}

// lintExtensions prints extensionlint's findings for every library and
// returns how many are errors.
func lintExtensions(ctx context.Context, output io.Writer, definitions []compiledExtension) int {
	failures, noNode := 0, false
	for _, definition := range definitions {
		assets := assetDir(definition.directory)
		problems := extensionlint.Static(definition.manifest, assets)
		registration, err := extensionlint.Registration(ctx, definition.manifest, assets)
		if errors.Is(err, extensionlint.ErrNoNode) {
			noNode = true
		} else if err != nil {
			problems = append(problems, extensionlint.Problem{Asset: definition.manifest.WebView.Script, Message: err.Error()})
		}
		problems = append(problems, registration...)
		for _, problem := range problems {
			fmt.Fprintf(output, "%s: %s\n", definition.manifest.Name, problem)
		}
		failures += len(extensionlint.Errors(problems))
	}
	if noNode {
		fmt.Fprintln(output, "NOT CHECKED: WebView registration (node is not on PATH)")
	}
	return failures
}

// compileExtensionAndroid compiles each library's Java and Kotlin against
// the Android SDK and the bundled renderer, reporting errors against the
// library's own files.
func compileExtensionAndroid(ctx context.Context, output io.Writer, definitions []compiledExtension) int {
	sdk, err := findAndroidSDK(false)
	if err != nil {
		fmt.Fprintf(output, "NOT CHECKED: Android compilation: %v\n", err)
		return 0
	}
	if _, err := os.Stat(sdk.androidJar); err != nil {
		fmt.Fprintf(output, "NOT CHECKED: Android compilation: %v\n", err)
		return 0
	}
	directory, err := os.MkdirTemp("", "gofastr-extension-android-")
	if err != nil {
		fmt.Fprintf(output, "NOT CHECKED: Android compilation: %v\n", err)
		return 0
	}
	defer os.RemoveAll(directory)
	base, err := prepareAndroidRenderer(&runner{ctx: ctx, out: io.Discard}, directory)
	if err != nil {
		fmt.Fprintf(output, "error: preparing Android renderer: %v\n", err)
		return 1
	}
	failures := 0
	for index, definition := range definitions {
		android := definition.manifest.Android
		if android == nil {
			continue
		}
		if len(android.Bind) > 0 {
			fmt.Fprintf(output, "%s: NOT CHECKED: Android compilation (the library binds Go packages; build the app to compile it)\n", definition.manifest.Name)
			continue
		}
		sources := append([]string(nil), base...)
		for _, source := range android.Sources {
			if _, err := extensionAsset(definition.directory, source, 512*1024); err != nil {
				fmt.Fprintf(output, "%s: error: %s: %v\n", definition.manifest.Name, source, err)
				failures++
				continue
			}
			sources = append(sources, filepath.Join(definition.directory, filepath.FromSlash(source)))
		}
		classes := filepath.Join(directory, "classes-"+strconv.Itoa(index))
		classpath := []string{sdk.androidJar}
		language := "Java"
		if android.HasKotlin() {
			language = "Java and Kotlin"
			quiet := &runner{ctx: ctx, out: io.Discard}
			toolchain, err := resolveKotlin(&runner{ctx: ctx, out: output}, "")
			if err != nil {
				fmt.Fprintf(output, "%s: NOT CHECKED: Kotlin compilation: %v\n", definition.manifest.Name, err)
				continue
			}
			args := toolchain.Args(classes, sources, kotlintoolchain.Options{Classpath: classpath, Android: true})
			command := quiet.command(toolchain.Command[0], append(slices.Clone(toolchain.Command[1:]), args...)...)
			if result, err := command.CombinedOutput(); err != nil {
				failures++
				fmt.Fprintf(output, "%s: error: Kotlin does not compile against adapter API %d:\n", definition.manifest.Name, extension.APIVersion)
				printCompilerOutput(output, result)
				continue
			}
			classpath = append(classpath, toolchain.Stdlib, classes)
			sources = javaSources(sources)
		}
		args := append([]string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath", strings.Join(classpath, string(os.PathListSeparator)), "-d", classes}, sources...)
		command := exec.CommandContext(ctx, sdk.javac, args...)
		result, err := command.CombinedOutput()
		if err != nil {
			failures++
			fmt.Fprintf(output, "%s: error: Java does not compile against adapter API %d:\n", definition.manifest.Name, extension.APIVersion)
			printCompilerOutput(output, result)
			continue
		}
		fmt.Fprintf(output, "%s: %s compiles against the Android SDK and adapter API %d\n", definition.manifest.Name, language, extension.APIVersion)
	}
	return failures
}

func printCompilerOutput(output io.Writer, result []byte) {
	for _, line := range strings.Split(strings.TrimSpace(string(result)), "\n") {
		if !strings.HasPrefix(line, "Picked up ") && !strings.HasPrefix(line, "Note: ") {
			fmt.Fprintf(output, "    %s\n", line)
		}
	}
}

// checkExtensionSwift type-checks each library's Swift, with the factory
// catalog an app build generates, against the UIKit renderer and the iOS
// simulator SDK.
func checkExtensionSwift(ctx context.Context, output io.Writer, definitions []compiledExtension) int {
	if runtime.GOOS != "darwin" {
		fmt.Fprintln(output, "NOT CHECKED: Swift compilation (needs macOS with Xcode)")
		return 0
	}
	quiet := &runner{ctx: ctx, out: io.Discard}
	sdk, err := quiet.output("find the iOS simulator SDK", "", "xcrun", "--sdk", "iphonesimulator", "--show-sdk-path")
	if err != nil || strings.TrimSpace(sdk) == "" {
		fmt.Fprintf(output, "NOT CHECKED: Swift compilation (no iOS simulator SDK; install Xcode): %v\n", err)
		return 0
	}
	sdk = strings.TrimSpace(sdk)
	directory, err := os.MkdirTemp("", "gofastr-extension-swift-")
	if err != nil {
		fmt.Fprintf(output, "NOT CHECKED: Swift compilation: %v\n", err)
		return 0
	}
	defer os.RemoveAll(directory)
	renderer, err := copyIOSLibrary(quiet, renderios.Sources, filepath.Join(directory, "renderer"), "UIKit renderer")
	if err != nil {
		fmt.Fprintf(output, "error: preparing UIKit renderer: %v\n", err)
		return 1
	}
	failures := 0
	for index, definition := range definitions {
		if !definition.manifest.HasIOS() || definition.manifest.IOS.Factory == "" {
			continue
		}
		extensionDir := filepath.Join(directory, "extension-"+strconv.Itoa(index))
		if err := os.MkdirAll(extensionDir, 0o700); err != nil {
			fmt.Fprintf(output, "NOT CHECKED: Swift compilation: %v\n", err)
			return failures
		}
		copied, err := copyIOSExtensions(quiet, []compiledExtension{definition}, extensionDir)
		if err != nil {
			failures++
			fmt.Fprintf(output, "%s: error: %v\n", definition.manifest.Name, err)
			continue
		}
		args := []string{"--sdk", "iphonesimulator", "swiftc", "-typecheck", "-parse-as-library",
			"-module-name", "GofastrHost", "-target", simArch() + "-apple-ios" + minIOS + "-simulator", "-sdk", sdk}
		args = append(append(append(args, renderer...), copied...), iosFrameworkArgs([]compiledExtension{definition})...)
		result, err := quiet.command("xcrun", args...).CombinedOutput()
		if err != nil {
			failures++
			fmt.Fprintf(output, "%s: error: Swift does not compile against the UIKit renderer and adapter API %d:\n", definition.manifest.Name, extension.APIVersion)
			for _, line := range strings.Split(strings.TrimSpace(string(result)), "\n") {
				fmt.Fprintf(output, "    %s\n", swiftSourceName(line, definition))
			}
			continue
		}
		fmt.Fprintf(output, "%s: Swift compiles against the UIKit renderer, the iOS simulator SDK and adapter API %d\n", definition.manifest.Name, extension.APIVersion)
	}
	return failures
}

// swiftSourceName replaces the copied file names in a compiler line with
// the library's own source names.
func swiftSourceName(line string, definition compiledExtension) string {
	digest := sha256.Sum256([]byte(definition.manifest.Name))
	for index, source := range definition.manifest.IOS.Sources {
		copied := fmt.Sprintf("ext-%x-%d.swift", digest[:8], index)
		if at := strings.Index(line, copied); at >= 0 {
			start := strings.LastIndexAny(line[:at], " \t") + 1
			line = line[:start] + filepath.Join(definition.directory, filepath.FromSlash(source)) + line[at+len(copied):]
		}
	}
	return line
}

func printExtensionReport(output io.Writer, definitions []compiledExtension) {
	for _, definition := range definitions {
		manifest := definition.manifest
		kind := manifest.Kind
		if kind == "" {
			kind = extension.FileKind
		}
		fmt.Fprintf(output, "extension %s kind=%s api=%d\n", manifest.Name, kind, manifest.APIVersion())
		fmt.Fprintf(output, "  manifest %s/%s\n", definition.directory, extension.ManifestName)
		if manifest.HasIOS() {
			fmt.Fprintf(output, "  factory %s\n", manifest.IOS.Factory)
		}
		capabilities := append([]string(nil), manifest.Capabilities...)
		sort.Strings(capabilities)
		for _, capability := range capabilities {
			fmt.Fprintf(output, "  capability %s\n", capability)
		}
		for _, source := range manifest.IOS.Sources {
			fmt.Fprintf(output, "  swift %s\n", source)
		}
		for _, service := range manifest.IOS.BonjourServices {
			fmt.Fprintf(output, "  ios bonjour %s\n", service)
		}
		for _, framework := range manifest.IOS.Frameworks {
			fmt.Fprintf(output, "  ios framework %s\n", framework)
		}
		for _, framework := range manifest.IOS.WeakFrameworks {
			fmt.Fprintf(output, "  ios weak framework %s\n", framework)
		}
		for _, key := range slices.Sorted(maps.Keys(manifest.IOS.UsageDescriptions)) {
			fmt.Fprintf(output, "  ios usage %s\n", key)
		}
		for _, replaced := range manifest.Replaces {
			fmt.Fprintf(output, "  replaces %s\n", replaced)
		}
		if manifest.Android != nil {
			fmt.Fprintf(output, "  android factory %s\n", extension.JavaClass(manifest.Android.Factory))
			for _, source := range manifest.Android.Sources {
				if strings.HasSuffix(source, ".kt") {
					fmt.Fprintf(output, "  kotlin %s\n", source)
				} else {
					fmt.Fprintf(output, "  java %s\n", source)
				}
			}
			for _, query := range manifest.Android.Queries {
				fmt.Fprintf(output, "  android query %s\n", query)
			}
			for _, feature := range manifest.Android.Features {
				fmt.Fprintf(output, "  android feature %s required=%t\n", feature.Name, feature.Required)
			}
		}
		if manifest.HasWebView() {
			fmt.Fprintf(output, "  webview %s\n", manifest.WebView.Script)
		}
	}
	fmt.Fprintf(output, "%d compiled extension(s); manifests and assets read, no identity/capability/factory collisions\n", len(definitions))
}
