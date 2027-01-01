package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

const intentSource = "GofastrAppIntents.swift"

func generateIOSAppIntents(r *runner, pkg, directory string) (string, error) {
	data, err := r.outputBytes("read App Shortcuts from "+pkg, nil, "go", "run", projectfs.ReadOnlyModuleFlag(r.ctx, r.dir), pkg)
	if err != nil {
		return "", err
	}
	path := filepath.Join(directory, "renderer", intentSource)
	err = r.do("generate iOS App Intents and Siri phrases", func() error {
		source, err := renderIOSAppIntents(data)
		if err != nil {
			return fmt.Errorf("--ios-app-intents %s: %w", pkg, err)
		}
		if err := writeSource(path, source); err != nil {
			return err
		}
		return writeSource(filepath.Join(directory, "IntentProtocols.json"), []byte(`["AppIntent","AppShortcutProviding","AppShortcutsProvider"]`))
	})
	return path, err
}

// Escape before introducing the one interpolation understood by AppShortcutPhrase.
// Go's %q can emit escape sequences that aren't Swift string literals.
var swiftEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\u2028", `\u{2028}`, "\u2029", `\u{2029}`)

func swiftString(s string) string { return `"` + swiftEscapes.Replace(s) + `"` }

// Prefixes in the template keep keywords and leading digits harmless. Escape
// underscores too so changing order or adding a similar ID never renames a type.
var intentID = strings.NewReplacer("_", "_u", "-", "_h", ".", "_d", ":", "_c")

func renderIOSAppIntents(data []byte) ([]byte, error) {
	if !utf8.Valid(data) || len(data) > 512<<10 {
		return nil, errors.New("expected UTF-8 declarations up to 512 KiB")
	}
	var shortcuts appintents.Shortcuts
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&shortcuts); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("expected only appintents.Shortcuts on stdout")
	}
	if err := shortcuts.Validate(); err != nil {
		return nil, err
	}
	t, err := template.New("AppIntents.swift.tmpl").Funcs(template.FuncMap{
		"swift":  swiftString,
		"id":     intentID.Replace,
		"phrase": func(s string) string { return strings.Replace(swiftString(s), "{app}", `\(.applicationName)`, 1) },
		"target": func(i appintents.Intent) (string, error) {
			// Only routing data crosses the gomobile boundary.
			data, err := json.Marshal(struct {
				TargetRoute string
				Parameters  []appintents.Parameter
			}{i.TargetRoute, i.Parameters})
			return swiftString(string(data)), err
		},
	}).ParseFS(templates, "templates/ios/AppIntents.swift.tmpl")
	if err != nil {
		return nil, err
	}
	var source bytes.Buffer
	err = t.Execute(&source, shortcuts)
	return source.Bytes(), err
}

// swiftc runs outside Xcode's build system. Emit one module-wide constants
// file so the metadata processor can discover the compiled intents.
func intentCompilerFlags(work string) []string {
	return []string{"-framework", "AppIntents", "-whole-module-optimization",
		"-emit-const-values-path", filepath.Join(work, "GofastrHost.swiftconstvalues"),
		"-Xfrontend", "-const-gather-protocols-file", "-Xfrontend", filepath.Join(work, "IntentProtocols.json")}
}

func extractIntentMetadata(r *runner, a app, work, bundle, sdk string, t iosTarget) error {
	build := a.IOSBuildMetadata.XcodeBuild
	if build == "" {
		version, err := r.output("read Xcode version for App Intents", "Xcode 16.1\nBuild version 16B000", "xcodebuild", "-version")
		if err != nil {
			return err
		}
		if _, build, err = parseXcodeVersion(version); err != nil {
			return err
		}
	}
	compiler, err := r.output("find the Swift toolchain for App Intents", "<toolchain>/usr/bin/swiftc", "xcrun", "--find", "swiftc")
	if err != nil {
		return err
	}
	toolchain := filepath.Dir(filepath.Dir(filepath.Dir(compiler)))
	sources := filepath.Join(work, "IntentSources.list")
	constants := filepath.Join(work, "IntentConstants.list")
	if err := r.do("prepare App Intents metadata inputs", func() error {
		if err := writeSource(sources, []byte(filepath.Join(work, "renderer", intentSource)+"\n")); err != nil {
			return err
		}
		return writeSource(constants, []byte(filepath.Join(work, "GofastrHost.swiftconstvalues")+"\n"))
	}); err != nil {
		return err
	}
	if err := r.run("extract App Intents metadata", "xcrun", "appintentsmetadataprocessor",
		"--toolchain-dir", toolchain, "--module-name", "GofastrHost", "--sdk-root", sdk,
		"--xcode-version", build, "--platform-family", "iOS", "--deployment-target", a.MinOS,
		"--bundle-identifier", a.ID, "--target-triple", t.triple, "--output", bundle,
		"--binary-file", filepath.Join(bundle, a.Exe), "--source-file-list", sources,
		"--swift-const-vals-list", constants, "--compile-time-extraction", "--validate-assistant-intents"); err != nil {
		return err
	}
	return r.do("verify App Intents metadata before signing", func() error {
		return verifyIntentMetadata(bundle)
	})
}

func verifyIntentMetadata(bundle string) error {
	data, err := os.ReadFile(filepath.Join(bundle, "Metadata.appintents", "extract.actionsdata"))
	if err != nil {
		return err
	}
	var metadata struct {
		Actions map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return fmt.Errorf("invalid App Intents metadata: %w", err)
	}
	for name := range metadata.Actions {
		if strings.Contains(name, "GofastrIntent_") {
			return nil
		}
	}
	return errors.New("Xcode did not extract any declared App Intents")
}
