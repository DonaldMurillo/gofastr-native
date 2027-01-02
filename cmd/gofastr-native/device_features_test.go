package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/androidcfg"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/inspectcmd"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

func assertInvalidUsageFlag(t *testing.T, flagName string) {
	t.Helper()
	for _, purpose := range []string{strings.Repeat("x", 513), "bad\x00purpose", "bad\npurpose", string([]byte{0xff})} {
		if stdout, _ := assertCLI(t, 2, flagName, "build", "--platform", "ios-sim", "--pkg", "./examples/notes/notesnative", flagName, purpose, "--dry-run"); stdout != "" {
			t.Fatalf("invalid %s produced stdout: %s", flagName, stdout)
		}
	}
}

func TestSignInWithAppleRequiresNativeIOSAndProvisionedEntitlement(t *testing.T) {
	a := nativeApp(t)
	a.SignInWithApple = true
	if err := validateDeviceFeatures(a, "ios-sim"); err != nil || validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatalf("validate failed: %v", err)
	}
	assertContainsAll(t, "Info.plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), "<key>GofastrSignInWithApple</key><true/>")
	signed, f := provision.EntitlementSet{provision.EntSignInWithApple: []string{"Default"}}, newFakeProfile(a.ID)
	if signed.AllowedBy(parsedFake(t, f)) == nil {
		t.Fatal("profile without Sign in with Apple granted entitlement")
	}
	f.appleSignIn = []string{"Default"}
	must(t, signed.AllowedBy(parsedFake(t, f)))
}

func TestDeviceFeaturesAreOptInAndValidatePlatformConfiguration(t *testing.T) {
	a := nativeApp(t)
	a.NetworkStatus = true
	if err := validateDeviceFeatures(a, "android-emu"); err != nil || validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatalf("network validation: %v", err)
	}
	assertContainsAll(t, "network manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "ACCESS_NETWORK_STATE")
	assertContainsAll(t, "network bootstrap", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), "networkStatusEnabled() { return true; }")
	a.Renderer = "webview"
	must(t, validateDeviceFeatures(a, "android-emu"))
	if bytes.Count(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a), []byte("ACCESS_NETWORK_STATE")) != 1 {
		t.Fatal("WebView network permission missing or duplicated")
	}
	a.NetworkStatus = false
	assertNotContainsAny(t, "webview opt-out", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), "ACCESS_NETWORK_STATE")
	a.Renderer = "native"
	must(t, validateDeviceFeatures(a, "android-emu"))
	a.Widgets = true
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("widget without scheme accepted")
	}
	a.URLScheme = "feature-test"
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("iOS widget without group accepted")
	}
	a.AppGroup, a.ReceiveShares, a.SecureStorage = "group.dev.gofastr.test", true, true
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("iOS biometrics without purpose accepted")
	}
	a.BiometricUsage = "Authenticate to read the demo secret."
	must(t, validateDeviceFeatures(a, "ios-sim"))
	for _, name := range []string{"templates/android/AndroidManifest.xml.tmpl", "templates/android/widget.xml.tmpl", "templates/ios/Info.plist.tmpl", "templates/ios/ShareExtension.plist.tmpl", "templates/ios/WidgetExtension.plist.tmpl", "templates/ios/DeviceFeatures.entitlements.tmpl"} {
		wellFormed(t, name, renderAndroidTemplate(t, name, a))
	}
	const receiveShareAction = `android:name="android.intent.action.SEND"`
	assertContainsAll(t, "manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)), receiveShareAction, "USE_BIOMETRIC", "HomeWidget", "@xml/gofastr_widget")
	plain := nativeApp(t)
	assertNotContainsAny(t, "plain manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", plain)), "ACCESS_NETWORK_STATE", receiveShareAction, "USE_BIOMETRIC", "HomeWidget")
	a.BackgroundRefresh = true
	if validateDeviceFeatures(a, "go") == nil || validateDeviceFeatures(a, "ios-device") != nil {
		t.Fatal("background refresh validation mismatch")
	}
	plist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
	wellFormed(t, "Info.plist", plist)
	assertContainsAll(t, "bg plist", string(plist), "<key>GofastrBackgroundRefresh</key><string>"+a.ID+".refresh</string>", "BGTaskSchedulerPermittedIdentifiers", "<string>fetch</string>")
	assertContainsAll(t, "bg host", string(renderAndroidTemplate(t, "templates/ios/NativeApp.swift.tmpl", a)), "GofastrBackgroundRefresh.register(ready: renderer.afterStart", a.Prefix+"CancelBackgroundRefresh()")
	assertNotContainsAny(t, "plain plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", plain)), "UIBackgroundModes")
	assertNotContainsAny(t, "plain host", string(renderAndroidTemplate(t, "templates/ios/NativeApp.swift.tmpl", plain)), "BackgroundRefresh", "GofastrNamedBackgroundJobs")
	iosJobs, err := parseIOSBackgroundJobs(a.ID, "sync, upload")
	must(t, err)
	a.IOSBackgroundJobs = iosJobs
	if validateDeviceFeatures(a, "go") == nil || validateDeviceFeatures(a, "android-emu") == nil || validateDeviceFeatures(a, "ios-sim") != nil || validateDeviceFeatures(a, "ios-device") != nil {
		t.Fatal("iOS background jobs validation mismatch")
	}
	for _, refresh := range []bool{false, true} {
		a.BackgroundRefresh = refresh
		plist = renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
		wellFormed(t, "ios jobs Info.plist", plist)
		assertContainsAll(t, "ios jobs plist", string(plist),
			"<key>GofastrBackgroundJobs</key>",
			"<key>sync</key><string>"+a.ID+".job.sync</string>",
			"<key>upload</key><string>"+a.ID+".job.upload</string>",
			"<string>"+a.ID+".job.sync</string>",
			"<string>"+a.ID+".job.upload</string>",
			"<string>fetch</string>",
			"<string>processing</string>",
		)
		if bytes.Count(plist, []byte("<key>BGTaskSchedulerPermittedIdentifiers</key>")) != 1 || bytes.Count(plist, []byte("<key>UIBackgroundModes</key>")) != 1 {
			t.Fatalf("duplicate BGTaskScheduler or UIBackgroundModes keys (refresh=%t)", refresh)
		}
		if bytes.Contains(plist, []byte("<string>"+a.ID+".refresh</string>")) != refresh {
			t.Fatalf("refresh identifier presence mismatch (refresh=%t)", refresh)
		}
	}
	jobsSwift := string(renderAndroidTemplate(t, "templates/ios/NativeApp.swift.tmpl", a))
	assertContainsAll(t, "ios jobs host", jobsSwift, "GofastrNamedBackgroundJobs.register(ready: renderer.afterStart", a.Prefix+"PrepareBackgroundJob(name, timeoutMillis, &error)", "JobsProgressSinkProtocol")
	if !slices.Contains(a.iosBindPackages(), "github.com/DonaldMurillo/gofastr-native/device/jobs") {
		t.Fatalf("iosBindPackages missing device/jobs: %v", a.iosBindPackages())
	}
	if _, err := parseIOSBackgroundJobs(a.ID, "sync,sync"); err == nil {
		t.Fatal("duplicate iOS background job name accepted")
	}
	if _, err := parseIOSBackgroundJobs(a.ID, "BadName"); err == nil {
		t.Fatal("invalid iOS background job name accepted")
	}
	a.BackgroundRefresh, a.IOSBackgroundJobs, a.Renderer = false, nil, "webview"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("native flags accepted by WebView")
	}
}

func TestPushOptIn(t *testing.T) {
	a := nativeApp(t)
	for _, name := range []string{"templates/ios/Info.plist.tmpl", "templates/ios/DeviceFeatures.entitlements.tmpl"} {
		assertNotContainsAny(t, name, string(renderAndroidTemplate(t, name, a)), "GofastrPush", "aps-environment")
		a.Push = true
		c := renderAndroidTemplate(t, name, a)
		wellFormed(t, name, c)
		if !bytes.Contains(c, []byte("GofastrPush")) && !bytes.Contains(c, []byte("<key>aps-environment</key><string>development</string>")) {
			t.Fatalf("missing push opt-in in %s", name)
		}
		a.Push = false
	}
	for _, enabled := range []bool{false, true} {
		a.Push = enabled
		swift := renderAndroidTemplate(t, "templates/ios/NativeApp.swift.tmpl", a)
		for _, hook := range []string{"didRegisterForRemoteNotificationsWithDeviceToken", "didFailToRegisterForRemoteNotificationsWithError", "GofastrPush.handleSceneNotificationResponse(response)"} {
			if bytes.Contains(swift, []byte(hook)) != enabled {
				t.Fatalf("push=%t hook %s mismatch", enabled, hook)
			}
		}
		assertContainsAll(t, "local notification hooks", string(swift), "GofastrPush.prepare()", "options.notificationResponse", "GofastrNotifications.handleSceneNotificationResponse(response)")
	}
	a.Push = true
	var plan bytes.Buffer
	if _, err := buildIOS(&runner{ctx: context.Background(), dryRun: true, out: &plan}, a, filepath.Join(t.TempDir(), "push")); err != nil || !strings.Contains(plan.String(), "__TEXT -Xlinker __entitlements") {
		t.Fatalf("sim APNs entitlements: %v", err)
	}
	if validateDeviceFeatures(a, "ios-sim") != nil || validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("push platform validation mismatch")
	}
	a.Renderer = "webview"
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("native push accepted on WebView")
	}
	for _, env := range []string{"development", "production"} {
		must(t, (provision.EntitlementSet{"aps-environment": env}).AllowedBy(provision.ProvisioningProfile{APSEnvironment: env}))
	}
	if (provision.EntitlementSet{"aps-environment": "development"}).AllowedBy(provision.ProvisioningProfile{}) == nil {
		t.Fatal("ungranted APNs entitlement accepted")
	}
}

func TestIOSFeatureExtensionPlanKeepsExecutablesAndKeychainSeparate(t *testing.T) {
	a := nativeApp(t)
	a.ReceiveShares, a.Widgets, a.SecureStorage, a.AppGroup, a.URLScheme = true, true, true, "group.dev.gofastr.features", "feature-test"
	var plan bytes.Buffer
	dir := filepath.Join(t.TempDir(), "unwritten")
	must(t, buildIOSFeatureExtensions(&runner{ctx: context.Background(), dryRun: true, out: &plan}, a, dir, filepath.Join(dir, "Features.app"), "<sdk>", "arm64-apple-ios16.0-simulator"))
	assertContainsAll(t, "extension plan", plan.String(), "-application-extension", "-Xlinker -e -Xlinker _NSExtensionMain", "GofastrShareViewController.swift", "GofastrWidgetExtension.swift", "PlugIns", "--entitlements")
	assertNotContainsAny(t, "extension plan", plan.String(), "-framework Notesnative")
	assertNotExists(t, dir)
	assertContainsAll(t, "host entitlements", string(renderAndroidTemplate(t, "templates/ios/DeviceFeatures.entitlements.tmpl", a)), "keychain-access-groups")
	a.SecureStorage = false
	assertNotContainsAny(t, "extension entitlements", string(renderAndroidTemplate(t, "templates/ios/DeviceFeatures.entitlements.tmpl", a)), "keychain-access-groups", "application-identifier")
}

func TestIOSSimulatorHostEntitlementsAreLinkedNotSigned(t *testing.T) {
	const linked = "__TEXT -Xlinker __entitlements"
	for _, tc := range []struct {
		name string
		set  func(*app)
		want bool
	}{
		{"none", func(*app) {}, false},
		{"secure storage", func(a *app) { a.SecureStorage = true }, true},
		{"app group", func(a *app) { a.AppGroup = "group.dev.gofastr.features" }, true},
		{"push", func(a *app) { a.Push = true }, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := nativeApp(t)
			tc.set(&a)
			var out bytes.Buffer
			mustVal(buildIOS(&runner{ctx: context.Background(), dryRun: true, out: &out}, a, filepath.Join(t.TempDir(), "sim")))(t)
			if strings.Contains(out.String(), linked) != tc.want {
				t.Errorf("linked entitlements mismatch")
			}
			signed := false
			for line := range strings.SplitSeq(out.String(), "\n") {
				if strings.Contains(line, "$ codesign ") {
					signed = true
					if strings.Contains(line, "--entitlements") {
						t.Errorf("ad hoc signature claims entitlements: %s", line)
					}
				}
			}
			if !signed {
				t.Error("plan never signs bundle")
			}
		})
	}
}

func TestAndroidWidgetResourcesCompileAndLink(t *testing.T) {
	sdk, _ := findAndroidSDK(true)
	if _, err := os.Stat(sdk.tool("aapt2")); err != nil || sdk.api < 33 {
		t.Skip("requires aapt2 and Android API 33+")
	}
	a := nativeApp(t).forAndroid(sdk.api)
	a.Widgets, a.ReceiveShares, a.SecureStorage, a.URLScheme, a.BiometricUsage = true, true, true, "feature-test", "Read a demo secret."
	dir, r := t.TempDir(), &runner{ctx: context.Background(), out: io.Discard}
	a.Icon = launcherFixture(t)
	resources, manifest := mustVal(prepareAndroidFeatureResources(r, sdk, a, dir))(t), filepath.Join(dir, "AndroidManifest.xml")
	must(t, writeRendered("templates/android/AndroidManifest.xml.tmpl", manifest, a))
	for _, proto := range []bool{false, true} {
		output := filepath.Join(dir, "features.apk")
		must(t, r.run("link feature resources", sdk.tool("aapt2"), aapt2LinkArgs(sdk, a, manifest, output, resources, proto)...))
	}
}

func TestIOSDeviceFeatureExtensionsCompileAgainstSimulatorSDK(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("iOS extension compilation requires macOS and Xcode")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("Xcode toolchain unavailable")
	}
	a := nativeApp(t)
	a.ReceiveShares, a.Widgets, a.AppGroup, a.URLScheme = true, true, "group.dev.gofastr.featuretest", "feature-test"
	var out bytes.Buffer
	t.Cleanup(func() { t.Log(out.String()) })
	r := &runner{ctx: context.Background(), out: &out}
	sdk, err := r.output("find simulator SDK", "", "xcrun", "--sdk", "iphonesimulator", "--show-sdk-path")
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "ios", controlSource), "not valid swift")
	must(t, buildIOSFeatureExtensions(r, a, dir, filepath.Join(dir, "FeatureTest.app"), sdk, simArch()+"-apple-ios16.0-simulator"))
	for _, name := range []string{"Share", "Widget"} {
		bundle := filepath.Join(dir, "FeatureTest.app", "PlugIns", name+".appex")
		if info := mustVal(os.Stat(filepath.Join(bundle, name)))(t); info.Size() == 0 {
			t.Fatalf("empty %s extension", name)
		}
		must(t, r.run("verify extension signature", "codesign", "--verify", "--strict", bundle))
	}
	widgetMeta := mustReadStr(t, filepath.Join(dir, "FeatureTest.app", "PlugIns", "Widget.appex", "Metadata.appintents", "extract.actionsdata"))
	assertContainsAll(t, "widget intent metadata", widgetMeta, "GofastrSelectWidgetKindIntent", "GofastrWidgetSlotEntity")

	t.Run("Controls", func(t *testing.T) {
		ctrlManifest := appintents.Manifest{
			Shortcuts: appintents.Shortcuts{{ID: "open-home", Title: "Open Home", Phrases: []string{"Open home in {app}"}, TargetRoute: "/home"}},
			Controls: []appintents.Control{
				{ID: "home-btn", Kind: appintents.ControlButton, Title: "Home", SystemImage: "house", IntentID: "open-home"},
				{ID: "focus-toggle", Kind: appintents.ControlToggle, Title: "Focus", ValueLabel: "Focusing", SystemImage: "moon", StateKey: "focus_mode"},
			},
		}
		ctrlSwift, hasControls, err := renderIOSControlWidgets(mustVal(json.Marshal(ctrlManifest))(t))
		if err != nil || !hasControls {
			t.Fatalf("renderIOSControlWidgets: has=%v err=%v", hasControls, err)
		}
		ctrlDir := t.TempDir()
		mustWrite(t, filepath.Join(ctrlDir, "ios", controlSource), string(ctrlSwift))
		ctrlApp := nativeApp(t)
		ctrlApp.IOSControls, ctrlApp.URLScheme = true, "feature-ctrl"
		must(t, buildIOSFeatureExtensions(r, ctrlApp, ctrlDir, filepath.Join(ctrlDir, "ControlTest.app"), sdk, simArch()+"-apple-ios16.0-simulator"))
		bundle := filepath.Join(ctrlDir, "ControlTest.app", "PlugIns", "Widget.appex")
		must(t, r.run("verify controls extension signature", "codesign", "--verify", "--strict", bundle))
		ctrlMeta := mustReadStr(t, filepath.Join(bundle, "Metadata.appintents", "extract.actionsdata"))
		assertContainsAll(t, "controls intent metadata", ctrlMeta,
			"GofastrSelectWidgetKindIntent", "GofastrControlOpenIntent_home_hbtn", "GofastrControlToggleIntent_focus_htoggle")
	})
}

func TestLiveActivitiesFlagsAndExtensionBuild(t *testing.T) {
	a := nativeApp(t)
	a.LiveActivities = true
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("expected --live-activities without --url-scheme to fail")
	}
	a.URLScheme = "tally"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("expected --live-activities on Android to fail")
	}
	must(t, validateDeviceFeatures(a, "ios-sim"))
	plist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
	wellFormed(t, "live-activities Info.plist", plist)
	assertContainsAll(t, "live-activities Info.plist", string(plist),
		"<key>NSSupportsLiveActivities</key><true/>",
		"<key>GofastrLiveActivities</key><true/>",
		"<key>GofastrLiveActivityScheme</key><string>tally</string>",
	)
	var plan bytes.Buffer
	must(t, buildIOSFeatureExtensions(&runner{ctx: context.Background(), dryRun: true, out: &plan}, a, t.TempDir(), filepath.Join(t.TempDir(), "App.app"), "/SDK", "arm64-apple-ios16.0-simulator"))
	assertContainsAll(t, "live-activity extension plan", plan.String(),
		"GofastrWidgetExtension.swift", "GofastrLiveActivities.swift", "-Xlinker -weak_framework -Xlinker ActivityKit", "-Xlinker -e -Xlinker _NSExtensionMain", "Widget.appex",
	)
	widgetPlist := renderAndroidTemplate(t, "templates/ios/WidgetExtension.plist.tmpl", a)
	wellFormed(t, "widget extension Info.plist", widgetPlist)
	assertContainsAll(t, "widget extension Info.plist", string(widgetPlist),
		"<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>",
		"<key>UIDeviceFamily</key><array><integer>1</integer><integer>2</integer></array>",
		"<key>GofastrLiveActivityScheme</key><string>tally</string>",
	)
}

func TestURLSchemePackagingIsOptIn(t *testing.T) {
	a := nativeApp(t)
	for _, scheme := range []string{"", "notes-demo", "dev.gofastr.notes"} {
		a.URLScheme = scheme
		plist, swift := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a), renderAndroidTemplate(t, "templates/ios/App.swift.tmpl", a)
		wellFormed(t, "deep-link Info.plist", plist)
		assertContainsAll(t, "lifecycle", string(swift), "sceneDidEnterBackground", "renderer.checkpoint()")
		if bytes.Contains(plist, []byte("CFBundleURLTypes")) != (scheme != "") || bytes.Contains(swift, []byte("renderer.openURL(url)")) != (scheme != "") {
			t.Fatalf("deep-link registration not opt-in for %q", scheme)
		}
		if scheme != "" {
			assertContainsAll(t, "deep-link swift", string(swift), "options.urlContexts", "openURLContexts", `guard url.scheme == "`+scheme+`"`, "renderer.openURL(url)")
			if !bytes.Contains(plist, []byte("<string>"+scheme+"</string>")) || bytes.Count(swift, []byte("\n")) > 85 {
				t.Fatal("deep-link scheme missing or bootstrap too large")
			}
		}
	}
}

func TestAndroidAppLinkPackaging(t *testing.T) {
	a := nativeApp(t).forAndroid(36)
	a.URLScheme = "notes-demo"
	hosts := []string{"links.example.org", "xn--bcher-kva.example"}
	for _, enabled := range []bool{false, true} {
		if enabled {
			a.AppLinkHosts = hosts
		}
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		var parsed struct {
			Filters []struct {
				Verify bool `xml:"autoVerify,attr"`
				Action struct {
					Name string `xml:"name,attr"`
				} `xml:"action"`
				Categories []struct {
					Name string `xml:"name,attr"`
				} `xml:"category"`
				Data []struct {
					Host   string `xml:"host,attr"`
					Scheme string `xml:"scheme,attr"`
				} `xml:"data"`
			} `xml:"application>activity>intent-filter"`
		}
		must(t, xml.Unmarshal(manifest, &parsed))
		var registered []string
		for _, f := range parsed.Filters {
			if !f.Verify {
				continue
			}
			if f.Action.Name != "android.intent.action.VIEW" || len(f.Categories) != 2 ||
				f.Categories[0].Name != "android.intent.category.DEFAULT" || f.Categories[1].Name != "android.intent.category.BROWSABLE" ||
				len(f.Data) != 3 || f.Data[0].Scheme != "https" || f.Data[1].Scheme != "http" || f.Data[2].Host == "" {
				t.Fatalf("wrong App Link filter: %+v", f)
			}
			registered = append(registered, f.Data[2].Host)
		}
		if !slices.Equal(registered, a.AppLinkHosts) || !bytes.Contains(manifest, []byte(`android:scheme="notes-demo"`)) {
			t.Fatalf("hosts=%v want=%v", registered, a.AppLinkHosts)
		}
		if bytes.Contains(renderAndroidTemplate(t, "templates/android/MainActivity.java.tmpl", a), []byte(`Arrays.asList("links.example.org", "xn--bcher-kva.example")`)) != enabled {
			t.Fatalf("host allowlist mismatch")
		}
	}
}

func TestAppLinkHostValidation(t *testing.T) {
	if hosts, err := androidcfg.ParseAppLinkHosts("links.example.org, xn--bcher-kva.example,links.example.org"); err != nil || !slices.Equal(hosts, []string{"links.example.org", "xn--bcher-kva.example"}) {
		t.Fatalf("hosts = %v, %v", hosts, err)
	}
	for _, invalid := range []string{"HTTPS://example.org", "EXAMPLE.org", "*.example.org", "example.org.", "example.org:443",
		"example.org/path", "example..org", "bad-.org", "user@example.org", `"injected.org`, "localhost", "127.0.0.1", "example.1org",
		"example.org,", strings.Repeat("a", 64) + ".org"} {
		if _, err := androidcfg.ParseAppLinkHosts(invalid); err == nil {
			t.Errorf("accepted invalid host %q", invalid)
		}
	}
	for _, flags := range [][]string{
		{"--platform", "ios-sim", "--renderer", "webview", "--app-link-hosts", "example.org"},
		{"--platform", "ios-sim", "--renderer", "native", "--app-link-hosts", "*.example.org"},
		{"--platform", "android", "--renderer", "webview", "--app-link-hosts", "example.org"},
		{"--platform", "android", "--renderer", "native", "--app-link-hosts", "*.example.org"},
	} {
		if stdout, _ := assertCLI(t, 2, "--app-link-hosts", append([]string{"build", "--pkg", "./unused", "--dry-run"}, flags...)...); stdout != "" {
			t.Fatalf("invalid hosts produced stdout: %s", stdout)
		}
	}
}

func TestIOSUniversalLinkPackaging(t *testing.T) {
	a := nativeApp(t)
	a.URLScheme = "notes-demo"
	for _, hosts := range [][]string{nil, {"links.example.org", "xn--bcher-kva.example"}} {
		a.AppLinkHosts = hosts
		ent := mustVal(provision.ParseEntitlements(renderAndroidTemplate(t, "templates/ios/DeviceFeatures.entitlements.tmpl", a)))(t)
		var want []string
		for _, h := range hosts {
			want = append(want, "applinks:"+h)
		}
		got, present := ent[provision.EntAssociatedDomains]
		if domains, _ := got.([]string); !slices.Equal(domains, want) || present != (len(hosts) != 0) {
			t.Fatalf("associated domains = %v, want %v", got, want)
		}
		swift := renderAndroidTemplate(t, "templates/ios/App.swift.tmpl", a)
		for _, tok := range []string{`appLinkHosts = ["links.example.org", "xn--bcher-kva.example"]`, "options.userActivities.forEach { renderer.openUniversalLink($0, allowedHosts: appLinkHosts) }", "continue userActivity: NSUserActivity", "renderer.openUniversalLink(userActivity, allowedHosts: appLinkHosts)"} {
			if bytes.Contains(swift, []byte(tok)) != (len(hosts) != 0) {
				t.Errorf("Universal Link token %q mismatch for %v", tok, hosts)
			}
		}
		assertContainsAll(t, "custom scheme", string(swift), "renderer.openURL(url)")
	}
}

func TestURLSchemeCLIValidation(t *testing.T) {
	for _, scheme := range []string{"https", "file", "javascript", "gofastr", "BadScheme", "notes://", "notes_demo", "a\x00b", strings.Repeat("n", 65)} {
		if stdout, _ := assertCLI(t, 2, "--url-scheme", "build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "./examples/notes/notesnative", "--url-scheme", scheme, "--dry-run"); stdout != "" {
			t.Fatalf("unsafe scheme %q stdout: %s", scheme, stdout)
		}
	}
	assertCLI(t, 2, "--renderer native", "build", "--platform", "ios-sim", "--pkg", "./examples/notes/notesmobile", "--url-scheme", "notes-demo", "--dry-run")
}

func TestInspectRecognizesOpenURLCapability(t *testing.T) {
	if !slices.Contains(inspectcmd.InspectCapabilities, "open-url/v1") {
		t.Fatal("inspect drops open-url capability")
	}
	for _, p := range inspectcmd.InspectProfiles() {
		want := ""
		if slices.Contains([]string{"android", "android-webview", "uikit", "appkit", "win32", "gtk", "windows-gpu", "macos-gpu"}, p.Name) {
			want = "available"
		}
		if p.Caps["open-url/v1"] != want {
			t.Fatalf("%s open-url/v1 = %q, want %q", p.Name, p.Caps["open-url/v1"], want)
		}
	}
}

func TestIOSSceneLifecycle(t *testing.T) {
	for _, renderer := range []string{"native", ""} {
		a := nativeApp(t)
		a.Renderer = renderer
		var swift []byte
		if renderer == "" {
			swift = mustVal(templates.ReadFile("templates/ios/App.swift.tmpl"))(t)
		} else {
			swift = renderAndroidTemplate(t, "templates/ios/App.swift.tmpl", a)
		}
		winExpr := "UIWindow(windowScene: scene)"
		if renderer == "native" {
			winExpr = "renderer.makeWindow(scene: scene)"
			launch, start, scene := bytes.Index(swift, []byte("didFinishLaunchingWithOptions")), bytes.Index(swift, []byte("renderer.start()")), bytes.Index(swift, []byte("final class SceneDelegate"))
			if launch < 0 || start < launch || start > scene {
				t.Error("native host must start backend in didFinishLaunching before SceneDelegate")
			}
		}
		assertContainsAll(t, renderer+" swift", string(swift), "final class SceneDelegate: UIResponder, UIWindowSceneDelegate", "willConnectTo session: UISceneSession", winExpr)
		assertNotContainsAny(t, renderer+" swift", string(swift), "UIScreen.main")
		plist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
		wellFormed(t, "scene Info.plist", plist)
		assertContainsAll(t, "scene Info.plist", string(plist), "<key>UIApplicationSceneManifest</key>", "<key>UIApplicationSupportsMultipleScenes</key>\n\t\t<false/>", "<string>GofastrHost.SceneDelegate</string>", "<key>UIWindowSceneSessionRoleApplication</key>")
	}
	custom := nativeApp(t)
	custom.HostTemplate = "custom/App.swift.tmpl"
	assertContainsAll(t, "custom Info.plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", custom)), "<string>GofastrHost.SceneDelegate</string>")
}

func TestLocationFlagsAndValidation(t *testing.T) {
	for _, tc := range []struct {
		name, platform, renderer string
		flags                    []string
		want                     string
	}{
		{"simulator", "ios-sim", "native", []string{"--location", "--location-usage", "Show nearby places."}, ""},
		{"missing purpose", "ios-sim", "native", []string{"--location"}, "requires --location-usage"},
		{"device missing purpose", "ios-device", "native", []string{"--location"}, "requires --location-usage"},
		{"purpose only", "ios-sim", "native", []string{"--location-usage", "Nearby"}, "requires --location"},
		{"blank purpose", "ios-sim", "native", []string{"--location", "--location-usage", "  "}, "requires --location-usage"},
		{"control", "ios-sim", "native", []string{"--location", "--location-usage", "Show\nnearby"}, "without control characters"},
		{"oversized", "ios-sim", "native", []string{"--location", "--location-usage", strings.Repeat("a", 513)}, "at most 512"},
		{"ios webview", "ios-sim", "webview", []string{"--location", "--location-usage", "Nearby"}, ""},
		{"ios webview missing purpose", "ios-sim", "webview", []string{"--location"}, "requires --location-usage"},
		{"android", "android-emu", "native", []string{"--location", "--location-usage", "Nearby"}, ""},
		{"android without purpose", "android-emu", "native", []string{"--location"}, ""},
		{"android purpose only", "android-emu", "native", []string{"--location-usage", "Nearby"}, "requires --location"},
		{"android webview", "android-emu", "webview", []string{"--location"}, "require --renderer native"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pkg := nativePkg
			if tc.renderer == "webview" {
				pkg = notesPkg
			}
			wantCode := 0
			if tc.want != "" {
				wantCode = 2
			}
			assertCLI(t, wantCode, tc.want, append([]string{"build", "--platform", tc.platform, "--pkg", pkg, "--renderer", tc.renderer, "--dry-run"}, tc.flags...)...)
		})
	}
}

func TestLocationPlistAndReleaseReport(t *testing.T) {
	a := nativeApp(t)
	assertNotContainsAny(t, "plain plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), "Location")
	a.Location, a.LocationUsage = true, "Show places <nearby> & directions."
	must(t, validateDeviceFeatures(a, "ios-device"))
	web := a
	web.Renderer = "webview"
	for _, p := range []string{"ios-sim", "ios-device"} {
		must(t, validateDeviceFeatures(web, p))
	}
	webPlist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", web)
	wellFormed(t, "webview location plist", webPlist)
	assertContainsAll(t, "webview plist", string(webPlist), "<key>GofastrLocation</key><true/>", "NSLocationWhenInUseUsageDescription")
	plist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
	wellFormed(t, "location plist", plist)
	assertContainsAll(t, "location plist", string(plist), "<key>GofastrLocation</key><true/>", "NSLocationWhenInUseUsageDescription", "Show places &lt;nearby&gt; &amp; directions.")
	assertNotContainsAny(t, "location plist", string(plist), "NSLocationAlways", "UIBackgroundModes")
	for _, p := range []string{"ios-sim", "ios-device"} {
		if !slices.Contains(newReleaseReport(a, p).Features, "location") {
			t.Fatalf("release report for %s omitted location", p)
		}
	}
}

func TestInspectRecognizesLocationCapability(t *testing.T) {
	if !slices.Contains(inspectcmd.InspectCapabilities, "location/v1") {
		t.Fatal("inspect drops location capability")
	}
	for _, p := range inspectcmd.InspectProfiles() {
		if p.Caps["location/v1"] == "available" {
			t.Fatal("default profile advertises opt-in location")
		}
	}
}

func TestLocationAndroidManifestAndActivityAreOptIn(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		assertNotContainsAny(t, "plain manifest", string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", nativeApp(t))), "ACCESS_COARSE_LOCATION", "ACCESS_FINE_LOCATION")
		a := nativeApp(t)
		a.Extensions = []compiledExtension{{manifest: extension.Manifest{Android: &extension.Android{Permissions: []string{"android.permission.ACCESS_COARSE_LOCATION", "android.permission.ACCESS_FINE_LOCATION"}}}}}
		a.Location = enabled
		manifest := renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a)
		wellFormed(t, "location manifest", manifest)
		for _, perm := range []string{"ACCESS_COARSE_LOCATION", "ACCESS_FINE_LOCATION"} {
			if got := bytes.Count(manifest, []byte(perm)); got != 1 {
				t.Fatalf("%s count = %d", perm, got)
			}
		}
		assertNotContainsAny(t, "location manifest", string(manifest), "ACCESS_BACKGROUND_LOCATION")
		want := "locationEnabled() { return false; }"
		if enabled {
			want = "locationEnabled() { return true; }"
		}
		assertContainsAll(t, "activity", string(renderAndroidTemplate(t, "templates/android/NativeActivity.java.tmpl", a)), want)
		if enabled {
			for _, p := range a.AndroidExtensionPermissions() {
				if strings.HasSuffix(p, "ACCESS_FINE_LOCATION") || strings.HasSuffix(p, "ACCESS_COARSE_LOCATION") {
					t.Fatal("duplicate location permission")
				}
			}
			if !slices.Contains(newReleaseReport(a, "android-emu").Features, "location") {
				t.Fatal("release report omitted Android location")
			}
		}
	}
}

func TestSpeechPurposePackaging(t *testing.T) {
	a := nativeApp(t)
	const key = "NSSpeechRecognitionUsageDescription"
	assertNotContainsAny(t, "default plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), key)
	a.MicrophoneUsage, a.SpeechUsage = "Capture the utterance.", "Transcribe speech & return text."
	info := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
	wellFormed(t, "speech purposes", info)
	assertContainsAll(t, "speech plist", string(info), key, "Transcribe speech &amp; return text.", "NSMicrophoneUsageDescription", a.MicrophoneUsage)
}

func TestSpeechPurposeFlags(t *testing.T) {
	for _, tc := range []struct{ name, platform, renderer, mic, speech, wantErr string }{
		{"UIKit", "ios-sim", "native", "Record one utterance.", "Transcribe speech.", ""},
		{"unconfigured", "ios-sim", "native", "", "", ""},
		{"no microphone", "ios-sim", "native", " ", "Transcribe speech.", "--microphone-usage"},
		{"invalid", "ios-sim", "native", "Record.", "bad\npurpose", "--speech-usage must be"},
		{"WebView", "ios-sim", "webview", "Record.", "Transcribe speech.", "--renderer native"},
		{"Android", "android-emu", "native", "Record.", "Transcribe speech.", "requires iOS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantCode := 0
			if tc.wantErr != "" {
				wantCode = 2
			}
			if stdout, _ := assertCLI(t, wantCode, tc.wantErr, "build", "--platform", tc.platform, "--renderer", tc.renderer, "--pkg", "../../examples/speech/speechnative", "--dry-run", "--microphone-usage", tc.mic, "--speech-usage", tc.speech); tc.wantErr != "" && stdout != "" {
				t.Fatalf("unexpected stdout: %s", stdout)
			}
		})
	}
}

func TestSpeechUsageFlagReachesInfoPlist(t *testing.T) {
	a := resolveBuildApp(t, "--platform", "ios-sim", "--renderer", "native", "--pkg", "../../examples/speech/speechnative", "--microphone-usage", "Record one utterance.", "--speech-usage", " Transcribe speech. ")
	if a.SpeechUsage != "Transcribe speech." {
		t.Fatalf("SpeechUsage = %q", a.SpeechUsage)
	}
	assertContainsAll(t, "Info.plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), "<key>NSSpeechRecognitionUsageDescription</key>", "Transcribe speech.")
}

func TestMotionPurposeFlagsAndPackaging(t *testing.T) {
	a := nativeApp(t)
	const key = "NSMotionUsageDescription"
	assertNotContainsAny(t, "default plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), key)
	a.IOSMotionUsage = "Measure pressure & steps."
	info := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
	wellFormed(t, "motion purpose", info)
	assertContainsAll(t, "motion plist", string(info), key, "Measure pressure &amp; steps.")

	for _, tc := range []struct{ name, platform, renderer, motion, wantErr string }{
		{"UIKit", "ios-sim", "native", "Count steps & measure pressure.", ""},
		{"unconfigured", "ios-sim", "native", "", ""},
		{"invalid", "ios-sim", "native", "bad\npurpose", "--ios-motion-usage must be"},
		{"WebView", "ios-sim", "webview", "Count steps.", "--renderer native"},
		{"Android", "android-emu", "native", "Count steps.", "requires iOS"},
		{"macOS", "macos", "native", "Count steps.", "--ios-motion-usage"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantCode := 0
			if tc.wantErr != "" {
				wantCode = 2
			}
			if stdout, _ := assertCLI(t, wantCode, tc.wantErr, "build", "--platform", tc.platform, "--renderer", tc.renderer, "--pkg", "../../examples/notes/notesnative", "--dry-run", "--ios-motion-usage", tc.motion); tc.wantErr != "" && stdout != "" {
				t.Fatalf("unexpected stdout: %s", stdout)
			}
		})
	}

	resolved := resolveBuildApp(t, "--platform", "ios-sim", "--renderer", "native", "--pkg", "../../examples/notes/notesnative", "--ios-motion-usage", " Measure pressure and steps. ")
	if resolved.IOSMotionUsage != "Measure pressure and steps." {
		t.Fatalf("IOSMotionUsage = %q", resolved.IOSMotionUsage)
	}
	assertContainsAll(t, "resolved plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", resolved)), "<key>NSMotionUsageDescription</key>", "Measure pressure and steps.")
}

func TestCalendarBuildGating(t *testing.T) {
	a := app{Renderer: "native", Calendar: true, CalendarUsage: "Read & add selected events"}
	must(t, validateDeviceFeatures(a, "ios-sim"))
	assertContainsAll(t, "calendar plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), "GofastrCalendar", "NSCalendarsFullAccessUsageDescription", "NSCalendarsWriteOnlyAccessUsageDescription", "NSCalendarsUsageDescription", "Read &amp; add selected events")
	a.Calendar = false
	assertNotContainsAny(t, "default plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), "NSCalendars")
	a.Calendar, a.CalendarUsage = true, ""
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("accepted empty purpose")
	}
	a.CalendarUsage, a.Renderer = "Read", "webview"
	if validateDeviceFeatures(a, "ios-sim") != nil || validateDeviceFeatures(a, "ios-device") != nil {
		t.Fatal("iOS WebView calendar opt-in refused")
	}
	assertContainsAll(t, "web plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), "GofastrCalendar", "NSCalendarsFullAccessUsageDescription", "NSCalendarsWriteOnlyAccessUsageDescription", "NSCalendarsUsageDescription")
	assertContainsAll(t, "web App.swift", string(renderAndroidTemplate(t, "templates/ios/App.swift.tmpl", a.forIOS())), "bridge.services = services", "generation == services.currentGeneration", "observeGoReply(raw, generation: generation)", "services.navigationStarted()")
	a.CalendarUsage = ""
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("accepted iOS WebView calendar without usage")
	}
	a.CalendarUsage = "Read"
	if validateDeviceFeatures(a, "android-emu") == nil {
		t.Fatal("accepted Android WebView calendar")
	}
}

func TestCameraPurposeIsPackagedAndEscaped(t *testing.T) {
	a := notesApp(t).forIOS()
	for _, purpose := range []string{defaultCameraUsage, `Attach a photo to "my notes" & keep it private.`, ""} {
		a.CameraUsage = purpose
		plist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
		dec, found := xml.NewDecoder(bytes.NewReader(plist)), false
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			must(t, err)
			if text, ok := tok.(xml.CharData); ok && string(text) == "NSCameraUsageDescription" {
				found = true
			}
		}
		var escaped bytes.Buffer
		_ = xml.EscapeText(&escaped, []byte(purpose))
		if found != (purpose != "") || bytes.Contains(plist, []byte("NSPhotoLibraryUsageDescription")) || (purpose != "" && !bytes.Contains(plist, escaped.Bytes())) {
			t.Fatalf("camera permission packaging failed for %q", purpose)
		}
	}
}

func TestCameraPurposeCLIValidation(t *testing.T) { assertInvalidUsageFlag(t, "--camera-usage") }

func TestMicrophonePurposeIsExplicitAndEscaped(t *testing.T) {
	a := notesApp(t).forIOS()
	for _, purpose := range []string{"", `Record a voice note for "my notes" & keep it private.`} {
		a.MicrophoneUsage = purpose
		plist := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
		wellFormed(t, "microphone purpose", plist)
		var escaped bytes.Buffer
		_ = xml.EscapeText(&escaped, []byte(purpose))
		if bytes.Contains(plist, []byte("NSMicrophoneUsageDescription")) != (purpose != "") || (purpose != "" && !bytes.Contains(plist, escaped.Bytes())) {
			t.Fatalf("microphone permission packaging failed for %q", purpose)
		}
	}
}

func TestMicrophonePurposeRejectsUnsafeBuilds(t *testing.T) {
	assertInvalidUsageFlag(t, "--microphone-usage")
	assertCLI(t, 0, "", "build", "--platform", "android-emu", "--pkg", notesPkg, "--microphone-usage", "Record voice notes.", "--dry-run")
}

func launcherFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "launcher.png")
	src := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for i := range src.Pix {
		src.Pix[i] = 255
	}
	f := mustVal(os.Create(path))(t)
	must(t, png.Encode(f, src))
	must(t, f.Close())
	return path
}

func TestAndroidLauncherIcons(t *testing.T) {
	a := nativeApp(t).forAndroid(35)
	manifest := func() string {
		return string(renderAndroidTemplate(t, "templates/android/AndroidManifest.xml.tmpl", a))
	}
	if strings.Contains(manifest(), "android:icon=") {
		t.Fatal("launcher icon without --icon")
	}
	a.Icon = launcherFixture(t)
	assertContainsAll(t, "launcher", manifest(), `android:icon="@mipmap/gofastr_launcher"`)
	root := t.TempDir()
	must(t, writeAndroidIcons(a.Icon, root))
	for name, size := range map[string]int{"mdpi": 48, "hdpi": 72, "xhdpi": 96, "xxhdpi": 144, "xxxhdpi": 192} {
		for _, adaptive := range []bool{false, true} {
			path, want := "mipmap-"+name+"/gofastr_launcher.png", size
			if adaptive {
				path, want = "drawable-"+name+"-v26/gofastr_launcher_foreground.png", size*108/48
			}
			img := mustVal(png.Decode(bytes.NewReader(mustRead(t, filepath.Join(root, path)))))(t)
			_, _, _, corner := img.At(0, 0).RGBA()
			if img.Bounds() != image.Rect(0, 0, want, want) || (corner == 0) != adaptive || color.RGBAModel.Convert(img.At(want/2, want/2)) != (color.RGBA{255, 255, 255, 255}) {
				t.Errorf("bad launcher %s", path)
			}
		}
	}
	assertContainsAll(t, "adaptive", string(mustRead(t, filepath.Join(root, "mipmap-anydpi-v26/gofastr_launcher.xml"))), "@android:color/white", "@drawable/gofastr_launcher_foreground")
	for _, platform := range []string{"android-emu", "android-device"} {
		plan, _ := assertCLI(t, 0, "", "build", "--pkg", "../../examples/notes/notesnative", "--platform", platform, "--renderer", "native", "--icon", a.Icon, "--out", t.TempDir(), "--dry-run")
		assertContainsAll(t, platform, plan, "compile Android launcher icons", "launcher-resources.zip")
	}
}

func TestIOSBluetoothLEBuildGating(t *testing.T) {
	a := nativeApp(t).forIOS()
	assertNotContainsAny(t, "default plist", string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)), "NSBluetoothAlwaysUsageDescription")
	a.BluetoothLE = true
	for _, platform := range []string{"ios-sim", "ios-device"} {
		if validateDeviceFeatures(a, platform) == nil {
			t.Fatalf("%s accepted --bluetooth-le without --bluetooth-usage", platform)
		}
	}
	a.BluetoothUsage = "Discover nearby <BLE> & heart-rate sensors."
	for _, platform := range []string{"ios-sim", "ios-device"} {
		must(t, validateDeviceFeatures(a, platform))
	}
	plist := string(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a))
	assertContainsAll(t, "bluetooth plist", plist, "<key>NSBluetoothAlwaysUsageDescription</key><string>Discover nearby &lt;BLE&gt; &amp; heart-rate sensors.</string>")
	a.Renderer = "webview"
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("WebView accepted --bluetooth-le")
	}
	a.Renderer, a.BluetoothLE = "native", false
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("accepted --bluetooth-usage without --bluetooth-le")
	}
	a.BluetoothLE, a.BluetoothUsage = true, "bad\npurpose"
	if validateDeviceFeatures(a, "ios-sim") == nil {
		t.Fatal("accepted control character in --bluetooth-usage")
	}
	resolved := resolveBuildApp(t, "--platform", "ios-sim", "--renderer", "native", "--pkg", "../../examples/notes/notesnative", "--bluetooth-le", "--bluetooth-usage", " Find nearby accessories. ")
	if !resolved.BluetoothLE || resolved.BluetoothUsage != "Find nearby accessories." {
		t.Fatalf("resolved BLE flags = %t %q", resolved.BluetoothLE, resolved.BluetoothUsage)
	}
}
