package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	stdmaps "maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
	renderarcore "github.com/DonaldMurillo/gofastr-native/render/android/arcore"
	renderbilling "github.com/DonaldMurillo/gofastr-native/render/android/billing"
	renderfcm "github.com/DonaldMurillo/gofastr-native/render/android/fcm"
)

func copyEmbeddedSources(r *runner, library fs.ReadFileFS, directory, stepPrefix string) ([]string, error) {
	entries, err := fs.ReadDir(library, ".")
	if err != nil {
		return nil, err
	}
	var sources []string
	for _, entry := range entries {
		dst := filepath.Join(directory, entry.Name())
		if err := r.do(stepPrefix+entry.Name(), func() error {
			content, err := library.ReadFile(entry.Name())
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
		if err := r.do("copy Health Connect privacy policy activity", func() error { return writeSource(path, a.healthRationaleJava) }); err != nil {
			return nil, err
		}
		sources = append(sources, path)
	}
	for _, svc := range []struct {
		on               bool
		file, desc, tmpl string
	}{
		{a.BackgroundRefresh, "BackgroundService.java", "generate background refresh job binding", "templates/android/BackgroundService.java.tmpl"},
		{len(a.AndroidBackgroundJobs) > 0, "NamedBackgroundService.java", "generate named background job binding", "templates/android/NamedBackgroundService.java.tmpl"},
	} {
		if !svc.on {
			continue
		}
		service := filepath.Join(filepath.Dir(activity), svc.file)
		if err := r.do(svc.desc, func() error { return writeRendered(svc.tmpl, service, a) }); err != nil {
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
	for _, prov := range []struct {
		on                         bool
		src                        fs.ReadFileFS
		sub, stepPrefix, installer string
	}{
		{a.PlayBillingConfig != "", renderbilling.Sources, "billing", "copy Android Play Billing provider ", ""},
		{a.ARCoreAAR != "", renderarcore.Sources, "arcore", "copy Android ARCore provider ", "        dev.gofastr.nativeui.ARCore.install();\n"},
		{a.PushConfig != "", renderfcm.Sources, "fcm", "copy Android push provider ", "        dev.gofastr.nativeui.fcm.FcmPush.install();\n"},
	} {
		if !prov.on {
			continue
		}
		copied, err := copyEmbeddedSources(r, prov.src, filepath.Join(dir, "renderer", prov.sub), prov.stepPrefix)
		if err != nil {
			return nil, err
		}
		sources = append(sources, copied...)
		if prov.installer != "" {
			factories = append(factories, prov.installer)
		}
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

// androidHostSourceRoots are the directories under dir that only prepareAndroidHost writes.
func androidHostSourceRoots(dir string) []string {
	roots := []string{filepath.Join(dir, "src"), filepath.Join(dir, "renderer"), filepath.Join(dir, "health"), filepath.Join(dir, "webview")}
	if extensions, err := filepath.Glob(filepath.Join(dir, "extension-*")); err == nil {
		roots = append(roots, extensions...)
	}
	return roots
}

func prepareAndroidRenderer(r *runner, dir string) ([]string, error) {
	return copyEmbeddedSources(r, renderandroid.Sources, filepath.Join(dir, "renderer"), "copy native Android renderer ")
}

func (a app) androidBindPackages() []string {
	packages := []string{a.PkgPath}
	for _, definition := range a.Extensions {
		if definition.manifest.Android != nil {
			for _, bind := range definition.manifest.Android.Bind {
				packages = append(packages, definition.importPath+"/"+bind)
			}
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

// AndroidRTCScreenShare reports whether the manifest declares the screen
// capture service and consent activity of gofastr.rtc/v1: the app was built
// with --android-screen-share and compiles that extension's Android adapter.
func (a app) AndroidRTCScreenShare() bool {
	if !a.AndroidScreenShare {
		return false
	}
	for _, d := range a.Extensions {
		if d.manifest.Name == "gofastr.rtc/v1" && d.manifest.Android != nil {
			return true
		}
	}
	return false
}

// AndroidExtensionPermissions lists extension permissions the manifest template does not already declare, in a stable order.
func (a app) AndroidExtensionPermissions() []string {
	seen := map[string]bool{
		"android.permission.ACCESS_COARSE_LOCATION":              a.Location || a.AndroidBackgroundLocation,
		"android.permission.ACCESS_FINE_LOCATION":                a.Location || a.AndroidBackgroundLocation,
		"android.permission.ACCESS_BACKGROUND_LOCATION":          a.AndroidBackgroundLocation,
		"android.permission.INTERNET":                            true,
		"android.permission.POST_NOTIFICATIONS":                  true,
		"android.permission.RECEIVE_BOOT_COMPLETED":              true,
		"android.permission.RECORD_AUDIO":                        a.MicrophoneUsage != "",
		"android.permission.USE_BIOMETRIC":                       a.SecureStorage && a.BiometricUsage != "",
		"android.permission.ACCESS_LOCAL_NETWORK":                a.AndroidLocalNetwork && a.TargetSDK >= 37,
		"android.permission.ACCESS_NETWORK_STATE":                a.NetworkStatus || len(a.AndroidBackgroundJobs) > 0,
		"android.permission.CAMERA":                              a.ARCoreAAR != "",
		"android.permission.BLUETOOTH_SCAN":                      a.BluetoothLE,
		"android.permission.BLUETOOTH_CONNECT":                   a.BluetoothLE,
		"android.permission.NFC":                                 a.AndroidNFC,
		"android.permission.ACTIVITY_RECOGNITION":                a.AndroidSteps,
		"android.permission.FOREGROUND_SERVICE":                  a.AndroidBackgroundAudio || a.AndroidBackgroundLocation || a.AndroidScreenShare,
		"android.permission.FOREGROUND_SERVICE_MEDIA_PROJECTION": a.AndroidScreenShare,
		"android.permission.FOREGROUND_SERVICE_MICROPHONE":       a.AndroidScreenShare,
		"android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK":   a.AndroidBackgroundAudio,
		"android.permission.FOREGROUND_SERVICE_LOCATION":         a.AndroidBackgroundLocation,
	}
	var permissions []string
	for _, d := range a.Extensions {
		if d.manifest.Android != nil {
			for _, p := range d.manifest.Android.Permissions {
				if a.TargetSDK < 37 && d.manifest.Name == "gofastr.nearby/v1" && p == "android.permission.ACCESS_LOCAL_NETWORK" {
					continue
				}
				if !seen[p] {
					seen[p] = true
					permissions = append(permissions, p)
				}
			}
		}
	}
	sort.Strings(permissions)
	return permissions
}

type androidQuery struct{ Package, Action string }

func (a app) AndroidExtensionQueries() []androidQuery {
	seen := map[string]bool{}
	var names []string
	for _, d := range a.Extensions {
		if d.manifest.Android != nil {
			for _, q := range d.manifest.Android.Queries {
				if !seen[q] {
					seen[q] = true
					names = append(names, q)
				}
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

func (a app) AndroidManifestFeatures() []extension.AndroidFeature {
	camera := a.AndroidDeclaresCamera()
	required := map[string]bool{}
	for name, enabled := range map[string]bool{
		"android.hardware.bluetooth_le":       a.BluetoothLE,
		"android.hardware.nfc":                a.AndroidNFC,
		"android.hardware.sensor.stepcounter": a.AndroidSteps,
		"android.hardware.camera.ar":          a.ARCoreAAR != "",
		"android.hardware.camera":             camera,
		"android.hardware.camera.autofocus":   camera,
	} {
		if enabled {
			required[name] = false
		}
	}
	for _, d := range a.Extensions {
		if d.manifest.Android != nil {
			for _, f := range d.manifest.Android.Features {
				required[f.Name] = required[f.Name] || f.Required
			}
		}
	}
	features := make([]extension.AndroidFeature, 0, len(required))
	for _, name := range slices.Sorted(stdmaps.Keys(required)) {
		features = append(features, extension.AndroidFeature{Name: name, Required: required[name]})
	}
	return features
}

func (a app) AndroidUSBReceiverPermission() string {
	for _, d := range a.Extensions {
		if d.manifest.Name == "gofastr.usb/v1" && d.manifest.Android != nil {
			return a.ID + ".GOFASTR_USB_PERMISSION"
		}
	}
	return ""
}

func (a app) AndroidDeclaresCamera() bool {
	return a.ARCoreAAR != "" || slices.Contains(a.AndroidExtensionPermissions(), "android.permission.CAMERA")
}

func configureAndroidHealthRationale(a app) ([]byte, error) {
	hasHealth := slices.ContainsFunc(a.AndroidExtensionPermissions(), func(p string) bool { return strings.HasPrefix(p, "android.permission.health.") })
	if a.HealthRationale == "" {
		if hasHealth {
			return nil, errors.New("Health Connect permissions require --android-health-rationale with the app's privacy policy activity")
		}
		return nil, nil
	}
	if !hasHealth {
		return nil, errors.New("--android-health-rationale requires a compiled extension that declares Health Connect permissions")
	}
	file, err := os.Open(a.HealthRationale)
	if err != nil {
		return nil, fmt.Errorf("open --android-health-rationale: %w", err)
	}
	defer file.Close()
	const maxSource = 512 * 1024
	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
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

func discoverWebViewFeatures(r *runner, packagePath string) ([]string, error) {
	definitions, err := discoverPlatformExtensions(r, packagePath, "android")
	if err != nil {
		return nil, err
	}
	var features []string
	for _, d := range definitions {
		if d.manifest.HasWebView() {
			for _, f := range d.manifest.WebView.Permissions {
				if !slices.Contains(features, f) {
					features = append(features, f)
				}
			}
		}
	}
	sort.Strings(features)
	return features, nil
}

func (a app) WebViewCamera() bool { return slices.Contains(a.WebViewFeatures, "camera") }

func (a app) WebViewGeolocation() bool { return slices.Contains(a.WebViewFeatures, "geolocation") }

func (a app) WebViewMicrophone() bool { return a.MicrophoneUsage != "" }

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

func (a app) AndroidExtensionServices() []extension.AndroidService {
	var services []extension.AndroidService
	for _, d := range a.Extensions {
		if d.manifest.Android != nil {
			services = append(services, d.manifest.Android.Services...)
		}
	}
	return services
}

func writeSource(path string, content []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return projectfs.WriteOwnerOnly(path, content)
}

func prepareAndroidFeatureResources(r *runner, sdk androidSDK, a app, dir string) ([]string, error) {
	icons, err := compileLauncherIcons(r, sdk, a.Icon, dir)
	if err != nil {
		return nil, err
	}
	if !a.Widgets {
		return icons, nil
	}
	resource, layout := filepath.Join(dir, "res", "xml", "gofastr_widget.xml"), filepath.Join(dir, "res", "layout", "gofastr_widget.xml")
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
	return append(icons, "-R", compiled), nil
}
