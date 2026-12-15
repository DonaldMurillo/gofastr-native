package main

import (
	"errors"
	"fmt"
	"io"
	stdmaps "maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderarcore "github.com/DonaldMurillo/gofastr-native/render/android/arcore"
	renderbilling "github.com/DonaldMurillo/gofastr-native/render/android/billing"
	renderfcm "github.com/DonaldMurillo/gofastr-native/render/android/fcm"
)

func prepareAndroidHost(r *runner, a app, dir string) ([]string, error) {
	activity := filepath.Join(dir, "src", filepath.FromSlash(strings.ReplaceAll(a.ID, ".", "/")), "MainActivity.java")
	if err := r.do("generate Android binding bootstrap", func() error { return writeRendered("templates/android/MainActivity.java.tmpl", activity, a) }); err != nil {
		return nil, err
	}
	sources := []string{activity}
	if a.Renderer != "native" {
		if a.HostTemplate != "" {
			return sources, nil
		}
		webViewSources, err := prepareAndroidWebViewSources(r, dir)
		return append(sources, webViewSources...), err
	}
	if a.AndroidHealthRationaleClass() != "" {
		path := filepath.Join(dir, "health", "HealthPermissionsRationaleActivity.java")
		if err := r.do("copy Health Connect privacy policy activity", func() error {
			return writeSource(path, a.healthRationaleJava)
		}); err != nil {
			return nil, err
		}
		sources = append(sources, path)
	}
	if a.BackgroundRefresh {
		service := filepath.Join(filepath.Dir(activity), "BackgroundService.java")
		if err := r.do("generate background refresh job binding", func() error { return writeRendered("templates/android/BackgroundService.java.tmpl", service, a) }); err != nil {
			return nil, err
		}
		sources = append(sources, service)
	}
	if len(a.AndroidBackgroundJobs) > 0 {
		service := filepath.Join(filepath.Dir(activity), "NamedBackgroundService.java")
		if err := r.do("generate named background job binding", func() error {
			return writeRendered("templates/android/NamedBackgroundService.java.tmpl", service, a)
		}); err != nil {
			return nil, err
		}
		sources = append(sources, service)
	}
	renderer, err := prepareAndroidRenderer(r, dir)
	if err != nil {
		return nil, err
	}
	sources = append(sources, renderer...)
	var factories []string
	if a.PlayBillingConfig != "" {
		entries, err := renderbilling.Sources.ReadDir(".")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			dst := filepath.Join(dir, "renderer", "billing", entry.Name())
			if err := r.do("copy Android Play Billing provider "+entry.Name(), func() error {
				content, err := renderbilling.Sources.ReadFile(entry.Name())
				if err != nil {
					return err
				}
				return writeSource(dst, content)
			}); err != nil {
				return nil, err
			}
			sources = append(sources, dst)
		}
	}
	if a.ARCoreAAR != "" {
		entries, err := renderarcore.Sources.ReadDir(".")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			dst := filepath.Join(dir, "renderer", "arcore", entry.Name())
			if err := r.do("copy Android ARCore provider "+entry.Name(), func() error {
				content, err := renderarcore.Sources.ReadFile(entry.Name())
				if err != nil {
					return err
				}
				return writeSource(dst, content)
			}); err != nil {
				return nil, err
			}
			sources = append(sources, dst)
		}
		factories = append(factories, "        dev.gofastr.nativeui.ARCore.install();\n")
	}
	if a.PushConfig != "" {
		entries, err := renderfcm.Sources.ReadDir(".")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			dst := filepath.Join(dir, "renderer", "fcm", entry.Name())
			if err := r.do("copy Android push provider "+entry.Name(), func() error {
				content, err := renderfcm.Sources.ReadFile(entry.Name())
				if err != nil {
					return err
				}
				return writeSource(dst, content)
			}); err != nil {
				return nil, err
			}
			sources = append(sources, dst)
		}
		factories = append(factories, "        dev.gofastr.nativeui.fcm.FcmPush.install();\n")
	}
	seen := map[string]bool{}
	for index, definition := range a.Extensions {
		var args string
		if definition.manifest.Name == maps.Name {
			if a.androidMapConfig == "" {
				continue
			}
			args = strconv.Quote(a.androidMapConfig)
		}
		adapter := definition.manifest.Android
		if adapter == nil {
			return nil, fmt.Errorf("extension %s has no native Android adapter", definition.manifest.Name)
		}
		class := extension.JavaClass(adapter.Factory)
		if seen[class] {
			return nil, fmt.Errorf("duplicate Android extension factory %s", class)
		}
		seen[class] = true
		factories = append(factories, "        Extensions.install("+strconv.Quote(definition.manifest.Name)+", new "+class+"("+args+"));\n")
		for _, source := range adapter.Sources {
			dst := filepath.Join(dir, fmt.Sprintf("extension-%d", index), filepath.Base(source))
			if err := r.do("copy Android extension "+source, func() error {
				content, err := extensionAsset(definition.directory, source, 512*1024)
				if err != nil {
					return err
				}
				return writeSource(dst, content)
			}); err != nil {
				return nil, err
			}
			sources = append(sources, dst)
		}
	}
	catalog := filepath.Join(dir, "src", filepath.FromSlash(strings.ReplaceAll(a.ID, ".", "/")), "CompiledExtensions.java")
	if err := r.do("generate Android extension catalog", func() error {
		return writeSource(catalog, []byte("package "+a.ID+";\nimport dev.gofastr.nativeui.Extensions;\nfinal class CompiledExtensions { static void install() {\n"+strings.Join(factories, "")+"} }\n"))
	}); err != nil {
		return nil, err
	}
	return append(sources, catalog), nil
}

// androidHostSourceRoots are the directories under dir that only
// prepareAndroidHost writes: the generated activity and catalog, the copied
// renderers and the compiled extensions' Java adapters.
func androidHostSourceRoots(dir string) []string {
	roots := []string{filepath.Join(dir, "src"), filepath.Join(dir, "renderer"), filepath.Join(dir, "health"), filepath.Join(dir, "webview")}
	if extensions, err := filepath.Glob(filepath.Join(dir, "extension-*")); err == nil {
		roots = append(roots, extensions...)
	}
	return roots
}

func prepareAndroidRenderer(r *runner, dir string) ([]string, error) {
	entries, err := renderandroid.Sources.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var sources []string
	for _, entry := range entries {
		dst := filepath.Join(dir, "renderer", entry.Name())
		if err := r.do("copy native Android renderer "+entry.Name(), func() error {
			content, err := renderandroid.Sources.ReadFile(entry.Name())
			if err != nil {
				return err
			}
			return writeSource(dst, content)
		}); err != nil {
			return nil, err
		}
		sources = append(sources, dst)
	}
	return sources, nil
}

// androidBindPackages is the app package followed by every Go package a
// compiled extension asks gomobile to bind beside it.
func (a app) androidBindPackages() []string {
	packages := []string{a.PkgPath}
	for _, definition := range a.Extensions {
		if definition.manifest.Android == nil {
			continue
		}
		for _, bind := range definition.manifest.Android.Bind {
			packages = append(packages, definition.importPath+"/"+bind)
		}
	}
	return packages
}

func (a app) androidRuntimeBindPackages() []string {
	packages := a.androidBindPackages()
	if a.Renderer == "native" {
		packages = append(packages, "github.com/DonaldMurillo/gofastr-native/render/android/streambind")
		if len(a.AndroidBackgroundJobs) > 0 {
			packages = append(packages, "github.com/DonaldMurillo/gofastr-native/device/jobs")
		}
	}
	return packages
}

// AndroidExtensionPermissions lists extension permissions the manifest
// template does not already declare, in a stable order.
func (a app) AndroidExtensionPermissions() []string {
	seen := map[string]bool{"android.permission.ACCESS_COARSE_LOCATION": a.Location || a.AndroidBackgroundLocation,
		"android.permission.ACCESS_FINE_LOCATION":       a.Location || a.AndroidBackgroundLocation,
		"android.permission.ACCESS_BACKGROUND_LOCATION": a.AndroidBackgroundLocation,
		"android.permission.INTERNET":                   true, "android.permission.POST_NOTIFICATIONS": true,
		"android.permission.RECEIVE_BOOT_COMPLETED": true, "android.permission.RECORD_AUDIO": a.MicrophoneUsage != "",
		"android.permission.USE_BIOMETRIC": a.SecureStorage && a.BiometricUsage != "", "android.permission.ACCESS_NETWORK_STATE": a.NetworkStatus || len(a.AndroidBackgroundJobs) > 0,
		"android.permission.CAMERA": a.ARCoreAAR != "", "android.permission.BLUETOOTH_SCAN": a.BluetoothLE, "android.permission.NFC": a.AndroidNFC, "android.permission.ACTIVITY_RECOGNITION": a.AndroidSteps, "android.permission.BLUETOOTH_CONNECT": a.BluetoothLE,
		"android.permission.FOREGROUND_SERVICE":                a.AndroidBackgroundAudio || a.AndroidBackgroundLocation,
		"android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK": a.AndroidBackgroundAudio,
		"android.permission.FOREGROUND_SERVICE_LOCATION":       a.AndroidBackgroundLocation}
	var permissions []string
	for _, definition := range a.Extensions {
		if definition.manifest.Android == nil {
			continue
		}
		for _, permission := range definition.manifest.Android.Permissions {
			if !seen[permission] {
				seen[permission] = true
				permissions = append(permissions, permission)
			}
		}
	}
	sort.Strings(permissions)
	return permissions
}

// androidQuery is one <queries> child an extension asks for: a package
// name, or an intent action.
type androidQuery struct {
	Package, Action string
}

// AndroidExtensionQueries lists the package and intent-action queries
// compiled extensions declare, without repeats, in a stable order.
func (a app) AndroidExtensionQueries() []androidQuery {
	seen := map[string]bool{}
	var names []string
	for _, definition := range a.Extensions {
		if definition.manifest.Android == nil {
			continue
		}
		for _, query := range definition.manifest.Android.Queries {
			if !seen[query] {
				seen[query] = true
				names = append(names, query)
			}
		}
	}
	sort.Strings(names)
	queries := make([]androidQuery, 0, len(names))
	for _, name := range names {
		if extension.AndroidQueryIsAction(name) {
			queries = append(queries, androidQuery{Action: name})
		} else {
			queries = append(queries, androidQuery{Package: name})
		}
	}
	return queries
}

// AndroidExtensionFeatures lists the <uses-feature> entries compiled
// extensions declare that the manifest template does not already write. A
// feature any extension requires is required.
func (a app) AndroidExtensionFeatures() []extension.AndroidFeature {
	declared := map[string]bool{
		"android.hardware.bluetooth_le":       a.BluetoothLE,
		"android.hardware.nfc":                a.AndroidNFC,
		"android.hardware.sensor.stepcounter": a.AndroidSteps,
		"android.hardware.camera.ar":          a.ARCoreAAR != "",
		"android.hardware.camera":             a.AndroidDeclaresCamera(),
		"android.hardware.camera.autofocus":   a.AndroidDeclaresCamera(),
	}
	required := map[string]bool{}
	for _, definition := range a.Extensions {
		if definition.manifest.Android == nil {
			continue
		}
		for _, feature := range definition.manifest.Android.Features {
			if !declared[feature.Name] {
				required[feature.Name] = required[feature.Name] || feature.Required
			}
		}
	}
	features := make([]extension.AndroidFeature, 0, len(required))
	for _, name := range slices.Sorted(stdmaps.Keys(required)) {
		features = append(features, extension.AndroidFeature{Name: name, Required: required[name]})
	}
	return features
}

// AndroidUSBReceiverPermission protects the USB permission callback on API 24–32.
func (a app) AndroidUSBReceiverPermission() string {
	for _, definition := range a.Extensions {
		if definition.manifest.Name == "gofastr.usb/v1" && definition.manifest.Android != nil {
			return a.ID + ".GOFASTR_USB_PERMISSION"
		}
	}
	return ""
}

func (a app) AndroidDeclaresCamera() bool {
	return a.ARCoreAAR != "" || slices.Contains(a.AndroidExtensionPermissions(), "android.permission.CAMERA")
}

func configureAndroidHealthRationale(a app) ([]byte, error) {
	hasHealthPermissions := slices.ContainsFunc(a.AndroidExtensionPermissions(), func(permission string) bool {
		return strings.HasPrefix(permission, "android.permission.health.")
	})
	if a.HealthRationale == "" {
		if hasHealthPermissions {
			return nil, errors.New("Health Connect permissions require --android-health-rationale with the app's privacy policy activity")
		}
		return nil, nil
	}
	if !hasHealthPermissions {
		return nil, errors.New("--android-health-rationale requires a compiled extension that declares Health Connect permissions")
	}
	file, err := os.Open(a.HealthRationale)
	if err != nil {
		return nil, fmt.Errorf("open --android-health-rationale: %w", err)
	}
	defer file.Close()
	const maxSource = 512 * 1024
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("--android-health-rationale must point to a regular Java source file")
	}
	source, err := io.ReadAll(io.LimitReader(file, maxSource+1))
	if err != nil || len(source) == 0 || len(source) > maxSource {
		return nil, errors.New("--android-health-rationale must be a readable, nonempty Java source file of at most 512 KiB")
	}
	return source, nil
}

func (a app) AndroidHealthRationaleClass() string {
	if len(a.healthRationaleJava) == 0 {
		return ""
	}
	return "dev.gofastr.nativeui.HealthPermissionsRationaleActivity"
}

// discoverWebViewFeatures collects the browser features the WebView
// adapters in the app's dependency graph declare.
func discoverWebViewFeatures(r *runner, packagePath string) ([]string, error) {
	definitions, err := discoverPlatformExtensions(r, packagePath, "android")
	if err != nil {
		return nil, err
	}
	var features []string
	for _, definition := range definitions {
		if !definition.manifest.HasWebView() {
			continue
		}
		for _, feature := range definition.manifest.WebView.Permissions {
			if !slices.Contains(features, feature) {
				features = append(features, feature)
			}
		}
	}
	sort.Strings(features)
	return features, nil
}

// WebViewCamera, WebViewGeolocation and WebViewMicrophone report what the
// WebView shell may grant to the app's pages.
func (a app) WebViewCamera() bool      { return slices.Contains(a.WebViewFeatures, "camera") }
func (a app) WebViewGeolocation() bool { return slices.Contains(a.WebViewFeatures, "geolocation") }
func (a app) WebViewMicrophone() bool  { return a.MicrophoneUsage != "" }

// AndroidWebViewPermissions lists the Android permissions behind the
// WebView features, in a stable order.
func (a app) AndroidWebViewPermissions() []string {
	var permissions []string
	if a.WebViewGeolocation() {
		permissions = append(permissions, "android.permission.ACCESS_COARSE_LOCATION", "android.permission.ACCESS_FINE_LOCATION")
	}
	if a.WebViewCamera() {
		permissions = append(permissions, "android.permission.CAMERA")
	}
	if a.WebViewMicrophone() {
		permissions = append(permissions, "android.permission.RECORD_AUDIO")
	}
	return permissions
}

// AndroidExtensionServices lists library-owned services for the manifest.
func (a app) AndroidExtensionServices() []extension.AndroidService {
	var services []extension.AndroidService
	for _, definition := range a.Extensions {
		if definition.manifest.Android != nil {
			services = append(services, definition.manifest.Android.Services...)
		}
	}
	return services
}

func writeSource(path string, content []byte) error {
	// Reuse the template writer's directory and permission policy.
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return writeOwnerOnly(path, content)
}

func prepareAndroidFeatureResources(r *runner, sdk androidSDK, a app, dir string) ([]string, error) {
	if !a.Widgets {
		return nil, nil
	}
	resource := filepath.Join(dir, "res", "xml", "gofastr_widget.xml")
	layout := filepath.Join(dir, "res", "layout", "gofastr_widget.xml")
	if err := r.do("generate widget provider resources", func() error {
		content, err := renderandroid.Resources.ReadFile("resources/layout/gofastr_widget.xml")
		if err != nil {
			return err
		}
		if err := writeSource(layout, content); err != nil {
			return err
		}
		return writeRendered("templates/android/widget.xml.tmpl", resource, a)
	}); err != nil {
		return nil, err
	}
	compiled := filepath.Join(dir, "widget-resources.zip")
	if err := r.run("compile widget provider resources", sdk.tool("aapt2"), "compile", "-o", compiled, resource, layout); err != nil {
		return nil, err
	}
	return []string{"-R", compiled}, nil
}
