package main

import (
	"path/filepath"

	hostandroid "github.com/DonaldMurillo/gofastr-native/mobilehost/android"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// WebKit 1.7.0 supports the CLI's compile SDK floor (33) and has the
// origin-scoped message listener. These are its Apache-2.0 runtime dependencies.
var webViewLibraries = []pushLibrary{
	{"androidx.webkit", "webkit", "1.7.0", "aar", googleMaven, "e72e4a3886a701a07b066acb269dcc0a1a9a143610731f7b1255b2938d969f37"},
	{"androidx.annotation", "annotation", "1.2.0", "jar", googleMaven, "9029262bddce116e6d02be499e4afdba21f24c239087b76b3b57d7e98b490a36"},
	{"androidx.core", "core", "1.1.0", "aar", googleMaven, "76c7cfbe596fe3c09a6983bf1c89e889299c08ac9a3b52ce5182a088d056647e"},
	{"androidx.lifecycle", "lifecycle-runtime", "2.0.0", "aar", googleMaven, "e4afc9e636183f6f3e0edf1cf46121a492ffd2c673075bb07f55c7a99dd43cfb"},
	{"androidx.versionedparcelable", "versionedparcelable", "1.1.0", "aar", googleMaven, "9a1d77140ac222b7866b5054ee7d159bc1800987ed2d46dd6afdd145abb710c1"},
	{"androidx.collection", "collection", "1.0.0", "jar", googleMaven, "9c8d117b5c2bc120a1cdfeb857e05b495b16c36013570372a708f7827e3ac9f9"},
	{"androidx.lifecycle", "lifecycle-common", "2.0.0", "jar", googleMaven, "7bad7a188804adea6fa1f35d5ef99b705f20bd93ecadde484760ff86b535fefc"},
	{"androidx.arch.core", "core-common", "2.0.0", "jar", googleMaven, "4b80b337779b526e64b0ee0ca9e0df43b808344d145f8e9b1c42a134dac57ad8"},
}

func prepareAndroidWebViewSources(r *runner, dir string) ([]string, error) {
	names := []string{
		"WebViewServices.java", "AppSettings.java", "Browser.java", "ClipboardText.java",
		"Contacts.java", "DeviceInfo.java", "DeviceLocale.java", "JSON.java",
		"NetworkStatus.java", "ReminderReceiver.java", "Reminders.java", "ThermalStatus.java", "WebLinks.java",
	}
	sources := make([]string, 0, len(names))
	for _, name := range names {
		filesystem := renderandroid.Sources
		if name == "WebViewServices.java" {
			filesystem = hostandroid.Sources
		}
		dst := filepath.Join(dir, "webview", name)
		if err := r.do("copy Android WebView source "+name, func() error {
			content, err := filesystem.ReadFile(name)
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

func prepareAndroidWebViewLibraries(r *runner, dir string) ([]string, error) {
	root := filepath.Join(dir, "webview-libraries")
	if err := r.do("download and verify the pinned AndroidX WebView libraries", func() error {
		return fetchAndroidLibraries(r.ctx, root, webViewLibraries, r.out)
	}); err != nil {
		return nil, err
	}
	var jars []string
	for _, library := range webViewLibraries {
		file := filepath.Join(root, "verified", library.file())
		if !r.dryRun {
			var err error
			file, err = stageLibrary(r.ctx, root, root, library)
			if err != nil {
				return nil, err
			}
		}
		if library.ext == "jar" {
			jars = append(jars, file)
			continue
		}
		dst := filepath.Join(root, library.name)
		if r.dryRun {
			jars = append(jars, filepath.Join(dst, "classes.jar"))
			continue
		}
		_, unpacked, err := unpackLibraryAAR(file, dst)
		if err != nil {
			return nil, err
		}
		jars = append(jars, unpacked...)
	}
	return jars, nil
}

func compileAndroidWebViewResources(r *runner, sdk androidSDK, dir string) ([]string, error) {
	compiled := filepath.Join(dir, "webview-libraries", "core-res.zip")
	err := r.run("compile AndroidX Core resources", sdk.tool("aapt2"), "compile", "--dir", filepath.Join(dir, "webview-libraries", "core", "res"), "-o", compiled)
	return []string{"-R", compiled}, err
}
