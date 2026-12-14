package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
)

const extensionUsage = `Usage:
  gofastr-native extension check --pkg <Go package> [--java] [--dry-run]
  gofastr-native extension init --name <namespace/v1> --out <new-directory> [--kind file|component|service]
                                [--package <go-package>] [--dry-run]
  gofastr-native extension gen --pkg <directory> [--lang swift|java|all] [--types A,B] [--out <directory>]
                               [--namespace <Name>] [--java-package <package>] [--skeleton] [--check] [--dry-run]

check finds every extension in the package's dependency graph and checks its
manifest, assets, adapter API version, core capabilities, Swift and Java
factory declarations and (with Node installed) its WebView registration. With
--java and an Android SDK it also compiles the library's Java. It does not run
adapters or prove that an app selects the extension.

init creates a library package inside an existing Go module that requires
gofastr-native. --package defaults to the --out directory name. The Swift type
and Java class are derived from --name: acme.badge/v1 as a component becomes
AcmeBadgeV1Component in Java package acme.badge.v1.

gen reads the Go package in --pkg and writes Swift Codable structs and Java
classes with org.json helpers for its payload structs, named after their
json tags. It starts from --types, or from structs whose doc comment has a
//gofastr:extgen line, or from every exported struct, and includes the
structs they reference. --out defaults to --pkg. The Swift enum and Java class
holding the types default to the package name plus "Wire"; the Java package
defaults to the manifest's Android factory package. --skeleton also writes a
service or component adapter for each factory in the manifest, only when the
file does not exist. --check writes nothing and fails when a generated file
is missing or out of date.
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
	var pkg, name, directory, kind, goPackage string
	var java bool
	var gen extensionGenFlags
	switch args[0] {
	case "check":
		flags.StringVar(&pkg, "pkg", "", "compiled Go package")
		flags.BoolVar(&java, "java", false, "also compile Android Java against the SDK and renderer")
	case "init":
		flags.StringVar(&name, "name", "", "versioned extension identity")
		flags.StringVar(&directory, "out", "", "new library directory")
		flags.StringVar(&kind, "kind", "file", "file, component or service")
		flags.StringVar(&goPackage, "package", "", "Go package name (default: the --out directory name)")
	case "gen":
		flags.StringVar(&pkg, "pkg", "", "Go package directory")
		flags.StringVar(&gen.lang, "lang", "all", "swift, java or all")
		flags.StringVar(&gen.types, "types", "", "comma-separated root struct names")
		flags.StringVar(&directory, "out", "", "output directory (default: --pkg)")
		flags.StringVar(&gen.namespace, "namespace", "", "Swift enum and Java class name (default: <Package>Wire)")
		flags.StringVar(&gen.javaPackage, "java-package", "", "Java package (default: the manifest's Android factory package)")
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
		if err := scaffoldExtension(runner, name, kind, directory, goPackage); err != nil {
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
	if java {
		failures += compileExtensionJava(ctx, stdout, definitions)
	} else {
		fmt.Fprintln(stdout, "NOT CHECKED: Java compilation (pass --java with an Android SDK)")
	}
	fmt.Fprintln(stdout, "NOT CHECKED: Swift compilation, adapter behavior on a device, and per-app selection; build the consuming app for each renderer")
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

// compileExtensionJava compiles each library's Java against the Android SDK
// and the bundled renderer, reporting errors against the library's own files.
func compileExtensionJava(ctx context.Context, output io.Writer, definitions []compiledExtension) int {
	sdk, err := findAndroidSDK(false)
	if err != nil {
		fmt.Fprintf(output, "NOT CHECKED: Java compilation: %v\n", err)
		return 0
	}
	if _, err := os.Stat(sdk.androidJar); err != nil {
		fmt.Fprintf(output, "NOT CHECKED: Java compilation: %v\n", err)
		return 0
	}
	directory, err := os.MkdirTemp("", "gofastr-extension-java-")
	if err != nil {
		fmt.Fprintf(output, "NOT CHECKED: Java compilation: %v\n", err)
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
			fmt.Fprintf(output, "%s: NOT CHECKED: Java compilation (the library binds Go packages; build the app to compile it)\n", definition.manifest.Name)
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
		args := append([]string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath", sdk.androidJar, "-d", classes}, sources...)
		command := exec.CommandContext(ctx, sdk.javac, args...)
		result, err := command.CombinedOutput()
		if err != nil {
			failures++
			fmt.Fprintf(output, "%s: error: Java does not compile against adapter API %d:\n", definition.manifest.Name, extension.APIVersion)
			for _, line := range strings.Split(strings.TrimSpace(string(result)), "\n") {
				if !strings.HasPrefix(line, "Picked up ") && !strings.HasPrefix(line, "Note: ") {
					fmt.Fprintf(output, "    %s\n", line)
				}
			}
			continue
		}
		fmt.Fprintf(output, "%s: Java compiles against the Android SDK and adapter API %d\n", definition.manifest.Name, extension.APIVersion)
	}
	return failures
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
		for _, key := range slices.Sorted(maps.Keys(manifest.IOS.UsageDescriptions)) {
			fmt.Fprintf(output, "  ios usage %s\n", key)
		}
		for _, replaced := range manifest.Replaces {
			fmt.Fprintf(output, "  replaces %s\n", replaced)
		}
		if manifest.Android != nil {
			fmt.Fprintf(output, "  android factory %s\n", extension.JavaClass(manifest.Android.Factory))
			for _, source := range manifest.Android.Sources {
				fmt.Fprintf(output, "  java %s\n", source)
			}
		}
		if manifest.HasWebView() {
			fmt.Fprintf(output, "  webview %s\n", manifest.WebView.Script)
		}
	}
	fmt.Fprintf(output, "%d compiled extension(s); manifests and assets read, no identity/capability/factory collisions\n", len(definitions))
}
