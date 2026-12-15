package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/kotlintoolchain"
)

func TestKotlinSourceHelpers(t *testing.T) {
	sources := []string{"a/One.java", "b/Two.kt", "c/Three.KT", "d/Four.java"}
	if got := splitKotlinSources(sources); !slices.Equal(got, []string{"b/Two.kt", "c/Three.KT"}) {
		t.Fatalf("kotlin sources = %q", got)
	}
	if got := javaSources(sources); !slices.Equal(got, []string{"a/One.java", "d/Four.java"}) {
		t.Fatalf("java sources = %q", got)
	}
	if !slices.Equal(sources, []string{"a/One.java", "b/Two.kt", "c/Three.KT", "d/Four.java"}) {
		t.Fatal("javaSources changed its input")
	}
	// Play Billing brings kotlin-stdlib 1.8.22; the pinned stdlib replaces
	// it and only it.
	jars := []string{
		filepath.Join("billing", "org.jetbrains.kotlin_kotlin-stdlib-1.8.22.jar"),
		filepath.Join("billing", "org.jetbrains.kotlin_kotlin-stdlib-jdk8-1.8.22.jar"),
		filepath.Join("billing", "org.jetbrains.kotlin_kotlin-stdlib-common-1.8.22.jar"),
		filepath.Join("billing", "com.android.billingclient_billing-9.2.1.jar"),
	}
	got := withKotlinStdlib(jars, "pinned.jar")
	if want := append(slices.Clone(jars[1:]), "pinned.jar"); !slices.Equal(got, want) {
		t.Fatalf("withKotlinStdlib = %q, want %q", got, want)
	}
	if quoted := kotlinArgQuote(`C:\My Files\a "b".kt`); quoted != `"C:\\My Files\\a \"b\".kt"` {
		t.Fatalf("quoted = %s", quoted)
	}
	if plain := kotlinArgQuote("/tmp/A.kt"); plain != "/tmp/A.kt" {
		t.Fatalf("plain = %s", plain)
	}
}

func TestKotlinStdlibNoticesAreStagedForPackaging(t *testing.T) {
	assets := t.TempDir()
	if err := writeKotlinStdlibNotices(assets); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"LICENSE.txt":   "TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION",
		"COPYRIGHT.txt": "JetBrains s.r.o. and Kotlin Programming Language contributors",
	} {
		got, err := os.ReadFile(filepath.Join(assets, "kotlin", name))
		if err != nil || !bytes.Contains(got, []byte(want)) {
			t.Errorf("missing Kotlin notice %s: %v", name, err)
		}
	}
}

func TestKotlinToolchainArgs(t *testing.T) {
	toolchain := kotlintoolchain.Toolchain{Command: []string{"kotlinc"}, Stdlib: "stdlib.jar"}
	args := toolchain.Args("out", []string{"A.kt", "B.java"}, kotlintoolchain.Options{Classpath: []string{"android.jar", "classes.jar"}, Android: true})
	joined := strings.Join(args, " ")
	for _, want := range []string{"-no-stdlib", "-no-reflect", "-jvm-target 11", "-d out", "-no-jdk", "-nowarn",
		"-classpath " + strings.Join([]string{"android.jar", "classes.jar", "stdlib.jar"}, string(os.PathListSeparator))} {
		if !strings.Contains(joined, want) {
			t.Errorf("args %q missing %q", joined, want)
		}
	}
	if !strings.HasSuffix(joined, "A.kt B.java") {
		t.Errorf("sources not last: %q", joined)
	}
	jvm := toolchain.Args("out", nil, kotlintoolchain.Options{Warnings: true})
	if slices.Contains(jvm, "-no-jdk") || slices.Contains(jvm, "-nowarn") {
		t.Errorf("JVM args = %q", jvm)
	}
}

func TestKotlinToolchainCommandCheck(t *testing.T) {
	cache := t.TempDir()
	t.Setenv(kotlintoolchain.EnvCompiler, "")
	t.Setenv("PATH", t.TempDir())
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), []string{"kotlin-toolchain", "--check", "--dir", cache}, &stdout, &stderr)
	if jdkTool("java") == "" {
		if code != 1 || !strings.Contains(stderr.String(), "needs a JDK") {
			t.Fatalf("no JDK: %d %s %s", code, &stdout, &stderr)
		}
		return
	}
	if code != 1 || !strings.Contains(stdout.String(), "pinned Kotlin "+kotlintoolchain.Version) || strings.Count(stdout.String(), "missing ") != len(kotlintoolchain.Compiler) {
		t.Fatalf("empty cache: %d\n%s%s", code, &stdout, &stderr)
	}
	// A kotlinc named by the environment replaces the pinned compiler; the
	// pinned stdlib is still required.
	kotlinc := filepath.Join(t.TempDir(), "kotlinc")
	if err := os.WriteFile(kotlinc, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(kotlintoolchain.EnvCompiler, kotlinc)
	stdout.Reset()
	code = run(context.Background(), []string{"kotlin-toolchain", "--check", "--dir", cache}, &stdout, &stderr)
	if code != 1 || !strings.Contains(stdout.String(), "Kotlin compiler: "+kotlintoolchain.EnvCompiler) || strings.Count(stdout.String(), "missing ") != 1 {
		t.Fatalf("env kotlinc: %d\n%s", code, &stdout)
	}
	if err := os.WriteFile(filepath.Join(cache, kotlintoolchain.Stdlib.File()), []byte("not the jar"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	if code := run(context.Background(), []string{"kotlin-toolchain", "--check", "--dir", cache}, &stdout, &stderr); code != 1 || !strings.Contains(stdout.String(), "missing ") {
		t.Fatalf("a damaged stdlib passed the check: %d\n%s", code, &stdout)
	}
	t.Setenv(kotlintoolchain.EnvCompiler, filepath.Join(t.TempDir(), "absent"))
	stderr.Reset()
	if code := run(context.Background(), []string{"kotlin-toolchain", "--check", "--dir", cache}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "is not a kotlinc executable") {
		t.Fatalf("absent kotlinc: %d %s", code, &stderr)
	}
	if code := run(context.Background(), []string{"kotlin-toolchain", "extra"}, io.Discard, io.Discard); code != 2 {
		t.Fatalf("extra argument: %d", code)
	}
}

func TestExtGenLanguages(t *testing.T) {
	for value, want := range map[string]string{"": "", "all": "swift kotlin java", "kotlin": "kotlin", "swift, kotlin,swift": "swift kotlin"} {
		languages, err := parseExtGenLanguages(value)
		var names []string
		for _, language := range languages {
			names = append(names, string(language))
		}
		if err != nil || strings.Join(names, " ") != want {
			t.Errorf("%q: %q %v, want %q", value, names, err, want)
		}
	}
	for _, bad := range []string{"rust", "swift,", "Swift"} {
		if _, err := parseExtGenLanguages(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestIOSFrameworkArgs(t *testing.T) {
	definitions := []compiledExtension{
		{manifest: extension.Manifest{IOS: extension.IOS{Frameworks: []string{"CoreNFC", "HealthKit"}, WeakFrameworks: []string{"ARKit"}}}},
		{manifest: extension.Manifest{IOS: extension.IOS{WeakFrameworks: []string{"HealthKit", "WeatherKit"}}}},
	}
	got := strings.Join(iosFrameworkArgs(definitions), " ")
	if want := "-framework CoreNFC -framework HealthKit -weak_framework ARKit -weak_framework WeatherKit"; got != want {
		t.Fatalf("args = %q, want %q", got, want)
	}
	if args := iosFrameworkArgs(nil); len(args) != 0 {
		t.Fatalf("no extensions: %q", args)
	}
}

func TestAndroidExtensionQueriesAndFeaturesManifest(t *testing.T) {
	a := nativeApp(t).forAndroid(35)
	a.AndroidNFC = true
	a.BluetoothLE = true
	a.Extensions = []compiledExtension{
		{manifest: extension.Manifest{Name: "example.one/v1", Android: &extension.Android{
			Queries:  []string{"com.example.scanner", "android.media.action.IMAGE_CAPTURE"},
			Features: []extension.AndroidFeature{{Name: "android.hardware.nfc", Required: true}, {Name: "android.hardware.usb.host"}},
		}}},
		{manifest: extension.Manifest{Name: "example.two/v1", Android: &extension.Android{
			Queries:  []string{"com.example.scanner"},
			Features: []extension.AndroidFeature{{Name: "android.hardware.nfc"}, {Name: "android.hardware.usb.host", Required: true}, {Name: "android.software.leanback"}},
		}}},
	}
	queries := a.AndroidExtensionQueries()
	if len(queries) != 2 || queries[0].Action != "android.media.action.IMAGE_CAPTURE" || queries[1].Package != "com.example.scanner" {
		t.Fatalf("queries = %+v", queries)
	}
	features := a.AndroidManifestFeatures()
	want := []extension.AndroidFeature{
		{Name: "android.hardware.bluetooth_le"},
		{Name: "android.hardware.nfc", Required: true},
		{Name: "android.hardware.usb.host", Required: true},
		{Name: "android.software.leanback"},
	}
	if !slices.Equal(features, want) {
		t.Fatalf("features = %+v, want %+v", features, want)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "Android manifest with extension queries and features", manifest)
	for _, expected := range []string{
		`<package android:name="com.example.scanner" />`,
		`<intent><action android:name="android.media.action.IMAGE_CAPTURE" /></intent>`,
		`<uses-feature android:name="android.hardware.nfc" android:required="true" />`,
		`<uses-feature android:name="android.hardware.bluetooth_le" android:required="false" />`,
		`<uses-feature android:name="android.hardware.usb.host" android:required="true" />`,
		`<uses-feature android:name="android.software.leanback" android:required="false" />`,
	} {
		if !bytes.Contains(manifest, []byte(expected)) {
			t.Errorf("manifest omits %s", expected)
		}
	}
	if bytes.Count(manifest, []byte(`android:name="android.hardware.nfc"`)) != 1 {
		t.Error("manifest declares android.hardware.nfc twice")
	}
	if bytes.Count(manifest, []byte(`<package android:name="com.example.scanner" />`)) != 1 {
		t.Error("manifest repeats a package query")
	}
}

func TestIOSExtensionUsageKeepsAppOwnedKeys(t *testing.T) {
	a := nativeApp(t)
	a.Calendar, a.SecureStorage, a.Location = true, true, true
	a.PhotoLibraryUsage = "Choose photos."
	a.Extensions = []compiledExtension{{manifest: extension.Manifest{Name: "example.keys/v1", IOS: extension.IOS{UsageDescriptions: map[string]string{
		"NSFaceIDUsageDescription":              "Extension text",
		"NSCalendarsFullAccessUsageDescription": "Extension text",
		"NSLocationWhenInUseUsageDescription":   "Extension text",
		"NSPhotoLibraryUsageDescription":        "Extension text",
		"NSContactsUsageDescription":            "Find friends.",
	}}}}}
	merged, _ := mergeIOSExtensionPlist(a)
	if len(merged.IOSExtensionUsage) != 1 || merged.IOSExtensionUsage[0].Key != "NSContactsUsageDescription" {
		t.Fatalf("extension usage = %+v; keys the app template writes must not repeat", merged.IOSExtensionUsage)
	}
	plist, err := render("templates/ios/Info.plist.tmpl", merged)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "Info.plist", plist)
	for _, key := range []string{"NSFaceIDUsageDescription", "NSCalendarsFullAccessUsageDescription", "NSLocationWhenInUseUsageDescription", "NSPhotoLibraryUsageDescription", "NSContactsUsageDescription"} {
		if count := bytes.Count(plist, []byte("<key>"+key+"</key>")); count != 1 {
			t.Errorf("%s appears %d times", key, count)
		}
	}
}

// kotlinTestToolchain returns the resolved Kotlin toolchain, or skips: tests
// never download it.
func kotlinTestToolchain(t *testing.T) kotlintoolchain.Toolchain {
	t.Helper()
	r := &runner{ctx: context.Background(), out: io.Discard}
	cache, err := kotlinCacheDir(r, "")
	if err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	toolchain, missing, err := kotlintoolchain.Find(cache, kotlinLookup(r))
	if err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	if len(missing) > 0 {
		t.Skipf("NOT RUN: the pinned Kotlin toolchain is not in %s; run gofastr-native kotlin-toolchain", cache)
	}
	return toolchain
}

// Kotlin scaffolds compile against the real Android renderer and SDK the
// way an app build does, then dex with the pinned kotlin-stdlib.
func TestKotlinExtensionScaffoldsCompileAndDex(t *testing.T) {
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("NOT RUN: Android SDK unavailable: %v", err)
	}
	if _, err := os.Stat(sdk.androidJar); err != nil {
		t.Skipf("NOT RUN: %v", err)
	}
	toolchain := kotlinTestToolchain(t)
	directory := t.TempDir()
	r := &runner{ctx: context.Background(), out: io.Discard}
	sources, err := prepareAndroidRenderer(r, filepath.Join(directory, "renderer"))
	if err != nil {
		t.Fatal(err)
	}
	var definitions []compiledExtension
	for _, kind := range []string{"file", "component", "service"} {
		files, err := scaffoldFilesFor("example.kotlin-"+kind+"/v1", kind, "adapter", "kotlin")
		if err != nil {
			t.Fatal(err)
		}
		if _, java := files["ExampleKotlin"+strings.ToUpper(kind[:1])+kind[1:]+"V1"+strings.ToUpper(kind[:1])+kind[1:]+".java"]; java {
			t.Fatal("Kotlin scaffold also wrote Java")
		}
		path := filepath.Join(directory, kind)
		if err := writeScaffold(path, files, writeNewScaffoldFile); err != nil {
			t.Fatal(err)
		}
		manifest, err := extension.ParseManifest(files[extension.ManifestName])
		if err != nil {
			t.Fatal(err)
		}
		if !manifest.Android.HasKotlin() || !strings.HasSuffix(manifest.Android.Sources[0], ".kt") {
			t.Fatalf("%s manifest sources = %q", kind, manifest.Android.Sources)
		}
		if !bytes.Contains(files["README.md"], []byte("native Android (Kotlin)")) {
			t.Errorf("%s README does not name Kotlin", kind)
		}
		definitions = append(definitions, compiledExtension{manifest: manifest, directory: path})
		for _, source := range manifest.Android.Sources {
			sources = append(sources, filepath.Join(path, source))
		}
	}

	// extension check --android reports each library.
	var report bytes.Buffer
	if failures := compileExtensionAndroid(context.Background(), &report, definitions); failures != 0 {
		t.Fatalf("extension check --android: %d failures\n%s", failures, &report)
	}
	if count := strings.Count(report.String(), "Java and Kotlin compiles against the Android SDK"); count != 3 {
		t.Fatalf("check report:\n%s", &report)
	}

	// The build's two-step compile, then d8 with the pinned stdlib.
	classes := filepath.Join(directory, "classes")
	if err := compileKotlin(r, toolchain, classes, sources, []string{sdk.androidJar}, true); err != nil {
		t.Fatal(err)
	}
	javaArgs := append([]string{"--release", "11", "-encoding", "UTF-8", "-nowarn", "-classpath",
		strings.Join([]string{sdk.androidJar, toolchain.Stdlib, classes}, string(os.PathListSeparator)), "-d", classes}, javaSources(sources)...)
	if output, err := exec.Command(sdk.javac, javaArgs...).CombinedOutput(); err != nil {
		t.Fatalf("javac: %v\n%s", err, output)
	}
	for _, class := range []string{"example/kotlin_file/v1/ExampleKotlinFileV1File.class", "example/kotlin_service/v1/ExampleKotlinServiceV1Service.class", "dev/gofastr/nativeui/Extensions.class"} {
		if _, err := os.Stat(filepath.Join(classes, filepath.FromSlash(class))); err != nil {
			t.Fatalf("%s was not compiled: %v", class, err)
		}
	}
	classFiles, err := listFiles(classes, ".class")
	if err != nil {
		t.Fatal(err)
	}
	dex := filepath.Join(directory, "dex")
	if err := os.MkdirAll(dex, 0o700); err != nil {
		t.Fatal(err)
	}
	d8 := append([]string{"--release", "--min-api", "26", "--lib", sdk.androidJar, "--output", dex}, classFiles...)
	if output, err := exec.Command(sdk.tool("d8"), append(d8, toolchain.Stdlib)...).CombinedOutput(); err != nil {
		t.Fatalf("d8: %v\n%s", err, output)
	}
	content, err := os.ReadFile(filepath.Join(dex, "classes.dex"))
	if err != nil {
		t.Fatal(err)
	}
	for _, class := range []string{"Lexample/kotlin_component/v1/ExampleKotlinComponentV1Component;", "Lkotlin/collections/MapsKt;"} {
		if !bytes.Contains(content, []byte(class)) {
			t.Errorf("classes.dex has no %s", class)
		}
	}
}

// extension check --swift type-checks each library against the UIKit
// renderer and names the library's own file in an error.
func TestExtensionCheckSwift(t *testing.T) {
	if testing.Short() {
		t.Skip("NOT RUN: Swift type checks (-short)")
	}
	if _, err := exec.Command("xcrun", "--sdk", "iphonesimulator", "--show-sdk-path").Output(); err != nil {
		t.Skipf("NOT RUN: no iOS simulator SDK: %v", err)
	}
	directory := t.TempDir()
	var definitions []compiledExtension
	for _, name := range []string{"good", "broken"} {
		files, err := scaffoldFiles("example."+name+"/v1", "service", "adapter")
		if err != nil {
			t.Fatal(err)
		}
		if name == "broken" {
			files["Adapter.swift"] = append(files["Adapter.swift"], []byte("\nlet broken: Int = \"text\"\n")...)
		}
		path := filepath.Join(directory, name)
		if err := writeScaffold(path, files, writeNewScaffoldFile); err != nil {
			t.Fatal(err)
		}
		manifest, err := extension.ParseManifest(files[extension.ManifestName])
		if err != nil {
			t.Fatal(err)
		}
		definitions = append(definitions, compiledExtension{manifest: manifest, directory: path})
	}
	var report bytes.Buffer
	if failures := checkExtensionSwift(context.Background(), &report, definitions); failures != 1 {
		t.Fatalf("failures = %d\n%s", failures, &report)
	}
	for _, want := range []string{
		"example.good/v1: Swift compiles against the UIKit renderer",
		"example.broken/v1: error: Swift does not compile",
		filepath.Join(directory, "broken", "Adapter.swift"),
	} {
		if !strings.Contains(report.String(), want) {
			t.Errorf("report missing %q:\n%s", want, &report)
		}
	}
}

func TestRunFilteredDropsD8KotlinMetadataNotes(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("NOT RUN: no sh")
	}
	var out bytes.Buffer
	r := &runner{ctx: context.Background(), out: &out}
	lines := filepath.Join(t.TempDir(), "d8.txt")
	if err := os.WriteFile(lines, []byte("Warning: An error occurred when parsing kotlin metadata. This normally happens when using a newer version of kotlin.\n"+
		"Info: Unexpected error while reading kotlin.collections.ArraysKt's kotlin.Metadata: newer\nWarning: kept\n"+
		"Info: Unexpected error while reading kotlin.text.StringsKt's kotlin.Metadata: newer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.runFiltered("dex", d8KotlinMetadataNote, "skipped notes", "sh", "-c", `cat "$1" >&2`, "sh", lines); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if strings.Contains(text, "Unexpected error") || strings.Contains(text, "parsing kotlin metadata") || !strings.Contains(text, "Warning: kept\n") || !strings.Contains(text, "(skipped notes: 3)") {
		t.Fatalf("output:\n%s", text)
	}
	if err := r.runFiltered("fail", d8KotlinMetadataNote, "skipped", "sh", "-c", "exit 3"); err == nil || !strings.Contains(err.Error(), "(fail)") {
		t.Fatalf("failure = %v", err)
	}
	if d8KotlinMetadataNote("Info: something else") || d8KotlinMetadataNote("Error: Unexpected error while reading kotlin.Metadata") {
		t.Fatal("matched an unrelated line")
	}
}
