package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

const (
	intentSource        = "GofastrAppIntents.swift"
	controlSource       = "GofastrControlWidgets.swift"
	intentProtocolsJSON = `["AppIntent","AppShortcutProviding","AppShortcutsProvider","AppEnum","AppEntity","EntityQuery","WidgetConfigurationIntent","SetValueIntent"]`
)

func loadIOSAppIntents(r *runner, a *app) (appintents.Manifest, error) {
	if a.IOSAppIntents == "" || r.dryRun {
		return appintents.Manifest{}, nil
	}
	if len(a.iosIntentManifest) == 0 {
		data, err := r.outputBytes("read App Shortcuts from "+a.IOSAppIntents, nil, "go", "run", projectfs.ReadOnlyModuleFlag(r.ctx, r.dir), a.IOSAppIntents)
		if err != nil {
			return appintents.Manifest{}, err
		}
		a.iosIntentManifest = data
	}
	manifest, err := appintents.Parse(a.iosIntentManifest)
	if err != nil {
		return appintents.Manifest{}, fmt.Errorf("--ios-app-intents %s: %w", a.IOSAppIntents, err)
	}
	a.IOSControls = len(manifest.Controls) > 0
	a.iosNoShortcuts = len(manifest.Shortcuts) == 0
	a.iosHasButtonControls = hasButtonControl(manifest)
	a.iosControlsOnly = !hasMainAppIntents(manifest)
	return manifest, nil
}

func hasButtonControl(manifest appintents.Manifest) bool {
	for _, c := range manifest.Controls {
		if c.Kind == appintents.ControlButton {
			return true
		}
	}
	return false
}

func hasMainAppIntents(manifest appintents.Manifest) bool {
	return len(manifest.Shortcuts) > 0 || len(manifest.Enums) > 0 || len(manifest.Entities) > 0 || hasButtonControl(manifest)
}

func generateIOSAppIntents(r *runner, pkg, directory string) (string, error) {
	return generateIOSAppIntentsForApp(r, app{IOSAppIntents: pkg}, directory)
}

func generateIOSAppIntentsForApp(r *runner, a app, directory string) (string, error) {
	data := a.iosIntentManifest
	if len(data) == 0 {
		var err error
		data, err = r.outputBytes("read App Shortcuts from "+a.IOSAppIntents, nil, "go", "run", projectfs.ReadOnlyModuleFlag(r.ctx, r.dir), a.IOSAppIntents)
		if err != nil {
			return "", err
		}
	}
	path := filepath.Join(directory, "renderer", intentSource)
	controlsPath := filepath.Join(directory, controlSource)
	emitMain := true
	err := r.do("generate iOS App Intents and Siri phrases", func() error {
		manifest, err := appintents.Parse(data)
		if err != nil {
			return fmt.Errorf("--ios-app-intents %s: %w", a.IOSAppIntents, err)
		}
		emitMain = hasMainAppIntents(manifest)
		if emitMain {
			source, err := renderIOSAppIntents(data)
			if err != nil {
				return fmt.Errorf("--ios-app-intents %s: %w", a.IOSAppIntents, err)
			}
			if err := writeSource(path, source); err != nil {
				return err
			}
		} else {
			_ = os.Remove(path)
		}
		ctrlSource, hasControls, err := renderIOSControlWidgets(data)
		if err != nil {
			return fmt.Errorf("--ios-app-intents %s: %w", a.IOSAppIntents, err)
		}
		if hasControls {
			if err := writeSource(controlsPath, ctrlSource); err != nil {
				return err
			}
		} else {
			_ = os.Remove(controlsPath)
		}
		return writeSource(filepath.Join(directory, "IntentProtocols.json"), []byte(intentProtocolsJSON))
	})
	if err != nil || !emitMain {
		return "", err
	}
	return path, nil
}

// Escape before introducing the one interpolation understood by AppShortcutPhrase.
// Go's %q can emit escape sequences that aren't Swift string literals.
var swiftEscapes = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\u2028", `\u{2028}`, "\u2029", `\u{2029}`)

func swiftString(s string) string { return `"` + swiftEscapes.Replace(s) + `"` }

// Prefixes in the template keep keywords and leading digits harmless. Escape
// underscores too so changing order or adding a similar ID never renames a type.
var intentID = strings.NewReplacer("_", "_u", "-", "_h", ".", "_d", ":", "_c")

func swiftPhrase(s string) string {
	out := strings.Replace(swiftString(s), "{app}", `\(.applicationName)`, 1)
	for {
		idx := strings.Index(out, "{$")
		if idx < 0 {
			break
		}
		end := strings.IndexByte(out[idx+2:], '}')
		if end < 0 {
			break
		}
		name := out[idx+2 : idx+2+end]
		out = out[:idx] + `\(\.$input_` + intentID.Replace(name) + `)` + out[idx+2+end+1:]
	}
	return out
}

func swiftParamSummary(i appintents.Intent) string {
	out := swiftString(i.ParameterSummary)
	for _, p := range i.Parameters {
		out = strings.ReplaceAll(out, "{"+p.ID+"}", `\(\.$input_`+intentID.Replace(p.ID)+`)`)
	}
	return out
}

func swiftParamType(p appintents.Parameter) string {
	base := "String"
	switch p.Type {
	case appintents.ParamBool:
		base = "Bool"
	case appintents.ParamInt:
		base = "Int"
	case appintents.ParamEnum:
		base = "GofastrEnum_" + intentID.Replace(p.EnumID)
	case appintents.ParamEntity:
		base = "GofastrEntity_" + intentID.Replace(p.EntityID)
	}
	if p.Optional {
		return base + "?"
	}
	return base
}

func swiftParamDefault(p appintents.Parameter) string {
	if p.Default == "" {
		return ""
	}
	switch p.Type {
	case appintents.ParamBool, appintents.ParamInt:
		return ", default: " + p.Default
	case appintents.ParamEnum:
		return ", default: .case_" + intentID.Replace(p.Default)
	default:
		return ", default: " + swiftString(p.Default)
	}
}

func swiftParamEncode(p appintents.Parameter) string {
	name := "input_" + intentID.Replace(p.ID)
	switch p.Type {
	case appintents.ParamBool:
		if p.Optional {
			return name + `.map { $0 ? "true" : "false" }`
		}
		return name + ` ? "true" : "false"`
	case appintents.ParamInt:
		if p.Optional {
			return name + ".map(String.init)"
		}
		return "String(" + name + ")"
	case appintents.ParamEnum:
		if p.Optional {
			return name + "?.rawValue"
		}
		return name + ".rawValue"
	case appintents.ParamEntity:
		if p.Optional {
			return name + "?.id"
		}
		return name + ".id"
	default:
		return name
	}
}

func renderIOSAppIntents(data []byte) ([]byte, error) {
	manifest, err := appintents.Parse(data)
	if err != nil {
		return nil, err
	}
	intentsByID := make(map[string]appintents.Intent, len(manifest.Shortcuts))
	for _, s := range manifest.Shortcuts {
		intentsByID[s.ID] = s
	}
	t, err := template.New("AppIntents.swift.tmpl").Funcs(template.FuncMap{
		"swift":        swiftString,
		"id":           intentID.Replace,
		"phrase":       swiftPhrase,
		"summary":      swiftParamSummary,
		"paramType":    swiftParamType,
		"paramDefault": swiftParamDefault,
		"paramEncode":  swiftParamEncode,
		"isBackground": func(i appintents.Intent) bool { return i.Mode == appintents.ModeBackground },
		"hasDialog":    func(i appintents.Intent) bool { return i.Dialog != "" },
		"controlRoute": func(c appintents.Control) (string, error) {
			return resolveControlRoute(c, intentsByID)
		},
		"target": func(i appintents.Intent) (string, error) {
			// Only routing, action, dialog, and parameter schema cross the gomobile boundary.
			data, err := json.Marshal(struct {
				TargetRoute string
				Parameters  []appintents.Parameter
				Mode        appintents.IntentMode `json:",omitempty"`
				Action      string                `json:",omitempty"`
				Dialog      string                `json:",omitempty"`
			}{i.TargetRoute, i.Parameters, i.Mode, i.Action, i.Dialog})
			return swiftString(string(data)), err
		},
	}).ParseFS(templates, "templates/ios/AppIntents.swift.tmpl")
	if err != nil {
		return nil, err
	}
	var source bytes.Buffer
	err = t.Execute(&source, manifest)
	return source.Bytes(), err
}

func resolveControlRoute(c appintents.Control, intentsByID map[string]appintents.Intent) (string, error) {
	if c.TargetRoute != "" {
		return c.TargetRoute, nil
	}
	intent, ok := intentsByID[c.IntentID]
	if !ok {
		return "", fmt.Errorf("control %q references unknown intent %q", c.ID, c.IntentID)
	}
	return intent.Route(nil)
}

func renderIOSControlWidgets(data []byte) ([]byte, bool, error) {
	manifest, err := appintents.Parse(data)
	if err != nil {
		return nil, false, err
	}
	if len(manifest.Controls) == 0 {
		return nil, false, nil
	}
	t, err := template.New("ControlWidgets.swift.tmpl").Funcs(template.FuncMap{
		"swift": swiftString,
		"id":    intentID.Replace,
	}).ParseFS(templates, "templates/ios/ControlWidgets.swift.tmpl")
	if err != nil {
		return nil, false, err
	}
	var source bytes.Buffer
	if err := t.Execute(&source, manifest); err != nil {
		return nil, false, err
	}
	return source.Bytes(), true, nil
}

// swiftc runs outside Xcode's build system. Emit one module-wide constants
// file so the metadata processor can discover the compiled intents.
func intentCompilerFlags(work string) []string {
	return intentTargetCompilerFlags(work, "GofastrHost")
}

func intentTargetCompilerFlags(work, moduleName string) []string {
	return []string{"-framework", "AppIntents", "-whole-module-optimization",
		"-emit-const-values-path", filepath.Join(work, moduleName+".swiftconstvalues"),
		"-Xfrontend", "-const-gather-protocols-file", "-Xfrontend", filepath.Join(work, "IntentProtocols.json")}
}

func extractIntentMetadata(r *runner, a app, work, bundle, sdk string, t iosTarget) error {
	prefix := "GofastrIntent_"
	if a.iosNoShortcuts {
		prefix = ""
	}
	return extractTargetIntentMetadata(r, a, work, bundle, "GofastrHost", a.ID, a.Exe,
		[]string{filepath.Join(work, "renderer", intentSource)},
		filepath.Join(work, "GofastrHost.swiftconstvalues"), sdk, t, prefix, a.iosHasButtonControls)
}

func extractWidgetIntentMetadata(r *runner, a app, work, bundle, bundleID, exeName string, sourceFiles []string, sdk string, t iosTarget, hasControls bool) error {
	return extractTargetIntentMetadata(r, a, work, bundle, "GofastrWidgetExtension", bundleID, exeName,
		sourceFiles, filepath.Join(work, "GofastrWidgetExtension.swiftconstvalues"),
		sdk, t, "GofastrSelectWidgetKindIntent", hasControls)
}

func extractTargetIntentMetadata(r *runner, a app, work, bundle, moduleName, bundleID, exeName string, sourceFiles []string, constPath, sdk string, t iosTarget, verifyPrefix string, requireControl bool) error {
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
		var list strings.Builder
		for _, s := range sourceFiles {
			list.WriteString(s)
			list.WriteByte('\n')
		}
		if err := writeSource(sources, []byte(list.String())); err != nil {
			return err
		}
		return writeSource(constants, []byte(constPath+"\n"))
	}); err != nil {
		return err
	}
	if err := r.run("extract App Intents metadata", "xcrun", "appintentsmetadataprocessor",
		"--toolchain-dir", toolchain, "--module-name", moduleName, "--sdk-root", sdk,
		"--xcode-version", build, "--platform-family", "iOS", "--deployment-target", a.MinOS,
		"--bundle-identifier", bundleID, "--target-triple", t.triple, "--output", bundle,
		"--binary-file", filepath.Join(bundle, exeName), "--source-file-list", sources,
		"--swift-const-vals-list", constants, "--compile-time-extraction", "--validate-assistant-intents"); err != nil {
		return err
	}
	return r.do("verify App Intents metadata before signing", func() error {
		return verifyTargetIntentMetadata(bundle, verifyPrefix, requireControl)
	})
}

func verifyIntentMetadata(bundle string) error {
	return verifyTargetIntentMetadata(bundle, "GofastrIntent_", false)
}

func verifyTargetIntentMetadata(bundle, requiredPrefix string, requireControl bool) error {
	data, err := os.ReadFile(filepath.Join(bundle, "Metadata.appintents", "extract.actionsdata"))
	if err != nil {
		return err
	}
	var metadata struct {
		Actions  map[string]json.RawMessage
		Entities map[string]json.RawMessage
		Enums    []json.RawMessage
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return fmt.Errorf("invalid App Intents metadata: %w", err)
	}
	foundRequired, foundControl := requiredPrefix == "", !requireControl
	for name := range metadata.Actions {
		if requiredPrefix != "" && strings.Contains(name, requiredPrefix) {
			foundRequired = true
		}
		if strings.Contains(name, "GofastrControl") {
			foundControl = true
		}
	}
	if requiredPrefix == "" && len(metadata.Actions) == 0 && len(metadata.Entities) == 0 && len(metadata.Enums) == 0 {
		return errors.New("Xcode did not extract any declared App Intents metadata")
	}
	if !foundRequired {
		return errors.New("Xcode did not extract any declared App Intents")
	}
	if !foundControl {
		return errors.New("Xcode did not extract any declared ControlWidget intents")
	}
	return nil
}
