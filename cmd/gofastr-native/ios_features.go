package main

import (
	"io/fs"
	"path/filepath"

	renderios "github.com/DonaldMurillo/gofastr-native/render/ios"
	"github.com/DonaldMurillo/gofastr-native/render/ios/shareextension"
)

// Feature executables contain only native adapters and shared wire DTOs. They
// never link the Go app or inherit its private Keychain access group.
func buildIOSFeatureExtensions(r *runner, a app, work, appDir, sdk, target string) error {
	return buildIOSExtensions(r, a, work, appDir, sdk, iosTarget{sdk: "iphonesimulator", gomobile: "iossimulator", triple: target}, nil)
}

// buildIOSExtensions compiles and signs the share and widget extensions
// for target. A nil signer signs ad hoc with the simulator entitlements.
func buildIOSExtensions(r *runner, a app, work, appDir, sdk string, t iosTarget, signer iosSigner) error {
	type feature struct {
		enabled             bool
		name, module, plist string
		shared              []string
		sources             fs.ReadFileFS
		frameworks          []string
		weakFrameworks      []string
	}
	widgetSources, err := fs.Sub(renderios.WidgetSources, "widget-extension")
	if err != nil {
		return err
	}
	features := []feature{
		{a.ReceiveShares, "Share", "GofastrShareExtension", "ShareExtension.plist.tmpl", []string{"GofastrIncomingShares.swift"}, shareextension.Sources, []string{"UIKit", "Social", "UniformTypeIdentifiers"}, nil},
		{a.Widgets || a.LiveActivities, "Widget", "GofastrWidgetExtension", "WidgetExtension.plist.tmpl", []string{"GofastrWidgets.swift", "GofastrLiveActivities.swift"}, widgetSources.(fs.ReadFileFS), []string{"SwiftUI", "WidgetKit"}, []string{"ActivityKit"}},
	}
	for _, f := range features {
		if !f.enabled {
			continue
		}
		ext := a
		ext.ID, ext.Exe = a.ID+"."+f.name, f.name
		ext.AppLinkHosts, ext.IOSPasskeysRPIDs = nil, nil
		ext.SecureStorage, ext.SignInWithApple, ext.Calendar, ext.Push = false, false, false, false
		directory, bundle := filepath.Join(work, "ios-"+f.name), filepath.Join(appDir, "PlugIns", f.name+".appex")
		if err := r.do("prepare "+f.name+" extension bundle", func() error {
			if err := writeRendered("templates/ios/"+f.plist, filepath.Join(bundle, "Info.plist"), ext); err != nil {
				return err
			}
			if signer == nil {
				if err := writeRendered("templates/ios/DeviceFeatures.entitlements.tmpl", filepath.Join(directory, "Extension.entitlements"), ext); err != nil {
					return err
				}
			}
			for _, sharedFile := range f.shared {
				content, err := renderios.Sources.ReadFile(sharedFile)
				if err != nil {
					return err
				}
				if err := writeSource(filepath.Join(directory, sharedFile), content); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return err
		}
		sources, err := copyIOSLibrary(r, f.sources, directory, f.name+" extension")
		if err != nil {
			return err
		}
		args := []string{"--sdk", t.sdk, "swiftc", "-parse-as-library", "-application-extension", "-O", "-module-name", f.module, "-target", t.triple, "-sdk", sdk, "-framework", "Foundation"}
		for _, framework := range f.frameworks {
			args = append(args, "-framework", framework)
		}
		for _, framework := range f.weakFrameworks {
			args = append(args, "-Xlinker", "-weak_framework", "-Xlinker", framework)
		}
		if f.name == "Share" {
			args = append(args, "-Xlinker", "-e", "-Xlinker", "_NSExtensionMain")
		}
		args = append(args, "-o", filepath.Join(bundle, ext.Exe))
		args = append(args, sources...)
		for _, sharedFile := range f.shared {
			args = append(args, filepath.Join(directory, sharedFile))
		}
		if err := r.run("compile "+f.name+" extension", "xcrun", args...); err != nil {
			return err
		}
		if err := addIOSPrivacyManifest(r, ext, bundle); err != nil {
			return err
		}
		if signer != nil {
			if err := signer.sign(r, f.name+" extension", ext.ID, bundle); err != nil {
				return err
			}
			continue
		}
		if err := r.run("sign "+f.name+" extension", "codesign", "--force", "--sign", "-", "--timestamp=none", "--entitlements", filepath.Join(directory, "Extension.entitlements"), bundle); err != nil {
			return err
		}
	}
	return nil
}
