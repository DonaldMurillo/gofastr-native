package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

const androidHelloCapabilities = androidConnectCapabilities

func TestAndroidUSBReceiverPermissionManifest(t *testing.T) {
	t.Parallel()
	a := nativeApp(t).forAndroid(34)
	permission := a.ID + ".GOFASTR_USB_PERMISSION"
	for _, config := range []struct {
		name, renderer string
		usb, want      bool
	}{
		{"native with USB", "native", true, true},
		{"native without USB", "native", false, false},
		{"WebView with USB", "webview", true, false},
	} {
		t.Run(config.name, func(t *testing.T) {
			a.Renderer = config.renderer
			a.Extensions = nil
			if config.usb {
				a.Extensions = []compiledExtension{{manifest: extension.Manifest{
					Name: "gofastr.usb/v1", Android: &extension.Android{Factory: "GofastrUSB"},
				}}}
			}
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, "Android manifest", manifest)
			declaration := `<permission android:name="` + permission + `" android:protectionLevel="signature" />`
			usage := `<uses-permission android:name="` + permission + `" />`
			if config.want {
				if bytes.Count(manifest, []byte(declaration)) != 1 || bytes.Count(manifest, []byte(usage)) != 1 {
					t.Fatalf("expected one signature permission declaration and usage for %s", permission)
				}
			} else if bytes.Contains(manifest, []byte(permission)) {
				t.Fatalf("unexpected USB callback permission %s", permission)
			}
		})
	}
}

func TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	a := nativeApp(t).forAndroid(sdk.api)
	a.Calendar = true
	a.Contacts = true
	a.AndroidDocumentScan = true
	a.AndroidBackgroundAudio = true
	a.PictureInPicture = true
	a.BluetoothLE = true
	a.AndroidNFC = true
	a.AndroidSteps = true
	a.OAuthRedirect, err = parseAndroidOAuthRedirect(testAndroidOAuthRedirect, a.URLScheme)
	if err != nil {
		t.Fatal(err)
	}
	a.AndroidPasskeysRPIDs, err = parseAndroidPasskeysRPIDs("example.com")
	if err != nil {
		t.Fatal(err)
	}
	directory, sources := androidHostSources(t, &a)
	for _, kind := range []string{"file", "component", "service"} {
		files, err := scaffoldFiles("example.android-"+kind+"/v1", kind, "adapter")
		if err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			if strings.HasSuffix(name, ".java") {
				path := filepath.Join(directory, "scaffold-"+kind, name)
				if err := writeSource(path, content); err != nil {
					t.Fatal(err)
				}
				sources = append(sources, path)
			}
		}
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", sdk.androidJar, "-d", filepath.Join(directory, "classes")}, sources...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("native Android SDK compile: %v\n%s", err, output)
	}
	for _, class := range []string{"AudioObserver", "AudioObserver$Api26", "AudioObserver$Api33", "AudioObserver$Api34", "BackgroundLocation", "BackgroundLocation$EventRelay", "BackgroundLocationService", "BackgroundLocationService$Api26", "BackgroundLocationService$Api29", "DeviceLocation", "DeviceLocation$Api28", "DeviceLocation$Api31", "DeviceLocale", "Geofences", "Geofences$Api28", "Geofences$Api31", "Geofences$Relay", "GeofenceReceiver", "CalendarEvents", "MotionSensors", "MotionEventRelay", "WindowBrightness", "BluetoothLE", "NfcReader", "BluetoothLEGatt", "AppSettings", "Contacts", "ThermalStatus", "ThermalStatus$Api29", "KeepAwake", "ReminderReceiver", "OAuthLogin", "OAuthCallbackActivity", "Passkeys", "Passkeys$Api34", "ScreenOrientation", "StatusBar", "StoreReview", "DocumentScan", "DocumentScanPdf", "MediaControls", "MediaControls$EventRelay", "MediaPlaybackService", "PhotoLibrary", "MediaPicker", "MediaPicker$Api33", "Tables", "Grids", "VideoPlayer", "VideoPlayer$Api26", "RichText", "RichText$Span", "FormControls", "SectionedLists", "SectionedLists$Api28", "DocumentBookmarks", "MultiImport", "PdfPreview", "PdfPreview$Coordinator", "PdfPrint", "StreamShare"} {
		if _, err := os.Stat(filepath.Join(directory, "classes", "dev", "gofastr", "nativeui", class+".class")); err != nil {
			t.Fatalf("%s.java was not compiled: %v", class, err)
		}
	}
	t.Log("SDK javac compiled the native Android renderer against generated Go bindings")
	entries, _ := renderandroid.Sources.ReadDir(".")
	for _, entry := range entries {
		want, _ := renderandroid.Sources.ReadFile(entry.Name())
		got, err := os.ReadFile(filepath.Join(directory, "renderer", entry.Name()))
		if err != nil || !bytes.Equal(want, got) {
			t.Fatalf("renderer source changed: %s %v", entry.Name(), err)
		}
	}
	bootstrap, _ := os.ReadFile(sources[0])
	if len(bootstrap) > 4096 || bytes.Contains(bootstrap, []byte("EditText")) || bytes.Contains(bootstrap, []byte("WebView")) {
		t.Fatal("native Android bootstrap contains rendering logic")
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "native Android manifest", manifest)
	for _, expected := range []string{"TransferProvider", "ReminderReceiver", "POST_NOTIFICATIONS", "OAuthCallbackActivity", `|locale|layoutDirection"`, "FOREGROUND_SERVICE_MEDIA_PLAYBACK", "dev.gofastr.nativeui.MediaPlaybackService", `android:supportsPictureInPicture="true"`, "android.permission.ACTIVITY_RECOGNITION", "android.hardware.sensor.stepcounter"} {
		if !bytes.Contains(manifest, []byte(expected)) {
			t.Errorf("manifest omits %s", expected)
		}
	}
}

func TestAndroidContactsPickerManifest(t *testing.T) {
	t.Parallel()
	for _, renderer := range []string{"native", "webview"} {
		t.Run(renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, renderer+" Android manifest", manifest)
			for _, permission := range []string{"READ_CONTACTS", "WRITE_CONTACTS", "GET_ACCOUNTS"} {
				if bytes.Contains(manifest, []byte(permission)) {
					t.Errorf("picker manifest declares %s", permission)
				}
			}
			for _, query := range []string{"vnd.android.cursor.dir/phone_v2", "android.provider.action.PICK_CONTACTS"} {
				if !bytes.Contains(manifest, []byte(query)) {
					t.Errorf("missing picker visibility query: %s", query)
				}
			}
			for _, query := range []string{"vnd.android.cursor.dir/email_v2", "vnd.android.cursor.dir/postal-address_v2"} {
				if bytes.Contains(manifest, []byte(query)) != (renderer == "native") {
					t.Errorf("unexpected visibility for %s", query)
				}
			}
		})
	}
}

// androidHostSources discovers a's extensions, writes its Android host and
// returns the Java sources javac needs: host, renderer, extensions, the
// go.Seq stand-ins and gobind's output for every bound package.
func androidHostSources(t *testing.T, a *app) (string, []string) {
	t.Helper()
	var err error
	a.Extensions, err = discoverPlatformExtensions(&runner{ctx: context.Background(), out: io.Discard}, a.PkgPath, "android")
	if err != nil {
		t.Fatal(err)
	}
	a.androidMapConfig, err = configureAndroidMaps(*a)
	if err != nil {
		t.Fatal(err)
	}
	directory := t.TempDir()
	sources, err := prepareAndroidHost(&runner{ctx: context.Background(), out: io.Discard}, *a, directory)
	if err != nil {
		t.Fatal(err)
	}
	// Only go.Seq/Universe need stand-ins. All Android APIs are checked against
	// the real SDK, and binding names/signatures against the pinned gobind.
	fixture, err := os.ReadFile(filepath.Join("testdata", "androidstubs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range strings.Split(strings.ReplaceAll(string(fixture), "\r\n", "\n"), "\n--- ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		if !strings.HasPrefix(name, "go/") {
			continue
		}
		path := filepath.Join(directory, filepath.FromSlash(name))
		if err := writeSource(path, []byte(body)); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, path)
	}
	bindings := gobindPackageOut(t, a.androidRuntimeBindPackages()...)
	java, err := listFiles(filepath.Join(bindings, "java"), ".java")
	if err != nil {
		t.Fatal(err)
	}
	return directory, append(sources, java...)
}

// The capture extension's camera, sensor and service Java compiles against
// the SDK and the bindings gomobile generates for its capturebind package,
// and the manifest declares its permissions and foreground service.
func TestCaptureExtensionCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	application, err := newApp("github.com/DonaldMurillo/gofastr-native/examples/capture/capturenative", "capturenative", "dev.gofastr.capturenative", "Capture", "")
	if err != nil {
		t.Fatal(err)
	}
	application.Renderer = "native"
	a := application.forAndroid(sdk.api)
	directory, sources := androidHostSources(t, &a)
	if got := a.androidBindPackages(); len(got) != 2 || got[1] != "github.com/DonaldMurillo/gofastr-native/extension/capture/capturebind" {
		t.Fatalf("bind packages = %v", got)
	}
	copied := false
	for _, source := range sources {
		copied = copied || filepath.Base(source) == "GofastrCaptureEngine.java"
	}
	if !copied {
		t.Fatal("capture extension sources were not copied into the host")
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", sdk.androidJar, "-d", filepath.Join(directory, "classes")}, sources...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("capture Android SDK compile: %v\n%s", err, output)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "capture Android manifest", manifest)
	for _, expected := range []string{
		`"android.permission.CAMERA"`, `"android.permission.ACCESS_FINE_LOCATION"`, `"android.permission.FOREGROUND_SERVICE_CAMERA"`,
		`android:name="dev.gofastr.nativeui.GofastrCaptureService"`, `android:foregroundServiceType="camera|location|microphone"`,
	} {
		if !bytes.Contains(manifest, []byte(expected)) {
			t.Errorf("manifest omits %s", expected)
		}
	}
	if n := bytes.Count(manifest, []byte(`"android.permission.CAMERA"`)); n != 1 {
		t.Errorf("manifest declares CAMERA %d times", n)
	}
}

func TestBarcodeExtensionCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	t.Parallel()
	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	application, err := newApp("github.com/DonaldMurillo/gofastr-native/examples/devicefeatures/featuresnative", "featuresnative", "dev.gofastr.featuresnative", "Device features", "")
	if err != nil {
		t.Fatal(err)
	}
	application.Renderer = "native"
	a := application.forAndroid(sdk.api)
	directory, sources := androidHostSources(t, &a)
	if got := a.androidBindPackages(); len(got) != 2 || got[1] != "github.com/DonaldMurillo/gofastr-native/extension/barcode/barcodebind" {
		t.Fatalf("bind packages = %v", got)
	}
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", sdk.androidJar, "-d", filepath.Join(directory, "classes")}, sources...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("barcode Android SDK compile: %v\n%s", err, output)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "barcode Android manifest", manifest)
	if got := bytes.Count(manifest, []byte(`<uses-permission android:name="android.permission.CAMERA" />`)); got != 1 {
		t.Errorf("manifest declares CAMERA %d times", got)
	}
	for _, expected := range []string{
		`<uses-feature android:name="android.hardware.camera" android:required="false" />`,
		`<uses-feature android:name="android.hardware.camera.autofocus" android:required="false" />`,
		`<intent><action android:name="android.media.action.IMAGE_CAPTURE" /></intent>`,
	} {
		if !bytes.Contains(manifest, []byte(expected)) {
			t.Errorf("manifest omits %s", expected)
		}
	}
}

// The WebView shell of an app that uses capture declares and grants the
// camera, location and microphone, and compiles against the SDK and the
// app's generated bindings.
func TestCaptureWebViewShellGrantsDeclaredFeatures(t *testing.T) {
	t.Parallel()
	const pkg = "github.com/DonaldMurillo/gofastr-native/examples/capture/capturewebview"
	application, err := newApp(pkg, "capturewebview", "dev.gofastr.capturewebview", "Capture", "")
	if err != nil {
		t.Fatal(err)
	}
	application.Renderer = "webview"
	application.MicrophoneUsage = "Record sound with your video."
	a := application.forAndroid(34)
	a.WebViewFeatures, err = discoverWebViewFeatures(&runner{ctx: context.Background(), out: io.Discard}, pkg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(a.WebViewFeatures, ",") != "camera,geolocation" {
		t.Fatalf("WebView features = %v", a.WebViewFeatures)
	}
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, "capture WebView manifest", manifest)
	for _, expected := range []string{`"android.permission.CAMERA"`, `"android.permission.ACCESS_FINE_LOCATION"`, `"android.permission.ACCESS_COARSE_LOCATION"`, `"android.permission.RECORD_AUDIO"`} {
		if !bytes.Contains(manifest, []byte(expected)) {
			t.Errorf("manifest omits %s", expected)
		}
	}
	if bytes.Contains(manifest, []byte("FOREGROUND_SERVICE")) || bytes.Contains(manifest, []byte("GofastrCaptureService")) {
		t.Error("the WebView shell declares the native adapter's service")
	}
	activity, err := render("templates/android/MainActivity.java.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"onPermissionRequest", "RESOURCE_VIDEO_CAPTURE", "RESOURCE_AUDIO_CAPTURE", "onGeolocationPermissionsShowPrompt", "setMediaPlaybackRequiresUserGesture(false)"} {
		if !bytes.Contains(activity, []byte(expected)) {
			t.Errorf("WebView shell omits %s", expected)
		}
	}

	// Without features or a microphone purpose, the shell grants nothing.
	plain := a
	plain.WebViewFeatures, plain.MicrophoneUsage = nil, ""
	if activity, _ := render("templates/android/MainActivity.java.tmpl", plain); bytes.Contains(activity, []byte("PermissionRequest")) {
		t.Error("a shell without features handles permission requests")
	}
	if manifest, _ := render("templates/android/AndroidManifest.xml.tmpl", plain); bytes.Contains(manifest, []byte("CAMERA")) || bytes.Contains(manifest, []byte("RECORD_AUDIO")) {
		t.Error("a shell without features declares device permissions")
	}
	for _, expected := range []string{
		`"android.permission.POST_NOTIFICATIONS"`, `"android.permission.RECEIVE_BOOT_COMPLETED"`,
		`android:name="dev.gofastr.nativeui.ReminderReceiver" android:exported="false"`,
		`"android.intent.action.BOOT_COMPLETED"`, `"android.intent.action.MY_PACKAGE_REPLACED"`,
	} {
		if bytes.Count(manifest, []byte(expected)) != 1 {
			t.Errorf("WebView manifest should include %s once", expected)
		}
	}
	for _, absent := range []string{"SCHEDULE_EXACT_ALARM", "USE_EXACT_ALARM", "TransferProvider", "BackgroundService"} {
		if bytes.Contains(manifest, []byte(absent)) {
			t.Errorf("WebView manifest includes %s", absent)
		}
	}

	sdk, err := findAndroidSDK(false)
	if err != nil {
		t.Skipf("Android SDK/JDK unavailable: %v", err)
	}
	directory := t.TempDir()
	r := &runner{ctx: context.Background(), out: io.Discard}
	sources, err := prepareAndroidHost(r, a, directory)
	if err != nil {
		t.Fatal(err)
	}
	libraries, err := prepareAndroidWebViewLibraries(r, directory)
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "androidstubs.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range strings.Split(strings.ReplaceAll(string(fixture), "\r\n", "\n"), "\n--- ")[1:] {
		name, body, _ := strings.Cut(chunk, "\n")
		if !strings.HasPrefix(name, "go/") {
			continue
		}
		stub := filepath.Join(directory, filepath.FromSlash(name))
		if err := writeSource(stub, []byte(body)); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, stub)
	}
	java, err := listFiles(filepath.Join(gobindPackageOut(t, pkg), "java"), ".java")
	if err != nil {
		t.Fatal(err)
	}
	classpath := strings.Join(append([]string{sdk.androidJar}, libraries...), string(os.PathListSeparator))
	args := append([]string{"--release", "11", "-encoding", "UTF-8", "-classpath", classpath, "-d", filepath.Join(directory, "classes")}, append(sources, java...)...)
	if output, err := exec.Command(sdk.javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("WebView shell SDK compile: %v\n%s", err, output)
	}
}

func TestNativeAndroidDryRunAndPermissionPackaging(t *testing.T) {
	t.Parallel()
	var stdout, stderr bytes.Buffer
	directory := filepath.Join(t.TempDir(), "unwritten")
	args := []string{"build", "--platform", "android-emu", "--renderer", "native", "--pkg", "../../examples/notes/notesnative", "--url-scheme", "notes-test", "--microphone-usage", "Record private audio.", "--out", directory, "--dry-run"}
	if code := run(context.Background(), args, &stdout, &stderr); code != 0 {
		t.Fatalf("%d %s", code, &stderr)
	}
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("dry run wrote output")
	}
	if !strings.Contains(stdout.String(), "GofastrActivity.java") || !strings.Contains(stdout.String(), "Android SQLite") {
		t.Fatal("native Android plan omits renderer or SQLite compatibility")
	}
	a := nativeApp(t).forAndroid(36)
	a.MicrophoneUsage = "Record audio."
	a.URLScheme = "notes-test"
	manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"android.permission.RECORD_AUDIO", `android:scheme="notes-test"`} {
		if !bytes.Contains(manifest, []byte(expected)) {
			t.Errorf("manifest omits %s", expected)
		}
	}
	a.MicrophoneUsage = ""
	a.URLScheme = ""
	manifest, _ = render("templates/android/AndroidManifest.xml.tmpl", a)
	if bytes.Contains(manifest, []byte("RECORD_AUDIO")) || bytes.Contains(manifest, []byte("BROWSABLE")) {
		t.Fatal("optional permission/link registration was not removed")
	}
}

func TestAndroidSpeechServiceVisibility(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, renderer, mic string
	}{
		{"native with microphone", "native", "Transcribe speech."},
		{"native without microphone", "native", ""},
		{"WebView with microphone", "webview", "Record audio."},
		{"WebView without microphone", "webview", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := nativeApp(t).forAndroid(36)
			a.Renderer, a.MicrophoneUsage = tc.renderer, tc.mic
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			for action, wanted := range map[string]bool{
				"android.intent.action.TTS_SERVICE": tc.renderer == "native",
				"android.speech.RecognitionService": tc.renderer == "native",
				"android.permission.RECORD_AUDIO":   tc.mic != "",
			} {
				if bytes.Contains(manifest, []byte(action)) != wanted {
					t.Errorf("expected %s visibility: %t", action, wanted)
				}
			}
		})
	}
}

func TestDefaultAndroidAVDPrefersPhoneToTV(t *testing.T) {
	t.Parallel()
	if got := preferredAndroidAVD([]string{"Homi_TV_API34", "Pixel_5_API_34"}); got != "Pixel_5_API_34" {
		t.Fatalf("phone APK would boot incompatible TV image: %s", got)
	}
	if got := preferredAndroidAVD([]string{"custom_avd"}); got != "custom_avd" {
		t.Fatal(got)
	}
}

// The WebView shell must hand notification permission results and onStop to
// WebViewServices, with or without the page's own device features. The SDK
// compile test skips without an Android SDK, so check the rendered source.
func TestWebViewShellRoutesReminderLifecycle(t *testing.T) {
	t.Parallel()
	plain := notesApp(t).forAndroid(34)
	plain.Renderer = "webview"
	featured := plain
	featured.WebViewFeatures = []string{"camera", "geolocation"}
	featured.MicrophoneUsage = "Record sound with your video."
	for name, a := range map[string]app{"plain": plain, "featured": featured} {
		data, err := render("templates/android/MainActivity.java.tmpl", a)
		if err != nil {
			t.Fatal(err)
		}
		source := string(data)
		method := func(signature string) string {
			t.Helper()
			if strings.Count(source, signature) != 1 {
				t.Fatalf("%s: want one %q", name, signature)
			}
			_, tail, _ := strings.Cut(source, signature)
			depth := 0
			for i, r := range tail {
				switch r {
				case '{':
					depth++
				case '}':
					depth--
					if depth == 0 {
						return tail[:i]
					}
				}
			}
			t.Fatalf("%s: unbalanced %q", name, signature)
			return ""
		}
		permissions := method("public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] results)")
		route := "if (services != null && services.permissionResult(requestCode, permissions, results)) return;"
		at := strings.Index(permissions, route)
		if at < 0 {
			t.Errorf("%s: onRequestPermissionsResult does not route results to WebViewServices:\n%s", name, permissions)
		} else if media := strings.Index(permissions, "MEDIA_PERMISSIONS"); media >= 0 && media < at {
			t.Errorf("%s: page permission handling runs before WebViewServices", name)
		}
		if stop := method("protected void onStop()"); !strings.Contains(stop, "if (services != null) services.stop();") {
			t.Errorf("%s: onStop does not stop WebViewServices:\n%s", name, stop)
		}
		if focus := method("public void onWindowFocusChanged(boolean hasFocus)"); !strings.Contains(focus, "if (services != null) services.windowFocusChanged(hasFocus);") {
			t.Errorf("%s: onWindowFocusChanged does not notify WebViewServices:\n%s", name, focus)
		}
	}
}
