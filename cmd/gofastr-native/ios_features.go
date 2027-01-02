package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/jobs"
	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
	"github.com/DonaldMurillo/gofastr-native/render/ios/shareextension"
)

type iosBackgroundJobDeclaration struct {
	Name       string
	Identifier string
}

func parseIOSBackgroundJobs(bundleID, value string) ([]iosBackgroundJobDeclaration, error) {
	if value == "" {
		return nil, nil
	}
	const (
		maxJobs          = 32
		maxIdentifierLen = 200
	)
	parts := strings.SplitN(value, ",", maxJobs+1)
	if len(parts) > maxJobs {
		return nil, fmt.Errorf("--ios-background-jobs accepts up to %d names", maxJobs)
	}
	refreshID := bundleID + ".refresh"
	seen := make(map[jobs.Name]bool, len(parts))
	declarations := make([]iosBackgroundJobDeclaration, 0, len(parts))
	for _, part := range parts {
		name := jobs.Name(strings.TrimSpace(part))
		if err := name.Validate(); err != nil {
			return nil, fmt.Errorf("--ios-background-jobs: %w", err)
		}
		if seen[name] {
			return nil, fmt.Errorf("--ios-background-jobs repeats %q", name)
		}
		seen[name] = true
		identifier := bundleID + ".job." + string(name)
		if len(identifier) > maxIdentifierLen {
			return nil, fmt.Errorf("--ios-background-jobs: task identifier %q exceeds %d bytes", identifier, maxIdentifierLen)
		}
		if identifier == refreshID {
			return nil, fmt.Errorf("--ios-background-jobs: %q conflicts with background refresh identifier", name)
		}
		declarations = append(declarations, iosBackgroundJobDeclaration{Name: string(name), Identifier: identifier})
	}
	return declarations, nil
}

// Feature executables contain only native adapters and shared wire DTOs. They
// never link the Go app or inherit its private Keychain access group.
func buildIOSFeatureExtensions(r *runner, a app, work, appDir, sdk, target string) error {
	return buildIOSExtensions(r, a, work, appDir, sdk, iosTarget{sdk: "iphonesimulator", gomobile: "iossimulator", triple: target}, nil)
}

type iosExtensionFeature struct {
	enabled                     bool
	name, module, plist, shared string
	extraShared                 []string
	sources                     fs.ReadFileFS
	frameworks                  []string
	weakFrameworks              []string
}

// buildIOSExtensions compiles and signs the share and widget extensions
// for target. A nil signer signs ad hoc with the simulator entitlements.
func buildIOSExtensions(r *runner, a app, work, appDir, sdk string, t iosTarget, signer iosSigner) error {
	widgetSources, err := fs.Sub(renderios.WidgetSources, "widget-extension")
	if err != nil {
		return err
	}
	controlsFile := filepath.Join(work, "ios", controlSource)
	_, controlsErr := os.Stat(controlsFile)
	hasControls := a.IOSControls && (controlsErr == nil || r.dryRun)
	features := []iosExtensionFeature{
		{a.ReceiveShares, "Share", "GofastrShareExtension", "ShareExtension.plist.tmpl", "GofastrIncomingShares.swift", nil, shareextension.Sources, []string{"UIKit", "Social", "UniformTypeIdentifiers"}, nil},
		{a.hasIOSWidgetExtension(), "Widget", "GofastrWidgetExtension", "WidgetExtension.plist.tmpl", "GofastrWidgets.swift", []string{"GofastrLiveActivities.swift"}, widgetSources.(fs.ReadFileFS), []string{"SwiftUI", "UIKit", "WidgetKit"}, []string{"ActivityKit"}},
	}
	for _, f := range features {
		if !f.enabled {
			continue
		}
		if err := buildOneIOSExtension(r, a, f, work, appDir, sdk, t, signer, controlsFile, hasControls); err != nil {
			return err
		}
	}
	return nil
}

func buildOneIOSExtension(r *runner, a app, f iosExtensionFeature, work, appDir, sdk string, t iosTarget, signer iosSigner, controlsFile string, hasControls bool) error {
	ext := a
	ext.ID, ext.Exe = a.ID+"."+f.name, f.name
	ext.AppLinkHosts, ext.IOSPasskeysRPIDs, ext.IOSBackgroundJobs = nil, nil, nil
	ext.SecureStorage, ext.SignInWithApple, ext.Calendar, ext.Push, ext.BackgroundRefresh, ext.IOSNFC = false, false, false, false, false, false
	ext.IOSNFCUsage = ""
	directory, bundle := filepath.Join(work, "ios-"+f.name), filepath.Join(appDir, "PlugIns", f.name+".appex")
	if err := prepareIOSExtensionBundle(r, ext, f, directory, bundle, signer == nil); err != nil {
		return err
	}
	sources, err := copyIOSLibrary(r, f.sources, directory, f.name+" extension")
	if err != nil {
		return err
	}
	args, sources, widgetIntentSources := buildIOSExtensionCompileArgs(f, ext, directory, bundle, sdk, t, sources, controlsFile, hasControls)
	if err := r.run("compile "+f.name+" extension", "xcrun", args...); err != nil {
		return err
	}
	if err := addIOSPrivacyManifest(r, ext, bundle); err != nil {
		return err
	}
	if f.name == "Widget" {
		if err := extractWidgetIntentMetadata(r, ext, directory, bundle, ext.ID, ext.Exe, widgetIntentSources, sdk, t, hasControls); err != nil {
			return err
		}
	}
	if signer != nil {
		return signer.sign(r, f.name+" extension", ext.ID, bundle)
	}
	return r.run("sign "+f.name+" extension", "codesign", "--force", "--sign", "-", "--timestamp=none", "--entitlements", filepath.Join(directory, "Extension.entitlements"), bundle)
}

func prepareIOSExtensionBundle(r *runner, ext app, f iosExtensionFeature, directory, bundle string, adHoc bool) error {
	return r.do("prepare "+f.name+" extension bundle", func() error {
		if err := writeRendered("templates/ios/"+f.plist, filepath.Join(bundle, "Info.plist"), ext); err != nil {
			return err
		}
		if adHoc {
			if err := writeRendered("templates/ios/DeviceFeatures.entitlements.tmpl", filepath.Join(directory, "Extension.entitlements"), ext); err != nil {
				return err
			}
		}
		if f.name == "Widget" {
			if err := writeSource(filepath.Join(directory, "IntentProtocols.json"), []byte(intentProtocolsJSON)); err != nil {
				return err
			}
		}
		content, err := renderios.Sources.ReadFile(f.shared)
		if err != nil {
			return err
		}
		return writeExtensionSharedFiles(directory, f.shared, content, f.extraShared)
	})
}

func buildIOSExtensionCompileArgs(f iosExtensionFeature, ext app, directory, bundle, sdk string, t iosTarget, sources []string, controlsFile string, hasControls bool) ([]string, []string, []string) {
	args := []string{"--sdk", t.sdk, "swiftc", "-parse-as-library", "-application-extension", "-O", "-module-name", f.module, "-target", t.triple, "-sdk", sdk, "-framework", "Foundation"}
	for _, framework := range f.frameworks {
		args = append(args, "-framework", framework)
	}
	args = appendWeakFrameworks(args, f.weakFrameworks)
	var widgetIntentSources []string
	if f.name == "Widget" {
		args = append(args, intentTargetCompilerFlags(directory, f.module)...)
		widgetIntentSources = append(widgetIntentSources, sources...)
		if hasControls {
			args = append(args, "-DGOFASTR_HAS_CONTROLS")
			sources = append(sources, controlsFile)
			widgetIntentSources = append(widgetIntentSources, controlsFile)
		}
	}
	args = append(args, "-Xlinker", "-e", "-Xlinker", "_NSExtensionMain")
	args = append(append(args, "-o", filepath.Join(bundle, ext.Exe)), appendExtensionSharedPaths(sources, directory, f.shared, f.extraShared)...)
	return args, sources, widgetIntentSources
}

func writeExtensionSharedFiles(directory, shared string, content []byte, extra []string) error {
	if err := writeSource(filepath.Join(directory, shared), content); err != nil {
		return err
	}
	for _, name := range extra {
		data, err := renderios.Sources.ReadFile(name)
		if err != nil {
			return err
		}
		if err := writeSource(filepath.Join(directory, name), data); err != nil {
			return err
		}
	}
	return nil
}

func appendWeakFrameworks(args, frameworks []string) []string {
	for _, framework := range frameworks {
		args = append(args, "-Xlinker", "-weak_framework", "-Xlinker", framework)
	}
	return args
}

func appendExtensionSharedPaths(sources []string, directory, shared string, extra []string) []string {
	out := append(sources, filepath.Join(directory, shared))
	for _, name := range extra {
		out = append(out, filepath.Join(directory, name))
	}
	return out
}
