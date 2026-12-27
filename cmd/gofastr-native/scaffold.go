package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

//go:embed scaffolds/*
var extensionScaffolds embed.FS

// runScaffoldWrite writes a scaffold directory, lists the files, and returns
// the module-relative path (or "", nil in dry-run mode).
func runScaffoldWrite(r *runner, desc, directory, module string, files map[string][]byte) (string, bool, error) {
	if err := r.do(desc, func() error {
		return writeScaffold(directory, files, writeNewScaffoldFile)
	}); err != nil {
		return "", false, err
	}
	for _, filename := range sortedScaffoldFiles(files) {
		fmt.Fprintf(r.out, "  %s\n", filepath.Join(directory, filename))
	}
	if r.dryRun {
		fmt.Fprintln(r.out, "NOT RUN: no files or directories created (dry run)")
		return "", true, nil
	}
	rel, err := filepath.Rel(module, directory)
	if err != nil {
		rel = directory
	}
	return filepath.ToSlash(rel), false, nil
}

// renderScaffoldTemplate reads and executes one embedded template, formatting
// Go output when formatGo is true.
func renderScaffoldTemplate(fsys fs.ReadFileFS, path, name, leftDelim, rightDelim string, data any, formatGo bool) ([]byte, error) {
	content, err := fsys.ReadFile(path)
	if err != nil {
		return nil, err
	}
	t := template.New(name).Option("missingkey=error")
	if leftDelim != "" {
		t = t.Delims(leftDelim, rightDelim)
	}
	parsed, err := t.Parse(string(content))
	if err != nil {
		return nil, err
	}
	var rendered bytes.Buffer
	if err := parsed.Execute(&rendered, data); err != nil {
		return nil, err
	}
	out := rendered.Bytes()
	if formatGo {
		if out, err = format.Source(out); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return out, nil
}

// scaffoldExtension writes a new extension library. androidLang is java or
// kotlin.
func scaffoldExtension(r *runner, name, kind, directory, pkg, androidLang string) error {
	directory, module, pkg, err := libraryDirectory(directory, pkg)
	if err != nil {
		return err
	}
	files, err := scaffoldFilesFor(name, kind, pkg, androidLang)
	if err != nil {
		return err
	}
	rel, dry, err := runScaffoldWrite(r, "create extension library "+name+" in "+directory, directory, module, files)
	if err != nil || dry {
		return err
	}
	rel = "./" + rel
	fmt.Fprintf(r.out, "Created Go package %s (%s, adapter API %d). Next, from %s:\n  go mod tidy\n  go test %s\n  gofastr-native extension check --pkg %s\nThen import it and select Definition() with nativeui.NewWithExtensions in your app. See its README.md.\n",
		pkg, kind, extension.APIVersion, module, rel, rel)
	return nil
}

// libraryDirectory validates --out and --package for a new library package
// and returns the absolute directory, its module root and the package name.
func libraryDirectory(directory, pkg string) (string, string, string, error) {
	if directory == "" {
		return "", "", "", errors.New("--out <new-directory> inside your Go module is required")
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return "", "", "", err
	}
	if base := filepath.Base(directory); strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".") || base == "testdata" || strings.Contains(filepath.ToSlash(directory), "/testdata/") {
		return "", "", "", fmt.Errorf("--out %s would be ignored by go test ./... (names starting with _ or . and testdata directories are skipped); choose another directory", directory)
	}
	if pkg == "" {
		if pkg = defaultScaffoldPackage(filepath.Base(directory)); pkg == "" {
			return "", "", "", fmt.Errorf("cannot derive a Go package name from %q (it needs a letter first, at most 40 letters and digits, and not a Go keyword or main); pass --package <name>", filepath.Base(directory))
		}
	}
	if !validScaffoldPackage(pkg) {
		return "", "", "", fmt.Errorf("--package %q must be a lowercase Go identifier such as badge", pkg)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(directory))
	if err != nil {
		return "", "", "", fmt.Errorf("--out parent must already exist: %w", err)
	}
	directory = filepath.Join(parent, filepath.Base(directory))
	if _, err := os.Lstat(directory); !errors.Is(err, os.ErrNotExist) {
		return "", "", "", fmt.Errorf("refusing existing or inaccessible output %s; choose a new directory", directory)
	}
	module := parent
	for {
		if info, err := os.Stat(filepath.Join(module, "go.mod")); err == nil && info.Mode().IsRegular() {
			break
		}
		if filepath.Dir(module) == module {
			return "", "", "", errors.New("--out must be inside an existing Go module; run go mod init first (no module or dependencies are created)")
		}
		module = filepath.Dir(module)
	}
	if err := requireNative(filepath.Join(module, "go.mod")); err != nil {
		return "", "", "", err
	}
	return directory, module, pkg, nil
}

// requireNative checks that the module at goMod requires gofastr-native, or
// is gofastr-native, so the generated package builds.
func requireNative(goMod string) error {
	content, err := os.ReadFile(goMod)
	if err != nil {
		return err
	}
	parsed, err := modfile.Parse(goMod, content, nil) // ParseLax would drop replace directives
	if err != nil {
		if parsed, err = modfile.ParseLax(goMod, content, nil); err != nil {
			return fmt.Errorf("%s: %w", goMod, err)
		}
	}
	if parsed.Module != nil && parsed.Module.Mod.Path == nativeModulePath ||
		slices.ContainsFunc(parsed.Require, func(r *modfile.Require) bool { return r.Mod.Path == nativeModulePath }) ||
		slices.ContainsFunc(parsed.Replace, func(r *modfile.Replace) bool { return r.Old.Path == nativeModulePath }) {
		return nil
	}
	version := "latest"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Path == nativeModulePath && semver.IsValid(info.Main.Version) &&
		semver.Build(info.Main.Version) == "" && !module.IsPseudoVersion(info.Main.Version) {
		version = info.Main.Version
	}
	return fmt.Errorf("%s does not require %s, so the generated package would not build. Add it first:\n  go get %s@%s\nor, to build against a local checkout:\n  go mod edit -require=%s@v0.0.0-00010101000000-000000000000 -replace=%s=/path/to/gofastr-native", goMod, nativeModulePath, nativeModulePath, version, nativeModulePath, nativeModulePath)
}

func cleanPackageName(base string) string {
	var name strings.Builder
	for _, r := range strings.ToLower(base) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			name.WriteRune(r)
		}
	}
	return name.String()
}

// defaultScaffoldPackage turns a directory name into a Go package name, or
// returns "" when it cannot.
func defaultScaffoldPackage(base string) string {
	if name := cleanPackageName(base); validScaffoldPackage(name) {
		return name
	}
	return ""
}

var goPackagePattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,39}$`)

func validScaffoldPackage(name string) bool {
	return goPackagePattern.MatchString(name) && !token.IsKeyword(name) && name != "main"
}

var javaKeywords = func() map[string]bool {
	m := maps.Clone(javaReserved)
	for _, word := range strings.Fields("while var record yield sealed permits") {
		m[word] = true
	}
	return m
}()

type scaffoldData struct {
	Name, Identity, Kind, Package, Factory, JavaPackage, JavaClass, JavaFile string
	// AndroidLanguage is Java or Kotlin, for the README.
	AndroidLanguage string
	API             int
}

// scaffoldNaming derives every generated identifier from the validated
// extension name: the Swift type and Java class (AcmeBadgeV1Component) and
// the Java package (acme.badge.v1).
func scaffoldNaming(name, kind, pkg string) (scaffoldData, error) {
	if kind != string(extension.FileKind) && kind != string(extension.ComponentKind) && kind != string(extension.ServiceKind) {
		return scaffoldData{}, fmt.Errorf("--kind must be file, component or service, not %q", kind)
	}
	if !validScaffoldPackage(pkg) {
		return scaffoldData{}, fmt.Errorf("--package %q must be a lowercase Go identifier such as badge", pkg)
	}
	namespace, version, found := strings.Cut(name, "/")
	if !found || !extension.ValidName(name) {
		return scaffoldData{}, fmt.Errorf("--name %q must be a lowercase versioned name such as example.documents/v1", name)
	}
	var factory strings.Builder
	var segments []string
	for _, segment := range strings.Split(namespace, ".") {
		if segment == "" {
			return scaffoldData{}, fmt.Errorf("--name %q has an empty segment", name)
		}
		java := strings.ReplaceAll(segment, "-", "_")
		if java[0] >= '0' && java[0] <= '9' {
			java = "x" + java
		}
		if javaKeywords[java] {
			java += "_"
		}
		if len(java) > 40 {
			return scaffoldData{}, fmt.Errorf("--name %q: segment %q is longer than 40 characters; split it with dots", name, segment)
		}
		segments = append(segments, java)
		for _, word := range strings.Split(segment, "-") {
			if word != "" {
				factory.WriteString(strings.ToUpper(word[:1]) + word[1:])
			}
		}
	}
	if len(segments) > 7 {
		return scaffoldData{}, fmt.Errorf("--name %q has more than 7 namespace segments", name)
	}
	segments = append(segments, version)
	factory.WriteString(strings.ToUpper(version[:1]) + version[1:] + strings.ToUpper(kind[:1]) + kind[1:])
	data := scaffoldData{Name: strconv.Quote(name), Identity: name, Kind: kind, Package: pkg, Factory: factory.String(),
		JavaPackage: strings.Join(segments, "."), API: extension.APIVersion}
	if data.Factory[0] >= '0' && data.Factory[0] <= '9' {
		data.Factory = "X" + data.Factory
	}
	data.JavaClass, data.JavaFile = data.JavaPackage+"."+data.Factory, data.Factory+".java"
	if !extension.ValidJavaClass(data.JavaClass) {
		return scaffoldData{}, fmt.Errorf("--name %q does not give a valid Java class (%s); choose another namespace", name, data.JavaClass)
	}
	return data, nil
}

func scaffoldFiles(name, kind, pkg string) (map[string][]byte, error) {
	return scaffoldFilesFor(name, kind, pkg, "java")
}

// scaffoldFilesFor renders a library whose Android adapter is written in
// androidLang: java or kotlin.
func scaffoldFilesFor(name, kind, pkg, androidLang string) (map[string][]byte, error) {
	data, err := scaffoldNaming(name, kind, pkg)
	if err != nil {
		return nil, err
	}
	androidTemplate := ".java.tmpl"
	data.AndroidLanguage = "Java"
	switch androidLang {
	case "", "java":
	case "kotlin":
		androidTemplate, data.AndroidLanguage, data.JavaFile = ".kt.tmpl", "Kotlin", data.Factory+".kt"
	default:
		return nil, fmt.Errorf("--android-lang must be java or kotlin, not %q", androidLang)
	}
	manifest := extension.Manifest{Name: name, API: extension.APIVersion, Kind: extension.Kind(kind), Capabilities: []string{name},
		IOS: extension.IOS{Factory: data.Factory, Sources: []string{"Adapter.swift"}}, Android: &extension.Android{Factory: data.JavaClass, Sources: []string{data.JavaFile}}, WebView: extension.WebView{Script: "adapter.js"}}
	if err := manifest.Validate(); err != nil {
		return nil, fmt.Errorf("--name/--kind: %w (use a lowercase versioned name such as example.documents/v1)", err)
	}
	content, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{extension.ManifestName: append(content, '\n')}
	for _, entry := range []struct{ source, target string }{
		{".go.tmpl", "adapter.go"}, {".swift.tmpl", "Adapter.swift"}, {".js.tmpl", "adapter.js"}, {"_test.go.tmpl", "adapter_test.go"}, {"-readme.tmpl", "README.md"},
		{androidTemplate, data.JavaFile},
	} {
		source := kind + entry.source
		rendered, err := renderScaffoldTemplate(extensionScaffolds, "scaffolds/"+source, source, "", "", data, strings.HasSuffix(entry.target, ".go"))
		if err != nil {
			return nil, err
		}
		files[entry.target] = rendered
	}
	return files, nil
}

func sortedScaffoldFiles(files map[string][]byte) []string {
	return slices.Sorted(maps.Keys(files))
}

// writeScaffold creates directory and every file in files. Names are
// slash-separated relative paths; each parent directory is created with
// os.Mkdir, and each file must be new, so nothing that already exists is
// followed or replaced. On failure it removes what it created, newest first.
func writeScaffold(directory string, files map[string][]byte, write func(string, []byte) error) (err error) {
	for name := range files {
		if !filepath.IsLocal(filepath.FromSlash(name)) || strings.Contains(name, `\`) {
			return fmt.Errorf("scaffold file %q is not a plain relative path", name)
		}
	}
	if err := os.Mkdir(directory, 0700); err != nil {
		return err
	}
	var created []string // files and directories, in creation order
	made := map[string]bool{}
	defer func() {
		if err == nil {
			return
		}
		for i := len(created) - 1; i >= 0; i-- {
			err = errors.Join(err, os.Remove(created[i]))
		}
		err = errors.Join(err, os.Remove(directory))
	}()
	for _, name := range sortedScaffoldFiles(files) {
		parts := strings.Split(name, "/")
		parent := directory
		for _, part := range parts[:len(parts)-1] {
			parent = filepath.Join(parent, part)
			if made[parent] {
				continue
			}
			if err := os.Mkdir(parent, 0700); err != nil {
				return err
			}
			made[parent] = true
			created = append(created, parent)
		}
		path := filepath.Join(directory, filepath.FromSlash(name))
		if err := write(path, files[name]); err != nil {
			return err
		}
		created = append(created, path)
	}
	return nil
}

func writeNewScaffoldFile(path string, content []byte) (err error) {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	_, err = file.Write(content)
	return errors.Join(err, file.Close())
}
