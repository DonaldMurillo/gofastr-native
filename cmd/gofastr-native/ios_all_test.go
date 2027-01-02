//gofastr:test-reads extension/blockeditor/
//gofastr:test-reads extension/rtc/
//gofastr:test-reads examples/starter/

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
	"github.com/DonaldMurillo/gofastr-native/examples/starter/screens"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
	"github.com/DonaldMurillo/gofastr-native/render/ios/iosintentbind"
)

const (
	testTeam           = "ABCDE12345"
	captureApp         = "github.com/DonaldMurillo/gofastr-native/examples/capture/capturenative"
	iosFileBinding     = "github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
	captureBinding     = "github.com/DonaldMurillo/gofastr-native/extension/capture/capturebind"
	rtcPkg             = "github.com/DonaldMurillo/gofastr-native/extension/rtc"
	rtcBinding         = "github.com/DonaldMurillo/gofastr-native/extension/rtc/rtcbind"
	blockEditorPkg     = "github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
	blockEditorBinding = "github.com/DonaldMurillo/gofastr-native/extension/blockeditor/blockeditorbind"
)

func writeTestPNG(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	f := mustVal(os.Create(path))(t)
	defer f.Close()
	must(t, png.Encode(f, img))
}

func injectProfileDecoder(t *testing.T, fn func(*runner, string) ([]byte, error)) {
	t.Helper()
	restore, injected := decodeProvisioningProfile, profileDecoderInjected
	t.Cleanup(func() { decodeProvisioningProfile, profileDecoderInjected = restore, injected })
	profileDecoderInjected, decodeProvisioningProfile = true, fn
}

func TestParseXcodeVersion(t *testing.T) {
	for _, tc := range []struct{ in, wantCode, wantBuild string }{
		{"Xcode 27.2\nBuild version 27B52\n", "2720", "27B52"},
		{"Xcode 16.2.1\nBuild version 16C5032b\n", "1621", "16C5032b"},
		{"Xcode 15.0\nBuild version 15A240d\n", "1500", "15A240d"},
	} {
		if code, build, err := parseXcodeVersion(tc.in); err != nil || code != tc.wantCode || build != tc.wantBuild {
			t.Errorf("%q -> (%q,%q,%v)", tc.in, code, build, err)
		}
	}
	for _, bad := range []string{"", "Xcode 16\nBuild version 16A1\n", "Xcode 16.2\n", "Xcode 16.10\nBuild version 16A1\n"} {
		if _, _, err := parseXcodeVersion(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCheckIOSIconAndOpaque1024PNG(t *testing.T) {
	dir, purple := t.TempDir(), color.NRGBA{R: 34, G: 24, B: 56, A: 255}
	small, wide, alpha := filepath.Join(dir, "small.png"), filepath.Join(dir, "wide.png"), filepath.Join(dir, "alpha.png")
	ok1024, ok2048 := filepath.Join(dir, "ok1024.png"), filepath.Join(dir, "ok2048.png")
	writeTestPNG(t, small, 512, 512, purple)
	writeTestPNG(t, wide, 1024, 512, purple)
	writeTestPNG(t, alpha, 1024, 1024, color.NRGBA{R: 34, G: 24, B: 56, A: 200})
	writeTestPNG(t, ok1024, 1024, 1024, purple)
	writeTestPNG(t, ok2048, 2048, 2048, purple)
	for path, want := range map[string]string{small: "1024x1024", wide: "1024x1024", alpha: "opaque"} {
		if _, err := checkIOSIcon(path); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", path, err)
		}
	}
	mustVal(checkIOSIcon(ok1024))(t)
	for name, src := range map[string]string{"1024": ok1024, "2048": ok2048} {
		dst := filepath.Join(dir, "out-"+name+".png")
		must(t, writeOpaque1024PNG(src, dst))
		raw := mustRead(t, dst)
		if cfg, err := png.DecodeConfig(bytes.NewReader(raw)); len(raw) < 26 || raw[25] != 2 || err != nil || cfg.Width != 1024 || cfg.Height != 1024 {
			t.Fatalf("%s: color=%d size=%dx%d err=%v", name, raw[25], cfg.Width, cfg.Height, err)
		}
	}
}

func TestMergePlistDict(t *testing.T) {
	a := mustVal(newApp("example.com/app", "demo", "dev.example.demo", "Demo", "1.0.0"))(t)
	a.Icon = "/tmp/icon.png"
	partial := []byte(`<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd"><plist version="1.0"><dict><key>CFBundleIcons</key><dict><key>CFBundlePrimaryIcon</key><dict><key>CFBundleIconFiles</key><array><string>AppIcon60x60</string></array><key>CFBundleIconName</key><string>AppIcon</string></dict></dict></dict></plist>`)
	merged := mustVal(mergePlistDict(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a), partial))(t)
	if root, err := provision.PlistRoot(merged); err != nil || root.Field("CFBundleIconName").Text != "AppIcon" || root.Field("CFBundleIcons").XMLName.Local != "dict" {
		t.Fatalf("merged plist err=%v", err)
	}
	if _, err := mergePlistDict(merged, partial); err == nil || !strings.Contains(err.Error(), "duplicates") {
		t.Fatalf("duplicate merge: %v", err)
	}
}

func TestIOSPrivacyManifestDefaultAndCustom(t *testing.T) {
	a := mustVal(newApp("example.com/app", "demo", "dev.example.demo", "Demo", "1.0.0"))(t)
	content := renderAndroidTemplate(t, "templates/ios/PrivacyInfo.xcprivacy.tmpl", a)
	mustVal(provision.PlistRoot(content))(t)
	assertContainsAll(t, "privacy", string(content), "NSPrivacyAccessedAPICategoryUserDefaults", "CA92.1", "NSPrivacyAccessedAPICategoryFileTimestamp", "C617.1", "3B52.1", "NSPrivacyAccessedAPICategorySystemBootTime", "35F9.1")
	assertNotContainsAny(t, "privacy", string(content), "1C8F.1")
	a.AppGroup = "group.dev.example.demo"
	assertContainsAll(t, "with group", string(renderAndroidTemplate(t, "templates/ios/PrivacyInfo.xcprivacy.tmpl", a)), "1C8F.1")
	dir := t.TempDir()
	bad, good := filepath.Join(dir, "bad.xcprivacy"), filepath.Join(dir, "PrivacyInfo.xcprivacy")
	mustWrite(t, bad, "not xml")
	testWriteFile(t, good, content, 0o600)
	if _, err := checkIOSPrivacyManifest(bad); err == nil {
		t.Fatal("accepted invalid")
	}
	mustVal(checkIOSPrivacyManifest(good))(t)
}

func TestIOSPackagingFlagValidation(t *testing.T) {
	for _, opt := range []string{"--ios-privacy-manifest=PrivacyInfo.xcprivacy", "--ios-non-exempt-encryption"} {
		for _, tc := range []struct{ cmd, plat, msg string }{
			{"build", "android-emu", "applies only to --platform ios-sim or ios-device"},
			{"doctor", "ios-device", "apply only to build and run"},
			{"dev", "ios-sim", "apply only to build and run"},
		} {
			t.Run(tc.cmd+"/"+opt, func(t *testing.T) {
				assertCLI(t, 2, tc.msg, tc.cmd, "--platform", tc.plat, "--pkg", nativePkg, "--dry-run", opt)
			})
		}
	}
}

func TestIOSDeviceEncryptionPlist(t *testing.T) {
	for _, tc := range []struct{ name, opt, want string }{{"default", "", "false"}, {"opt in", "--ios-non-exempt-encryption", "true"}} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run"}
			if tc.opt != "" {
				args = append(args, tc.opt)
			}
			a := resolveBuildApp(t, args...)
			a.applyProfile(releaseOptions{profile: report.ProfileRelease, buildNumber: 7}, "ios-device")
			if root := mustVal(provision.PlistRoot(renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a.forIOS())))(t); root.Field("ITSAppUsesNonExemptEncryption").XMLName.Local != tc.want {
				t.Fatalf("got %q", root.Field("ITSAppUsesNonExemptEncryption").XMLName.Local)
			}
		})
	}
}

func TestAppStoreEntitlementsAndInspectProvisioning(t *testing.T) {
	now, store := time.Now(), newFakeProfile("dev.gofastr.store")
	store.devices, store.getTaskAllow, store.betaReportsActive = nil, false, true
	p := parsedFake(t, store)
	if p.Kind() != provision.ProfileAppStore {
		t.Fatalf("kind = %s", p.Kind())
	}
	must(t, p.Check(provision.ProfileRequirement{BundleID: "dev.gofastr.store", TeamID: testTeam, WantKind: provision.ProfileAdHoc, IdentitySHA1: store.sha1()}, now))
	ent := provision.DeviceEntitlements(p, "dev.gofastr.store", testTeam, "", false)
	if got, ok := ent[provision.EntBetaReportsActive].(bool); !ok || !got {
		t.Fatalf("ent=%v", ent)
	}
	must(t, ent.AllowedBy(p))
	noBeta := store
	noBeta.betaReportsActive = false
	if err := ent.AllowedBy(parsedFake(t, noBeta)); err == nil || !strings.Contains(err.Error(), "beta-reports-active=true not granted") {
		t.Fatalf("noBeta: %v", err)
	}
	if _, err := provision.InspectProvisioning(store.xml(), "dev.gofastr.store", testTeam, nil, now); err == nil {
		t.Fatal("doctor accepted App Store profile")
	}
	if msg, err := provision.InspectProvisioningMode(store.xml(), "dev.gofastr.store", testTeam, nil, now, true); err != nil || !strings.Contains(msg, "App Store distribution profile") {
		t.Fatalf("mode: %q %v", msg, err)
	}
}

func TestIOSAppStoreDryRunPlan(t *testing.T) {
	const id, group = "dev.gofastr.notes.storetest", "group.dev.gofastr.notes.storetest"
	dir := t.TempDir()
	iconPath := filepath.Join(dir, "appicon.png")
	writeTestPNG(t, iconPath, 1024, 1024, color.NRGBA{R: 18, G: 18, B: 24, A: 255})
	appProf := newFakeProfile(id)
	appProf.devices, appProf.getTaskAllow, appProf.betaReportsActive, appProf.groups = nil, false, true, []string{group}
	shareProf := newFakeProfile(id + ".Share")
	shareProf.cert, shareProf.devices, shareProf.getTaskAllow, shareProf.groups, shareProf.keychain = appProf.cert, nil, false, []string{group}, nil
	adHocShare := shareProf
	adHocShare.devices = []string{"00008110-000A1B2C3D4E5F60"}
	profiles := map[string]fakeProfile{}
	writeProf := func(name string, f fakeProfile) string {
		p := filepath.Join(dir, name+".mobileprovision")
		mustWrite(t, p, "cms-standin")
		profiles[p] = f
		return p
	}
	appPath, sharePath, adHocSharePath := writeProf("app", appProf), writeProf("share", shareProf), writeProf("share-adhoc", adHocShare)
	injectProfileDecoder(t, func(_ *runner, p string) ([]byte, error) {
		if f, ok := profiles[p]; ok {
			return f.xml(), nil
		}
		return nil, os.ErrNotExist
	})
	base := []string{"--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--profile", "release", "--build-number", "7", "--id", id, "--team-id", testTeam, "--sign-identity", appProf.sha1(), "--provisioning-profile", appPath}
	if code, _, stderr := runCLI(t, append([]string{"build", "--out", t.TempDir()}, base...)...); code == 0 || !strings.Contains(stderr, "App Store builds require --icon") {
		t.Fatalf("no icon: %d %s", code, stderr)
	}
	if code, _, stderr := runCLI(t, append([]string{"run", "--device", "00008110-000A1B2C3D4E5F60", "--icon", iconPath, "--out", t.TempDir()}, base...)...); code == 0 || !strings.Contains(stderr, "TestFlight or App Store Connect") {
		t.Fatalf("run: %d %s", code, stderr)
	}
	if code, _, stderr := runCLI(t, append([]string{"build", "--icon", iconPath, "--out", t.TempDir(), "--receive-shares", "--app-group", group, "--share-provisioning-profile", adHocSharePath}, base...)...); code == 0 || !strings.Contains(stderr, "same kind") {
		t.Fatalf("mixed: %d %s", code, stderr)
	}
	out := t.TempDir()
	args := append([]string{"build", "--icon", iconPath, "--out", out, "--receive-shares", "--app-group", group, "--share-provisioning-profile", sharePath}, base...)
	stdout, _ := assertCLI(t, 0, "", args...)
	plan := planText(stdout)
	assertContainsAll(t, "App Store plan", plan, "xcodebuild -version", "--show-sdk-version", "--show-sdk-build-version", "xcrun actool", "--app-icon AppIcon", "PrivacyInfo.xcprivacy")
	checkIOSSigningPlan(t, plan, 2, true)
	manifest, insideIcon := filepath.Join(out, "PrivacyInfo.xcprivacy"), filepath.Join(out, "icon.png")
	mustWrite(t, manifest, `<plist version="1.0"><dict/></plist>`)
	writeTestPNG(t, insideIcon, 1024, 1024, color.NRGBA{A: 255})
	for opt, path := range map[string]string{"--ios-privacy-manifest": manifest, "--icon": insideIcon} {
		assertCLI(t, 2, opt+" must not live inside --out", append(args, opt, path)...)
	}
}

func TestIOSAppStoreRealActoolAndBundleVerification(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("actool requires macOS with Xcode")
	}
	if _, err := exec.Command("xcrun", "--find", "actool").Output(); err != nil {
		t.Skipf("actool unavailable: %v", err)
	}
	dir := t.TempDir()
	iconPath := filepath.Join(dir, "icon.png")
	writeTestPNG(t, iconPath, 1024, 1024, color.NRGBA{R: 26, G: 22, B: 37, A: 255})
	var log bytes.Buffer
	r := &runner{ctx: context.Background(), out: &log}
	meta := mustVal(resolveIOSBuildMetadata(r, "iphoneos"))(t)
	a := mustVal(newApp("example.com/storeapp", "storeapp", "dev.example.storeapp", "Store App", "1.0.0"))(t).forIOS()
	a.Icon, a.IOSDevice, a.IOSPlatform, a.IOSSupportedPlatform, a.IOSBuildMetadata = iconPath, true, "iphoneos", "iPhoneOS", meta
	appDir, work := filepath.Join(dir, "Storeapp.app"), filepath.Join(dir, "work")
	mustMkdir(t, appDir)
	must(t, writeRendered("templates/ios/Info.plist.tmpl", filepath.Join(appDir, "Info.plist"), a))
	must(t, addIOSIcon(r, a, work, appDir, deviceTarget(a.MinOS)))
	must(t, addIOSPrivacyManifest(r, a, appDir))
	for _, f := range []string{"Info.plist", "PrivacyInfo.xcprivacy"} {
		if out, err := exec.Command("plutil", "-lint", filepath.Join(appDir, f)).CombinedOutput(); err != nil {
			t.Fatalf("plutil %s: %v\n%s", f, err, out)
		}
	}
	if root := mustVal(provision.PlistRoot(mustRead(t, filepath.Join(appDir, "Info.plist"))))(t); root.Field("ITSAppUsesNonExemptEncryption").XMLName.Local != "false" {
		t.Fatalf("plist encryption mismatch")
	}
	rep := newReleaseReport(a, "ios-device")
	if err := verifyAppStoreBundle(appDir, rep); err != nil || len(rep.Checks) != 3 {
		t.Fatalf("verify: %v %+v", err, rep.Checks)
	}
	for _, c := range rep.Checks {
		if c.Status != "PASS" {
			t.Errorf("%q = %s (%s)", c.Name, c.Status, c.Detail)
		}
	}
	t.Run("AppIntents", func(t *testing.T) {
		source := mustVal(generateIOSAppIntents(r, starterShortcuts, work))(t)
		entry := filepath.Join(work, "App.swift")
		mustWrite(t, entry, `import UIKit
@main final class AppDelegate: UIResponder, UIApplicationDelegate {
    func openAppIntent(_ declaration: String, values: [String: String?]) throws {}
}`)
		target := deviceTarget(a.MinOS)
		sdk := mustVal(r.output("find SDK", "", "xcrun", "--sdk", target.sdk, "--show-sdk-path"))(t)
		args := []string{"--sdk", target.sdk, "swiftc", "-parse-as-library", "-O", "-module-name", "GofastrHost",
			"-target", target.triple, "-sdk", sdk, "-o", filepath.Join(appDir, a.Exe), source, entry}
		if err := r.run("compile App Intents", "xcrun", append(args, intentCompilerFlags(work)...)...); err != nil {
			t.Fatalf("%v\n%s", err, &log)
		}
		if err := extractIntentMetadata(r, a, work, appDir, sdk, target); err != nil {
			t.Fatalf("%v\n%s", err, &log)
		}
		actions := mustReadStr(t, filepath.Join(appDir, "Metadata.appintents", "extract.actionsdata"))
		assertContainsAll(t, "extracted intents", actions, "GofastrIntent_new_hitem", "GofastrIntent_items")
	})
}

const starterShortcuts = "../../examples/starter/cmd/shortcuts"

func TestIOSAppIntentsMetadata(t *testing.T) {
	bundle := t.TempDir()
	path := filepath.Join(bundle, "Metadata.appintents", "extract.actionsdata")
	if verifyIntentMetadata(bundle) == nil {
		t.Fatal("accepted missing metadata")
	}
	for _, data := range []string{"", "{}", `{"actions":{}}`, `{"actions":{"Other":{}}}`} {
		mustWrite(t, path, data)
		if verifyIntentMetadata(bundle) == nil {
			t.Fatalf("accepted metadata %q", data)
		}
	}
	mustWrite(t, path, `{"actions":{"GofastrIntent_create":{}}}`)
	must(t, verifyIntentMetadata(bundle))
}

func TestIOSAppIntentSource(t *testing.T) {
	declarations := appintents.Shortcuts{
		{ID: "a-b", Title: `Add "Milk" \(.bad) 🥛`, Description: "A\u2028B", TargetRoute: "/create",
			Phrases: []string{`Add "Milk" in {app} \(.bad)`}, Parameters: []appintents.Parameter{
				{ID: "class", Title: "Task"}, {ID: "1.note", Title: "Note", Optional: true},
			}},
		{ID: "a_hb", Title: "Open pinned", TargetRoute: "/pinned", Phrases: []string{"Show pinned in {app}"}},
	}
	data := mustVal(json.Marshal(declarations))(t)
	got := string(mustVal(renderIOSAppIntents(data))(t))
	assertContainsAll(t, "App Intents", got, "#if canImport(AppIntents)", "@available(iOS 16.0, *)", "import AppIntents",
		"struct GofastrIntent_a_hb: AppIntent", "struct GofastrIntent_a_uhb: AppIntent",
		`LocalizedStringResource = "Add \"Milk\" \\(.bad) 🥛"`, `IntentDescription("A\u{2028}B")`,
		`@Parameter(title: "Task")`, "var input_class: String", "var input_1_dnote: String?", `"1.note": input_1_dnote`,
		"openAppWhenRun: Bool = true", "@MainActor", "try app.openAppIntent(", `\"TargetRoute\":\"/create\"`, "values: [:]",
		"AppShortcutsProvider", `"Add \"Milk\" in \(.applicationName) \\(.bad)"`, `shortTitle: "Open pinned"`, `systemImageName: "app"`)
	if strings.Count(got, "AppShortcut(") != 2 || got != string(mustVal(renderIOSAppIntents(data))(t)) {
		t.Fatal("missing or unstable shortcuts")
	}
	for _, invalid := range []string{"null", "[]", "bad", "[{}]", string(data) + "[]", `[{"Action":"delete"}]`, "\xff"} {
		if _, err := renderIOSAppIntents([]byte(invalid)); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}

	manifest := appintents.Manifest{
		Enums:    []appintents.Enum{{ID: "priority", Title: "Priority", Cases: []appintents.EnumCase{{ID: "high", Title: "High", SystemImage: "bolt"}}}},
		Entities: []appintents.Entity{{ID: "task", Title: "Task", SpotlightIndexed: true}},
		Shortcuts: appintents.Shortcuts{{
			ID: "quick-add", Title: "Quick Add", Mode: appintents.ModeBackground, Action: "create",
			TargetRoute: "/tasks/new", Dialog: "Added {title} in {app}.", ParameterSummary: "Add {title} ({priority})",
			Phrases: []string{"Add a {$priority} task in {app}"},
			Parameters: []appintents.Parameter{
				{ID: "title", Title: "Title"},
				{ID: "priority", Title: "Priority", Type: appintents.ParamEnum, EnumID: "priority", Default: "high"},
				{ID: "flag", Title: "Flag", Type: appintents.ParamBool, Optional: true},
				{ID: "count", Title: "Count", Type: appintents.ParamInt, Optional: true},
				{ID: "item", Title: "Item", Type: appintents.ParamEntity, EntityID: "task", Optional: true},
			},
		}, {
			ID: "open-inbox", Title: "Open Inbox", Phrases: []string{"Open inbox in {app}"}, TargetRoute: "/inbox",
		}},
		Controls: []appintents.Control{
			{ID: "open-btn", Kind: appintents.ControlButton, Title: "New", SystemImage: "plus", TargetRoute: "/tasks/new"},
			{ID: "inbox-btn", Kind: appintents.ControlButton, Title: "Inbox", SystemImage: "tray", IntentID: "open-inbox"},
			{ID: "focus-toggle", Kind: appintents.ControlToggle, Title: "Focus", ValueLabel: "Focusing", SystemImage: "moon", StateKey: "focus_mode"},
		},
	}
	mData := mustVal(json.Marshal(manifest))(t)
	mSwift := string(mustVal(renderIOSAppIntents(mData))(t))
	assertContainsAll(t, "Manifest App Intents", mSwift,
		"enum GofastrEnum_priority: String, AppEnum", "case case_high = \"high\"",
		"struct GofastrEntity_task: AppEntity", "extension GofastrEntity_task: IndexedEntity",
		"struct GofastrEntityQuery_task: EntityQuery", "openAppWhenRun: Bool = false",
		"var input_priority: GofastrEnum_priority", "var input_flag: Bool?", "var input_count: Int?", "var input_item: GofastrEntity_task?",
		"static var parameterSummary: some ParameterSummary", "ProvidesDialog", "performBackgroundAppIntent(",
		`"Add a \(\.$input_priority) task in \(.applicationName)"`,
		"struct GofastrControlOpenIntent_open_hbtn: AppIntent", `app.renderer.openAppIntentRoute("/tasks/new")`,
		"struct GofastrControlOpenIntent_inbox_hbtn: AppIntent", `app.renderer.openAppIntentRoute("/inbox")`)
	cSwift, hasControls, err := renderIOSControlWidgets(mData)
	if err != nil || !hasControls {
		t.Fatalf("renderIOSControlWidgets failed: has=%v err=%v", hasControls, err)
	}
	assertContainsAll(t, "ControlWidgets", string(cSwift),
		"@available(iOS 18.0, iOSApplicationExtension 18.0, *)",
		"struct GofastrControlOpenIntent_open_hbtn: AppIntent",
		"struct GofastrControlOpenIntent_inbox_hbtn: AppIntent",
		"static var openAppWhenRun: Bool = true",
		"static var isDiscoverable: Bool = false",
		"struct GofastrControl_open_hbtn: ControlWidget", "ControlWidgetButton(",
		"struct GofastrControl_focus_htoggle: ControlWidget", "ControlWidgetToggle(",
		"SetValueIntent", "GofastrGeneratedControlsBundle")
	assertNotContainsAny(t, "ControlWidgets unsupported open", string(cSwift), "opensIntent: self", "OpenURLIntent(")
	resolvedRaw := mustVal(iosintentbind.Resolve(string(mustVal(json.Marshal(manifest.Shortcuts[0]))(t)), `{"title":"Ship","flag":"true","count":"3","item":"t1"}`, "Starter"))(t)
	assertContainsAll(t, "iosintentbind.Resolve", resolvedRaw, `"mode":"background"`, `"action":"create"`, `"dialog":"Added Ship in Starter."`)
}

func TestIOSAppIntentsHost(t *testing.T) {
	r := &runner{ctx: context.Background(), out: io.Discard}
	a, dir := nativeApp(t), t.TempDir()
	path := filepath.Join(dir, "renderer", intentSource)
	staleControl := filepath.Join(dir, controlSource)
	mustWrite(t, staleControl, "stale control")
	plain := mustVal(prepareIOSHost(r, a, dir))(t)
	if slices.Contains(plain, path) {
		t.Fatal("default host includes App Intents")
	}
	assertNotExists(t, path)
	assertNotExists(t, staleControl)
	plainApp := mustReadStr(t, filepath.Join(dir, "App.swift"))
	assertNotContainsAny(t, "default host", plainApp, "Iosintentbind", "openAppIntent")
	assertContainsAll(t, "default host quickactions and spotlight", plainApp, "options.shortcutItem", "performActionFor shortcutItem", "renderer.openQuickAction(", "renderer.openSpotlightActivity(")
	a.IOSAppIntents = starterShortcuts
	sources := mustVal(prepareIOSHost(r, a, dir))(t)
	if !slices.Contains(sources, path) {
		t.Fatal("App Intents missing from compile inputs")
	}
	assertContainsAll(t, "shortcuts", mustReadStr(t, path), `"Create an item in \(.applicationName)"`, `"Add a to-do in \(.applicationName)"`, `shortTitle: "New Item"`, `systemImageName: "plus.circle"`)
	assertContainsAll(t, "host", mustReadStr(t, filepath.Join(dir, "App.swift")), "IosintentbindRoute(", "IosintentbindResolve(", "performBackgroundAppIntent(", "values.compactMapValues", "renderer.openAppIntentRoute(route)")
	assertNotContainsAny(t, "plist", mustReadStr(t, filepath.Join(dir, "Info.plist")), "NSSiriUsageDescription", "CFBundleURLTypes")
	assertContainsAll(t, "renderer", mustReadStr(t, filepath.Join(dir, "renderer", "GofastrNative.swift")), "func openAppIntentRoute(", "func openQuickAction(", "func openSpotlightActivity(", "func runBackgroundAppIntent(", "pendingStartupRoute = MobilePendingRoute(", "return openLocalRoute(route)")
	must(t, pruneGeneratedSources(r, []string{filepath.Join(dir, "renderer")}, plain))
	assertNotExists(t, path)
}

func TestIOSAppIntentsPlan(t *testing.T) {
	session := devSession{pkg: starterPkg}
	if !slices.Equal(session.buildWatchQueries(), []watchQuery{{pattern: starterPkg}}) {
		t.Fatal("unexpected default watch packages")
	}
	session.a.IOSAppIntents = starterShortcuts
	if !slices.Equal(session.buildWatchQueries(), []watchQuery{{pattern: starterPkg}, {pattern: starterShortcuts}}) {
		t.Fatal("dev must rebuild when the declarations change")
	}
	for _, tc := range [][]string{
		{"build", "--platform", "android-emu", "--renderer", "native"},
		{"build", "--platform", "ios-sim", "--renderer", "webview"},
		{"doctor", "--platform", "ios-device"},
	} {
		assertCLI(t, 2, "--ios-app-intents", append(tc, "--ios-app-intents", "./cmd/shortcuts", "--pkg", starterPkg, "--dry-run")...)
	}
	args := []string{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", starterPkg, "--dry-run"}
	plain, _ := assertCLI(t, 0, "", args...)
	assertNotContainsAny(t, "plain plan", plain, "iosintentbind", intentSource, "appintentsmetadataprocessor", "-emit-const-values")
	assertCLI(t, 2, "--ios-app-intents", append(args, "--ios-app-intents=-exec")...)
	plan, _ := assertCLI(t, 0, "", append(args, "--ios-app-intents", "./missing-command")...)
	assertContainsAll(t, "intent plan", plan, "go run -mod=readonly ./missing-command", "iosintentbind", intentSource, "-framework AppIntents", "-emit-const-values-path", "appintentsmetadataprocessor", "--swift-const-vals-list", "--compile-time-extraction")
	if strings.Index(plan, "appintentsmetadataprocessor") > strings.Index(plan, "codesign") {
		t.Fatal("metadata added after signing")
	}
}

func TestIOSAppIntentDispatch(t *testing.T) {
	r := &runner{ctx: context.Background(), out: io.Discard}
	data := mustVal(r.outputBytes("read shortcuts", nil, "go", "run", "-mod=readonly", starterShortcuts))(t)
	var shortcuts appintents.Shortcuts
	must(t, json.Unmarshal(data, &shortcuts))
	app := mustVal(screens.New(mustVal(screens.OpenStore(t.TempDir()))(t)))(t)
	for _, i := range shortcuts {
		mustVal(app.Resolve(i.TargetRoute))(t)
	}
	declaration := string(mustVal(json.Marshal(shortcuts[0]))(t))
	route := mustVal(iosintentbind.Route(declaration, `{"title":"Fish & chips + tea #1"}`))(t)
	screen := mustVal(app.Render(context.Background(), route, nil))(t)
	if screen.Form == nil || screen.Form.Fields[0].Value != "Fish & chips + tea #1" {
		t.Fatalf("prefill failed: %+v", screen.Form)
	}
	list := mustVal(app.Render(context.Background(), app.Root(), nil))(t)
	if len(list.List.Rows) != 0 {
		t.Fatal("opening a shortcut saved an item")
	}
	for _, inputs := range []string{`{}`, `null`, `[]`, `{"title":true}`, `{"title":"private","action":"save"}`, strings.Repeat(" ", 16385)} {
		if _, err := iosintentbind.Route(declaration, inputs); err == nil || strings.Contains(err.Error(), "private") {
			t.Fatalf("invalid input: %v", err)
		}
	}
}

func TestIOSAppIntentsCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	requireIOSDeviceSDK(t)
	a := mustVal(newApp("github.com/DonaldMurillo/gofastr-native/examples/starter/starter", "starter", "", "", ""))(t)
	a.Renderer, a.IOSAppIntents = "native", starterShortcuts
	var out bytes.Buffer
	if _, err := buildIOSFor(&runner{ctx: t.Context(), out: &out}, a, t.TempDir(), deviceTarget(a.MinOS), nil, false); err != nil {
		t.Fatalf("%v\n%s", err, &out)
	}
}

type fakeProfile struct {
	name, appID, team                                                     string
	devices, keychain, groups, appleSignIn, associatedDomains, nfcFormats []string
	allDevices, getTaskAllow, betaReportsActive                           bool
	expiry                                                                time.Time
	cert                                                                  []byte
}

func newFakeProfile(appID string) fakeProfile {
	cert := make([]byte, 64)
	_, _ = rand.Read(cert)
	return fakeProfile{name: "test " + appID, appID: testTeam + "." + appID, team: testTeam, devices: []string{"00008110-000A1B2C3D4E5F60"}, getTaskAllow: true, keychain: []string{testTeam + ".*"}, expiry: time.Now().AddDate(0, 1, 0), cert: cert}
}

func (f fakeProfile) sha1() string {
	sum := sha1.Sum(f.cert)
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func (f fakeProfile) xml() []byte {
	arr := func(items []string) string {
		var b strings.Builder
		b.WriteString("<array>")
		for _, item := range items {
			fmt.Fprintf(&b, "<string>%s</string>", item)
		}
		return b.String() + "</array>"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>Name</key><string>%s</string><key>UUID</key><string>2B1C6D0E-0000-4000-8000-000000000001</string><key>TeamIdentifier</key>%s<key>ApplicationIdentifierPrefix</key>%s<key>ExpirationDate</key><date>%s</date>`,
		f.name, arr([]string{f.team}), arr([]string{f.team}), f.expiry.UTC().Format(time.RFC3339))
	if f.allDevices {
		b.WriteString("<key>ProvisionsAllDevices</key><true/>")
	} else if len(f.devices) > 0 {
		fmt.Fprintf(&b, "<key>ProvisionedDevices</key>%s", arr(f.devices))
	}
	gt := "<false/>"
	if f.getTaskAllow {
		gt = "<true/>"
	}
	fmt.Fprintf(&b, "<key>DeveloperCertificates</key><array><data>%s</data></array><key>Entitlements</key><dict><key>application-identifier</key><string>%s</string><key>com.apple.developer.team-identifier</key><string>%s</string><key>get-task-allow</key>%s",
		base64.StdEncoding.EncodeToString(f.cert), f.appID, f.team, gt)
	if f.betaReportsActive {
		b.WriteString("<key>beta-reports-active</key><true/>")
	}
	for k, vals := range map[string][]string{"keychain-access-groups": f.keychain, "com.apple.security.application-groups": f.groups, "com.apple.developer.applesignin": f.appleSignIn, provision.EntAssociatedDomains: f.associatedDomains, provision.EntNFCReaderSessionFormats: f.nfcFormats} {
		if vals != nil {
			fmt.Fprintf(&b, "<key>%s</key>%s", k, arr(vals))
		}
	}
	return []byte(b.String() + "</dict></dict></plist>")
}

func parsedFake(t *testing.T, f fakeProfile) provision.ProvisioningProfile {
	t.Helper()
	return mustVal(provision.ParseProvisioningProfile(f.xml()))(t)
}

func TestProvisioningProfileKinds(t *testing.T) {
	dev := newFakeProfile("dev.gofastr.x")
	adhoc := dev
	adhoc.getTaskAllow = false
	store := adhoc
	store.devices = nil
	ent := store
	ent.allDevices = true
	for _, tc := range []struct {
		f    fakeProfile
		want string
	}{{dev, provision.ProfileDevelopment}, {adhoc, provision.ProfileAdHoc}, {store, provision.ProfileAppStore}, {ent, provision.ProfileEnterprise}} {
		if got := parsedFake(t, tc.f).Kind(); got != tc.want {
			t.Errorf("kind %s want %s", got, tc.want)
		}
	}
	if p := parsedFake(t, dev); len(p.CertSHA1s) != 1 || p.CertSHA1s[0] != dev.sha1() || p.Prefix != testTeam {
		t.Fatalf("parsed %+v", p)
	}
}

func TestProvisioningProfileCheck(t *testing.T) {
	now, base := time.Now(), newFakeProfile("dev.gofastr.x")
	base.groups = []string{"group.dev.gofastr.x"}
	req := provision.ProfileRequirement{BundleID: "dev.gofastr.x", TeamID: testTeam, WantKind: provision.ProfileDevelopment, IdentitySHA1: base.sha1()}
	must(t, parsedFake(t, base).Check(req, now))
	mut := func(fn func(*fakeProfile)) provision.ProvisioningProfile { f := base; fn(&f); return parsedFake(t, f) }
	withReq := func(fn func(*provision.ProfileRequirement)) provision.ProfileRequirement { r := req; fn(&r); return r }
	rel := withReq(func(r *provision.ProfileRequirement) { r.WantKind = provision.ProfileAdHoc })
	for _, tc := range []struct {
		name string
		p    provision.ProvisioningProfile
		req  provision.ProfileRequirement
		want string
	}{
		{"ad hoc for debug", mut(func(f *fakeProfile) { f.getTaskAllow = false }), req, "needs a development profile"},
		{"development for release", parsedFake(t, base), rel, "needs an ad hoc or App Store distribution profile"},
		{"app store for debug", mut(func(f *fakeProfile) { f.devices = nil; f.getTaskAllow = false }), req, "this is an app-store profile; --profile debug needs a development profile"},
		{"app store grants debugging", mut(func(f *fakeProfile) { f.devices = nil }), rel, "App Store profile must not grant get-task-allow"},
		{"app store wildcard", mut(func(f *fakeProfile) { f.devices = nil; f.getTaskAllow = false; f.appID = testTeam + ".*" }), rel, "App Store distribution cannot use a wildcard App ID"},
		{"enterprise", mut(func(f *fakeProfile) { f.allDevices = true; f.devices = nil }), req, "enterprise"},
		{"expired", mut(func(f *fakeProfile) { f.expiry = now.AddDate(0, 0, -1) }), req, "expired"},
		{"wrong team", mut(func(f *fakeProfile) { f.team = "ZZZZZ99999" }), req, "does not match --team-id"},
		{"other app", mut(func(f *fakeProfile) { f.appID = testTeam + ".dev.other" }), req, "does not cover"},
		{"wildcard with group", mut(func(f *fakeProfile) { f.appID = testTeam + ".*" }), withReq(func(r *provision.ProfileRequirement) { r.Exact = true }), "wildcard App ID"},
		{"missing group", parsedFake(t, base), withReq(func(r *provision.ProfileRequirement) { r.AppGroup = "group.dev.other" }), "does not allow app group"},
		{"missing keychain", mut(func(f *fakeProfile) { f.keychain = []string{testTeam + ".dev.other"} }), withReq(func(r *provision.ProfileRequirement) { r.Keychain = true }), "keychain-access-groups do not cover"},
		{"cert mismatch", parsedFake(t, base), withReq(func(r *provision.ProfileRequirement) { r.IdentitySHA1 = strings.Repeat("A", 40) }), "is not one of the profile's certificates"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.p.Check(tc.req, now); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v want %q", err, tc.want)
			}
		})
	}
	must(t, mut(func(f *fakeProfile) { f.appID = testTeam + ".*" }).Check(req, now))
}

func TestDeviceEntitlementRules(t *testing.T) {
	a := newFakeProfile("dev.gofastr.x")
	a.groups = []string{"group.dev.gofastr.x"}
	p := parsedFake(t, a)
	appEnt := provision.DeviceEntitlements(p, "dev.gofastr.x", testTeam, "group.dev.gofastr.x", true)
	if fmt.Sprint(appEnt[provision.EntKeychainGroups]) != "["+testTeam+".dev.gofastr.x]" || appEnt.AllowedBy(p) != nil {
		t.Fatalf("appEnt %v", appEnt)
	}
	if _, ok := provision.DeviceEntitlements(p, "dev.gofastr.x.Share", testTeam, "group.dev.gofastr.x", false)[provision.EntKeychainGroups]; ok {
		t.Fatal("extension got keychain group")
	}
	p.AppGroups = nil
	if err := appEnt.AllowedBy(p); err == nil || !strings.Contains(err.Error(), "application-groups") {
		t.Fatalf("ungranted group: %v", err)
	}
	round := mustVal(provision.ParseEntitlements(append([]byte("Executable=/x\n"), appEnt.Plist()...)))(t)
	if !round.Equal(appEnt) || !bytes.Equal(appEnt.Plist(), round.Plist()) {
		t.Fatalf("round trip: %v", round)
	}
	delete(round, provision.EntGetTaskAllow)
	if round.Equal(appEnt) {
		t.Fatal("equal ignored missing key")
	}
}

func TestParseFindIdentity(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("B", 40)
	listing := fmt.Sprintf("  1) %s \"Apple Development: Dev (X)\"\n  2) %s \"Apple Distribution: Co (Y)\"\n  3) %s \"Apple Distribution: Co (Y)\"\n     3 valid identities found\n", a, b, strings.Repeat("c", 40))
	if got, err := provision.ParseFindIdentity(listing, "Apple Development: Dev (X)"); err != nil || got != strings.ToUpper(a) {
		t.Fatal(got, err)
	}
	if _, err := provision.ParseFindIdentity(listing, "Apple Development"); err == nil {
		t.Fatal("partial matched")
	}
	if _, err := provision.ParseFindIdentity(listing, "Apple Distribution: Co (Y)"); err == nil || !strings.Contains(err.Error(), "2 identities") {
		t.Fatalf("ambiguous: %v", err)
	}
}

func TestPackIPA(t *testing.T) {
	appDir := filepath.Join(t.TempDir(), "Notes.app")
	for name, c := range map[string]string{"Notes": "bin", "Info.plist": "plist", "PlugIns/Share.appex/Share": "ext", "PlugIns/Share.appex/Info.plist": "p"} {
		mustWrite(t, filepath.Join(appDir, filepath.FromSlash(name)), c)
	}
	dir := t.TempDir()
	first, second, execs := filepath.Join(dir, "a.ipa"), filepath.Join(dir, "b.ipa"), []string{"Notes", "PlugIns/Share.appex/Share"}
	must(t, packIPA(appDir, first, execs))
	must(t, packIPA(appDir, second, execs))
	if !bytes.Equal(mustRead(t, first), mustRead(t, second)) || projectfs.FileExists(first+".partial") {
		t.Fatal("non-deterministic or partial left")
	}
	zr := mustVal(zip.OpenReader(first))(t)
	defer zr.Close()
	modes := map[string]os.FileMode{}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		modes[f.Name] = f.Mode()
	}
	if names[0] != "Payload/" || names[1] != "Payload/Notes.app/" || !modes["Payload/Notes.app/PlugIns/"].IsDir() {
		t.Fatalf("entries %v", names)
	}
	for n, w := range map[string]os.FileMode{"Payload/Notes.app/Notes": 0o755, "Payload/Notes.app/PlugIns/Share.appex/Share": 0o755, "Payload/Notes.app/Info.plist": 0o644} {
		if modes[n].Perm() != w {
			t.Errorf("%s mode %v want %v", n, modes[n], w)
		}
	}
	if err := os.Symlink("Notes", filepath.Join(appDir, "link")); err != nil {
		return
	}
	if err := packIPA(appDir, filepath.Join(dir, "c.ipa"), execs); err == nil || !strings.Contains(err.Error(), "symlink") || projectfs.FileExists(filepath.Join(dir, "c.ipa")) || projectfs.FileExists(filepath.Join(dir, "c.ipa.partial")) {
		t.Fatalf("symlink: %v", err)
	}
}

func checkIOSSigningPlan(t *testing.T, plan string, wantBundles int, appStore bool) {
	t.Helper()
	assertNotContainsAny(t, "signing plan", plan, "__entitlements", "SimulatorLinked.entitlements", "--timestamp ")
	if got := strings.Count(plan, "--generate-entitlement-der --timestamp=none "); got != wantBundles {
		t.Errorf("got %d signing cmds want %d", got, wantBundles)
	}
	for _, h := range []string{"xcrun altool --validate-app", "xcrun altool --upload-app"} {
		if strings.Contains(plan, h) != appStore {
			t.Errorf("plan %q = %t want %t", h, !appStore, appStore)
		}
	}
}

func TestIOSDeviceDryRunPlan(t *testing.T) {
	const id, group = "dev.gofastr.notes.releasetest", "group.dev.gofastr.notes.releasetest"
	dir, profiles, paths := t.TempDir(), map[string]fakeProfile{}, map[string]string{}
	appProf := newFakeProfile(id)
	appProf.groups, appProf.associatedDomains = []string{group}, []string{"*"}
	for label, f := range map[string]fakeProfile{"app": appProf, "share": newFakeProfile(id + ".Share"), "widget": newFakeProfile(id + ".Widget")} {
		f.cert, f.keychain = appProf.cert, appProf.keychain
		if label != "app" {
			f.groups, f.keychain = []string{group}, nil
		}
		p := filepath.Join(dir, label+".mobileprovision")
		mustWrite(t, p, "cms")
		profiles[p], paths[label] = f, p
	}
	var decoded []string
	injectProfileDecoder(t, func(_ *runner, p string) ([]byte, error) {
		f, ok := profiles[p]
		if !ok {
			return nil, fmt.Errorf("unexpected %s", p)
		}
		decoded = append(decoded, filepath.Base(p))
		return f.xml(), nil
	})
	out := t.TempDir()
	args := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--id", id, "--out", out, "--team-id", testTeam, "--sign-identity", appProf.sha1(),
		"--provisioning-profile", paths["app"], "--receive-shares", "--share-provisioning-profile", paths["share"], "--widgets", "--url-scheme", "notes-release", "--widget-provisioning-profile", paths["widget"],
		"--app-group", group, "--secure-storage", "--biometric-usage", "Unlock your notes", "--app-link-hosts", "links.example.org,links.example.net"}
	stdout, _ := assertCLI(t, 0, "", args...)
	if len(decoded) != 3 {
		t.Fatalf("decoded=%v", decoded)
	}
	plan := planText(stdout)
	checkIOSSigningPlan(t, plan, 3, false)
	checkSwiftHostOptimization(t, plan, "-Onone")
	assertContainsAll(t, "plan", plan, "-target=ios ", "--sdk iphoneos", "arm64-apple-ios", "embedded.mobileprovision", ".ipa", "--sign "+appProf.sha1(), "codesign --verify --deep --strict")
	assertNotContainsAny(t, "plan", plan, "iphonesimulator", "--sign -")
	s, w, a := strings.Index(plan, "sign the Share extension with the owner identity"), strings.Index(plan, "sign the Widget extension with the owner identity"), strings.Index(plan, "sign the app with the owner identity")
	if s < 0 || w < 0 || a < 0 || s >= a || w >= a {
		t.Fatalf("order %d %d %d", s, w, a)
	}
	if entries, _ := os.ReadDir(out); len(entries) != 0 {
		t.Fatalf("dry run wrote %d entries", len(entries))
	}
	if code, _, stderr := runCLI(t, "build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", appProf.sha1(), "--provisioning-profile", paths["app"], "--profile", "release", "--build-number", "4"); code == 0 || !strings.Contains(stderr, "needs an ad hoc or App Store distribution profile") {
		t.Fatalf("dev profile release: %d %s", code, stderr)
	}
	for p, f := range profiles {
		f.getTaskAllow = false
		profiles[p] = f
	}
	stdout, _ = assertCLI(t, 0, "", append(args, "--profile", "release", "--build-number", "4")...)
	checkIOSSigningPlan(t, planText(stdout), 3, false)
	checkSwiftHostOptimization(t, planText(stdout), "-O")

	wildcard := newFakeProfile("*")
	wildcardPath := filepath.Join(t.TempDir(), "wildcard.mobileprovision")
	mustWrite(t, wildcardPath, "cms")
	injectProfileDecoder(t, func(_ *runner, _ string) ([]byte, error) { return wildcard.xml(), nil })
	liveArgs := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", wildcard.sha1(),
		"--provisioning-profile", wildcardPath, "--live-activities", "--url-scheme", "notes-live", "--widget-provisioning-profile", wildcardPath}
	liveOut, _ := assertCLI(t, 0, "", liveArgs...)
	checkIOSSigningPlan(t, planText(liveOut), 2, false)

	controlsArgs := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", wildcard.sha1(),
		"--provisioning-profile", wildcardPath, "--url-scheme", "notes-ctrl", "--ios-app-intents", "./missing-controls", "--widget-provisioning-profile", wildcardPath}
	controlsOut, _ := assertCLI(t, 0, "", controlsArgs...)
	controlsPlan := planText(controlsOut)
	checkIOSSigningPlan(t, controlsPlan, 2, false)
	assertContainsAll(t, "controls-only device plan", controlsPlan, "-DGOFASTR_HAS_CONTROLS", "GofastrControlWidgets.swift", "sign the Widget extension with the owner identity")
}

func TestIOSUniversalLinkProfileGrants(t *testing.T) {
	const id = "dev.gofastr.notes.links"
	prof, path := newFakeProfile(id), filepath.Join(t.TempDir(), "test.mobileprovision")
	mustWrite(t, path, "cms")
	injectProfileDecoder(t, func(_ *runner, _ string) ([]byte, error) { return prof.xml(), nil })
	args := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", prof.sha1(), "--provisioning-profile", path, "--app-link-hosts", "links.example.org,links.example.net"}
	for _, grants := range [][]string{nil, {"applinks:links.example.org"}, {"applinks:links.example.org", "applinks:links.example.net"}, {"*"}} {
		prof.associatedDomains = grants
		code, _, stderr := runCLI(t, args...)
		if accepted := len(grants) == 2 || slices.Contains(grants, "*"); accepted != (code == 0) || (!accepted && !strings.Contains(stderr, provision.EntAssociatedDomains+" applinks:links.example.net not granted")) {
			t.Fatalf("%v: exit %d %s", grants, code, stderr)
		}
	}
	prof.appID = testTeam + ".*"
	if code, _, stderr := runCLI(t, args...); code == 0 || !strings.Contains(stderr, "use an explicit App ID") {
		t.Fatalf("wildcard: %d %s", code, stderr)
	}
}

func plistExtension(t *testing.T, name string, services []string, usage map[string]string) compiledExtension {
	t.Helper()
	m := extension.Manifest{Name: name, API: extension.APIVersion, Kind: extension.ComponentKind, Capabilities: []string{name}, IOS: extension.IOS{Factory: "Factory", Sources: []string{"Factory.swift"}, BonjourServices: services, UsageDescriptions: usage}}
	must(t, m.Validate())
	return compiledExtension{manifest: m, directory: name}
}

func plistApp() app {
	return app{Name: "Nearby", Exe: "Nearby", ID: "dev.gofastr.nearby", Version: "0.1.0", Build: "1", MinOS: "16.0", IOSPlatform: "iphonesimulator", IOSSupportedPlatform: "iPhoneSimulator"}
}

func renderIOSPlist(t *testing.T, a app) string {
	t.Helper()
	raw := renderAndroidTemplate(t, "templates/ios/Info.plist.tmpl", a)
	d := xml.NewDecoder(bytes.NewReader(raw))
	d.Strict = true
	for {
		if _, err := d.Token(); err == io.EOF {
			return string(raw)
		} else if err != nil {
			t.Fatalf("invalid XML: %v\n%s", err, raw)
		}
	}
}

func TestIOSLocalNetworkInfoPlist(t *testing.T) {
	a := plistApp()
	a.IOSLocalNetworkUsage, a.IOSBonjourServices = "Host and join nearby Commander pods over Bluetooth and local Wi-Fi.", []string{"_obsidian-mana._tcp", "_obsidian-mana._udp"}
	assertContainsAll(t, "plist", renderIOSPlist(t, a), "<key>NSLocalNetworkUsageDescription</key>", a.IOSLocalNetworkUsage, "<key>NSBonjourServices</key>", "<string>_obsidian-mana._tcp</string>", "<string>_obsidian-mana._udp</string>")
	a.IOSLocalNetworkUsage, a.IOSBonjourServices = "", nil
	assertNotContainsAny(t, "plain plist", renderIOSPlist(t, a), "NSLocalNetworkUsageDescription", "NSBonjourServices")
}

func TestIOSLocalNetworkExtensionMerge(t *testing.T) {
	a := plistApp()
	a.CameraUsage, a.IOSBonjourServices = "Scan tickets at the door.", []string{"_cli._tcp", "_SHARED._udp"}
	a.Extensions = []compiledExtension{
		plistExtension(t, "example.b/v1", []string{"_b._tcp", "_shared._udp"}, map[string]string{"NSBluetoothAlwaysUsageDescription": "B finds devices.", "NSLocalNetworkUsageDescription": "B joins games on your network."}),
		plistExtension(t, "example.a/v1", []string{"_shared._udp", "_a._tcp", "_b._tcp"}, map[string]string{"NSBluetoothAlwaysUsageDescription": "A finds <pods> & players.", "NSCameraUsageDescription": "A replaces the app's camera text.", "NSMotionUsageDescription": "A counts steps."}),
	}
	merged, notes := mergeIOSExtensionPlist(a)
	wantNotes := []string{
		"example.a/v1 adds _a._tcp to NSBonjourServices", "example.a/v1 adds _b._tcp to NSBonjourServices",
		"example.a/v1 adds NSBluetoothAlwaysUsageDescription to Info.plist", "example.a/v1 adds NSMotionUsageDescription to Info.plist",
		"example.b/v1 also declares NSBluetoothAlwaysUsageDescription; Info.plist uses the text from example.a/v1",
		"example.b/v1 adds NSLocalNetworkUsageDescription to Info.plist",
	}
	if !slices.Equal(merged.IOSBonjourServices, []string{"_SHARED._udp", "_a._tcp", "_b._tcp", "_cli._tcp"}) ||
		!reflect.DeepEqual(merged.IOSExtensionUsage, []iosPlistString{{"NSBluetoothAlwaysUsageDescription", "A finds <pods> & players."}, {"NSLocalNetworkUsageDescription", "B joins games on your network."}, {"NSMotionUsageDescription", "A counts steps."}}) ||
		!slices.Equal(notes, wantNotes) || merged.CameraUsage != a.CameraUsage || !slices.Equal(a.IOSBonjourServices, []string{"_cli._tcp", "_SHARED._udp"}) {
		t.Fatalf("merge mismatch: %+v %v", merged, notes)
	}
	a.IOSLocalNetworkUsage, a.MicrophoneUsage = "Host games on your Wi-Fi.", "Record voice chat."
	a.Extensions = append(a.Extensions, plistExtension(t, "example.c/v1", nil, map[string]string{"NSMicrophoneUsageDescription": "C records."}))
	merged, notes = mergeIOSExtensionPlist(a)
	for _, e := range merged.IOSExtensionUsage {
		if e.Key == "NSLocalNetworkUsageDescription" || e.Key == "NSMicrophoneUsageDescription" || e.Key == "NSCameraUsageDescription" {
			t.Fatalf("overrode %s", e.Key)
		}
	}
	if !slices.Equal(notes, wantNotes[:len(wantNotes)-1]) {
		t.Fatalf("notes = %q", notes)
	}
	plist := renderIOSPlist(t, merged)
	assertContainsAll(t, "plist", plist,
		"<key>NSLocalNetworkUsageDescription</key>\n\t<string>Host games on your Wi-Fi.</string>",
		"<key>NSMicrophoneUsageDescription</key>\n\t<string>Record voice chat.</string>",
		"<key>NSCameraUsageDescription</key>\n\t<string>Scan tickets at the door.</string>",
		"<key>NSBluetoothAlwaysUsageDescription</key>\n\t<string>A finds &lt;pods&gt; &amp; players.</string>",
		"<key>NSMotionUsageDescription</key>\n\t<string>A counts steps.</string>",
		"<array>\n\t\t<string>_SHARED._udp</string>\n\t\t<string>_a._tcp</string>\n\t\t<string>_b._tcp</string>\n\t\t<string>_cli._tcp</string>\n\t</array>")
	for _, k := range []string{"NSBluetoothAlwaysUsageDescription", "NSMotionUsageDescription", "NSCameraUsageDescription", "NSLocalNetworkUsageDescription", "NSMicrophoneUsageDescription"} {
		if strings.Count(plist, "<key>"+k+"</key>") != 1 {
			t.Errorf("%s count != 1", k)
		}
	}
	a.IOSMotionUsage = "App measures steps & altitude."
	mergedMotion, _ := mergeIOSExtensionPlist(a)
	for _, e := range mergedMotion.IOSExtensionUsage {
		if e.Key == "NSMotionUsageDescription" {
			t.Fatalf("extension overrode app NSMotionUsageDescription: %+v", e)
		}
	}
	motionPlist := renderIOSPlist(t, mergedMotion)
	assertContainsAll(t, "motion override plist", motionPlist, "<key>NSMotionUsageDescription</key>\n\t<string>App measures steps &amp; altitude.</string>")
	if strings.Count(motionPlist, "<key>NSMotionUsageDescription</key>") != 1 {
		t.Errorf("NSMotionUsageDescription count != 1 after app override")
	}
	assertNotContainsAny(t, "plist", plist, "C records.", "B joins", "replaces the app")
}

func TestIOSLocalNetworkExtensionOnlyPlist(t *testing.T) {
	a := plistApp()
	a.Extensions = []compiledExtension{plistExtension(t, "example.nearby/v1", []string{"_nearby._udp", "_nearby._tcp"}, map[string]string{"NSLocalNetworkUsageDescription": `Find "friends" on this network.`})}
	merged, notes := mergeIOSExtensionPlist(a)
	if !slices.Equal(notes, []string{"example.nearby/v1 adds _nearby._udp to NSBonjourServices", "example.nearby/v1 adds _nearby._tcp to NSBonjourServices", "example.nearby/v1 adds NSLocalNetworkUsageDescription to Info.plist"}) {
		t.Fatalf("notes = %q", notes)
	}
	assertContainsAll(t, "plist", renderIOSPlist(t, merged), "<key>NSLocalNetworkUsageDescription</key>\n\t<string>Find &#34;friends&#34; on this network.</string>", "<string>_nearby._tcp</string>\n\t\t<string>_nearby._udp</string>")
	plain, _ := mergeIOSExtensionPlist(plistApp())
	assertNotContainsAny(t, "plain", renderIOSPlist(t, plain), "NSLocalNetworkUsageDescription", "NSBonjourServices")
}

func TestIOSExtensionCannotEnableDisabledCameraOrMicrophone(t *testing.T) {
	a := plistApp()
	a.Extensions = []compiledExtension{plistExtension(t, "example.capture/v1", nil, map[string]string{"NSCameraUsageDescription": "Capture a photo.", "NSMicrophoneUsageDescription": "Record a voice note."})}
	merged, notes := mergeIOSExtensionPlist(a)
	assertNotContainsAny(t, "plist", renderIOSPlist(t, merged), "NSCameraUsageDescription", "NSMicrophoneUsageDescription")
	assertContainsAll(t, "notes", strings.Join(notes, "\n"), "NSCameraUsageDescription", "NSMicrophoneUsageDescription")
}

func TestIOSLocalNetworkBonjourFlag(t *testing.T) {
	if s, err := parseIOSBonjourServices(" _app._tcp, ,_app._udp "); err != nil || !slices.Equal(s, []string{"_app._tcp", "_app._udp"}) {
		t.Fatalf("%q %v", s, err)
	}
	if s, err := parseIOSBonjourServices(""); err != nil || s != nil {
		t.Fatalf("%q %v", s, err)
	}
	for _, bad := range []string{"app._tcp", "_app._sctp", "_app._tcp</string>", "_toolongservicename._tcp"} {
		if _, err := parseIOSBonjourServices(bad); err == nil || !strings.Contains(err.Error(), "--ios-bonjour-services") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestExtensionReportListsIOSPlistRequirements(t *testing.T) {
	var rep bytes.Buffer
	printExtensionReport(&rep, []compiledExtension{plistExtension(t, "example.nearby/v1", []string{"_nearby._tcp"}, map[string]string{"NSMotionUsageDescription": "Count steps.", "NSBluetoothAlwaysUsageDescription": "Find devices."})})
	assertContainsAll(t, "report", rep.String(), "  ios bonjour _nearby._tcp\n  ios usage NSBluetoothAlwaysUsageDescription\n  ios usage NSMotionUsageDescription\n")
}

func TestIOSPasskeysRPIDFlag(t *testing.T) {
	want := []string{"example.com", "auth.example.com", "xn--bcher-kva.example"}
	if got, err := parseIOSPasskeysRPIDs("example.com, auth.example.com, example.com, xn--bcher-kva.example"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := parseIOSPasskeysRPIDValues([]string{"example.com", "auth.example.com, example.com", "xn--bcher-kva.example"}); err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	if empty, err := parseIOSPasskeysRPIDs(""); err != nil || len(empty) != 0 {
		t.Fatalf("%v %v", empty, err)
	}
	for _, bad := range []string{" ", "example.com,", ",example.com", "example.com,,auth.example.com", "localhost", "sub.localhost", "127.0.0.1", "::1", "*.example.com", "https://example.com", "example.com/login", "example.com:443", "user@example.com", "Example.com", ".example.com", "example.com.", "-example.com", "example-.com", "example.com\n", "example.com\x00", "example.123", strings.Repeat("a", 64) + ".example.com"} {
		if _, err := parseIOSPasskeysRPIDs(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, args := range [][]string{
		{"doctor", "--platform", "ios-sim", "--ios-passkeys-rp-id", "example.com"},
		{"build", "--platform", "android", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "example.com"},
		{"build", "--platform", "android-emu", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "example.com"},
		{"build", "--platform", "ios-sim", "--renderer", "webview", "--pkg", "unused", "--ios-passkeys-rp-id", "example.com"},
		{"build", "--platform", "ios-device", "--renderer", "webview", "--pkg", "unused", "--ios-passkeys-rp-id", "example.com"},
		{"build", "--platform", "windows", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "example.com"},
		{"build", "--platform", "macos", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "example.com"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", ""},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "   "},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "example.com", "--ios-passkeys-rp-id", ""},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "localhost"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "https://example.com"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", "unused", "--ios-passkeys-rp-id", "*.example.com"},
	} {
		assertCLI(t, 2, "--ios-passkeys-rp-id", args...)
	}
	stdout, _ := assertCLI(t, 0, "", "build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--dry-run", "--ios-passkeys-rp-id", "example.com", "--ios-passkeys-rp-id", "auth.example.com,example.com")
	assertContainsAll(t, "dry-run", stdout, "__TEXT -Xlinker __entitlements")
	for line := range strings.SplitSeq(stdout, "\n") {
		if strings.Contains(line, "codesign ") && strings.Contains(line, "--entitlements") {
			t.Fatalf("sim codesign had entitlements: %s", line)
		}
	}
}

func TestIOSPasskeysEntitlementsMergingAndHostOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, renderer, wantSwift          string
		appLinkHosts, passkeyRPIDs, wantAD []string
	}{
		{"default native omits", "native", "", nil, nil, nil},
		{"passkeys only", "native", `passkeys: MobilePasskeysConfiguration(relyingPartyIDs: ["example.com", "auth.example.com"])`, nil, []string{"example.com", "auth.example.com"}, []string{"webcredentials:example.com", "webcredentials:auth.example.com"}},
		{"universal links only", "native", "", []string{"links.example.org", "example.com"}, nil, []string{"applinks:links.example.org", "applinks:example.com"}},
		{"merges both", "native", `passkeys: MobilePasskeysConfiguration(relyingPartyIDs: ["example.com", "auth.example.com", "example.com"])`, []string{"example.com", "links.example.org", "example.com"}, []string{"example.com", "auth.example.com", "example.com"}, []string{"applinks:example.com", "applinks:links.example.org", "webcredentials:example.com", "webcredentials:auth.example.com"}},
		{"webview omits", "webview", "", nil, []string{"example.com"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := nativeApp(t).forIOS()
			a.Renderer, a.AppLinkHosts, a.IOSPasskeysRPIDs = tc.renderer, tc.appLinkHosts, tc.passkeyRPIDs
			ent := mustVal(provision.ParseEntitlements(renderAndroidTemplate(t, "templates/ios/DeviceFeatures.entitlements.tmpl", a)))(t)
			gotRaw, present := ent[provision.EntAssociatedDomains]
			if got, _ := gotRaw.([]string); present != (len(tc.wantAD) != 0) || !slices.Equal(got, tc.wantAD) {
				t.Fatalf("domains=%v want=%v", got, tc.wantAD)
			}
			swift := string(renderAndroidTemplate(t, "templates/ios/App.swift.tmpl", a))
			if strings.Contains(swift, "MobilePasskeysConfiguration") != (tc.wantSwift != "") || (tc.wantSwift != "" && !strings.Contains(swift, tc.wantSwift)) {
				t.Fatalf("swift mismatch")
			}
			if slices.Contains(newReleaseReport(a, "ios-sim").Features, "passkeys") != (len(tc.passkeyRPIDs) != 0) {
				t.Fatal("report feature mismatch")
			}
		})
	}
}

func TestIOSPasskeysDeviceProfileGrants(t *testing.T) {
	const id = "dev.gofastr.notes.passkeys"
	prof, path := newFakeProfile(id), filepath.Join(t.TempDir(), "passkeys.mobileprovision")
	mustWrite(t, path, "cms")
	injectProfileDecoder(t, func(_ *runner, _ string) ([]byte, error) { return prof.xml(), nil })
	args := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", prof.sha1(), "--provisioning-profile", path, "--app-link-hosts", "links.example.org", "--ios-passkeys-rp-id", "example.com,auth.example.com"}
	for _, tc := range []struct {
		name     string
		grants   []string
		wantOK   bool
		wantText string
	}{
		{"missing", nil, false, provision.EntAssociatedDomains + " webcredentials:example.com not granted"},
		{"applinks only", []string{"applinks:links.example.org"}, false, provision.EntAssociatedDomains + " webcredentials:example.com not granted"},
		{"exact", []string{"applinks:links.example.org", "webcredentials:example.com", "webcredentials:auth.example.com"}, true, ""},
		{"wildcard", []string{"*"}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prof.associatedDomains = tc.grants
			if code, _, stderr := runCLI(t, args...); (code == 0) != tc.wantOK || (!tc.wantOK && !strings.Contains(stderr, tc.wantText)) {
				t.Fatalf("exit %d %s", code, stderr)
			}
		})
	}
	prof.associatedDomains, prof.appID = []string{"*"}, testTeam+".*"
	if code, _, stderr := runCLI(t, args...); code == 0 || !strings.Contains(stderr, "use an explicit App ID") {
		t.Fatalf("wildcard: %d %s", code, stderr)
	}
}

func assertIOSExtensionPackaging(t *testing.T, pkg, name, id, title, binding, factory string, bindingEnabled func(app) bool, hostCalls []string) {
	t.Helper()
	r := &runner{ctx: context.Background(), out: io.Discard}
	a := mustVal(newApp(pkg, name, id, title, ""))(t)
	a.Renderer, a.Extensions = "native", mustVal(discoverExtensions(r, a.PkgPath))(t)
	if !bindingEnabled(a) || !slices.Equal(a.iosBindPackages(), []string{pkg, iosFileBinding, binding}) {
		t.Fatalf("bindings = %v", a.iosBindPackages())
	}
	dir := filepath.Join(t.TempDir(), "host")
	sources := mustVal(prepareIOSHost(r, a.forIOS(), dir))(t)
	assertContainsAll(t, "host", mustReadStr(t, sources[0]), hostCalls...)
	assertContainsAll(t, "catalog", mustReadStr(t, filepath.Join(dir, "renderer", "GofastrCompiledExtensions.swift")), "MobileComponentExtensions.install(["+factory+"])")
	a.Renderer = "webview"
	if !slices.Equal(a.iosBindPackages(), []string{pkg}) || bindingEnabled(a) {
		t.Fatalf("webview bindings = %v", a.iosBindPackages())
	}
}

func TestIOSCaptureExtensionPackaging(t *testing.T) {
	assertIOSExtensionPackaging(t, captureApp, "capturenative", "dev.gofastr.capturenative", "Capture", captureBinding, "GofastrCaptureComponent.self", func(a app) bool { return a.IOSCaptureBinding() },
		[]string{"CapturebindAttach(", "CapturebindIOSPending(", "CapturebindIOSRecordingPath(", "CapturebindIOSEvent("})
}

func TestIOSRTCExtensionPackaging(t *testing.T) {
	t.Parallel()
	assertIOSExtensionPackaging(t, rtcPkg, "rtcapp", "dev.gofastr.rtcapp", "RTCStage", rtcBinding, "GofastrRTCComponent.self", func(a app) bool { return a.IOSRTCBinding() },
		[]string{"GofastrRTCComponent.bridge = IOSRTCBridge(", "RtcbindConnect($0)", "RtcbindSend($0, $1)", "RtcbindPoll($0)", "RtcbindClose($0)"})
}

func TestIOSBlockEditorExtensionPackaging(t *testing.T) {
	t.Parallel()
	assertIOSExtensionPackaging(t, blockEditorPkg, "blockeditorapp", "dev.gofastr.blockeditorapp", "BlockEditor", blockEditorBinding, "GofastrBlockEditorComponent.self", func(a app) bool { return a.IOSBlockEditorBinding() },
		[]string{"GofastrBlockEditorComponent.bridge = IOSBlockEditorBridge(", "BlockeditorbindSave($0, $1, $2, $3)", "BlockeditorbindLeave($0, $1, $2, $3)", "BlockeditorbindCancel($0)",
			"BlockeditorbindLoadPicture(session, request, address, &failure)", "BlockeditorbindUploadPicture($0, $1, $2, $3)", "BlockeditorbindCancelPicture($0, $1)"})
}

func TestIOSCaptureGomobileBindCommand(t *testing.T) {
	a := mustVal(newApp(captureApp, "capturenative", "dev.gofastr.capturenative", "Capture", ""))(t)
	a.Renderer = "native"
	var output bytes.Buffer
	r := &runner{ctx: context.Background(), out: &output}
	a.Extensions = mustVal(discoverExtensions(r, a.PkgPath))(t)
	r.dryRun = true
	out := t.TempDir()
	mustVal(assembleIOSBundle(r, a.forIOS(), out, simulatorTarget(a.MinOS), nil, false, nil))(t)
	prefix, pkgs := "    $ "+shellQuote(filepath.Join(out, "work", "bin", "gomobile"))+" bind ", captureApp+" "+iosFileBinding+" "+captureBinding
	for line := range strings.SplitSeq(output.String(), "\n") {
		if strings.HasPrefix(line, prefix) {
			if !strings.HasSuffix(line, " "+pkgs) {
				t.Fatalf("got %q want %q", line, pkgs)
			}
			return
		}
	}
	t.Fatalf("missing gomobile bind:\n%s", &output)
}

func requireIOSDeviceSDK(t *testing.T) {
	t.Helper()
	if testing.Short() || runtime.GOOS != "darwin" {
		t.Skip("requires macOS with Xcode and the iOS device SDK")
	}
	if out, err := exec.Command("xcrun", "--sdk", "iphoneos", "--show-sdk-path").CombinedOutput(); err != nil {
		t.Skipf("iOS device SDK unavailable: %v\n%s", err, out)
	}
}

func TestIOSCaptureCompilesAgainstSDKAndGeneratedBindings(t *testing.T) {
	requireIOSDeviceSDK(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var output bytes.Buffer
	a := mustVal(newApp(captureApp, "capturenative", "dev.gofastr.capturenative", "Capture", ""))(t)
	a.Renderer, a.CameraUsage, a.MicrophoneUsage, a.Location, a.LocationUsage = "native", "Record video when you tap Start.", "Record sound with your video.", true, "Attach location to your recording."
	bundle := mustVal(buildIOSFor(&runner{ctx: ctx, out: &output}, a, t.TempDir(), deviceTarget(a.MinOS), nil, false))(t)
	plist := mustReadStr(t, filepath.Join(bundle, "Info.plist"))
	assertContainsAll(t, "plist", plist, "<key>NSCameraUsageDescription</key>", "<key>NSMicrophoneUsageDescription</key>", "<key>NSLocationWhenInUseUsageDescription</key>")
	assertNotContainsAny(t, "plist", plist, "NSLocationAlways", "UIBackgroundModes")
}

func TestIOSCameraPurposeInGeneratedHost(t *testing.T) {
	r := &runner{ctx: context.Background(), out: io.Discard}
	capExts := mustVal(discoverExtensions(r, captureApp))(t)
	customHost := filepath.Join(t.TempDir(), "App.swift")
	mustWrite(t, customHost, "import UIKit\n")
	for _, tc := range []struct {
		name, renderer, host, usage, want string
		capture                           bool
	}{
		{"UIKit default", "native", "", defaultCameraUsage, "Use the camera when you choose to take a photo, scan a code, or place an AR anchor.", false},
		{"capture binding", "native", "", defaultCameraUsage, "Use the camera when you choose to take a photo, record video, scan a code, or place an AR anchor.", true},
		{"explicit usage", "native", "", "Scan your ticket.", "Scan your ticket.", true},
		{"empty usage", "native", "", "", "", true},
		{"custom host", "native", customHost, defaultCameraUsage, defaultCameraUsage, false},
		{"WebView", "webview", "", defaultCameraUsage, defaultCameraUsage, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := notesApp(t).forIOS()
			a.Renderer, a.HostTemplate, a.CameraUsage = tc.renderer, tc.host, tc.usage
			if tc.capture {
				a.Extensions = capExts
			}
			out := t.TempDir()
			mustVal(prepareIOSHost(r, a, out))(t)
			plist := mustReadStr(t, filepath.Join(out, "Info.plist"))
			_, val, ok := strings.Cut(plist, "<key>NSCameraUsageDescription</key>")
			if ok != (tc.want != "") || (ok && !strings.HasPrefix(strings.TrimSpace(val), "<string>"+tc.want+"</string>")) {
				t.Fatalf("camera purpose mismatch:\n%s", plist)
			}
		})
	}
}

func TestIOSARCompilesAgainstDeviceSDKAndGoBindings(t *testing.T) {
	requireIOSDeviceSDK(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var output bytes.Buffer
	a := mustVal(newApp("github.com/DonaldMurillo/gofastr-native/examples/ar/arnative", "arnative", "dev.gofastr.arnative", "Local AR", ""))(t)
	a.Renderer = "native"
	bundle := mustVal(buildIOSFor(&runner{ctx: ctx, out: &output}, a, t.TempDir(), deviceTarget(a.MinOS), nil, false))(t)
	assertContainsAll(t, "plist", mustReadStr(t, filepath.Join(bundle, "Info.plist")), "<key>NSCameraUsageDescription</key>", "place an AR anchor")
}

func TestIOSPhotoLibraryPurposeInGeneratedHost(t *testing.T) {
	const pkg = "github.com/DonaldMurillo/gofastr-native/extension/medialibrary"
	r := &runner{ctx: context.Background(), out: io.Discard}
	exts := mustVal(discoverExtensions(r, pkg))(t)
	for _, tc := range []struct{ name, opt, want string }{
		{"picker only", "", ""}, {"blank", "--photo-library-usage=  ", ""},
		{"browse", "--photo-library-usage=  Browse <albums> & photos.  ", "Browse &lt;albums&gt; &amp; photos."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"--platform", "ios-sim", "--renderer", "native", "--pkg", pkg}
			if tc.opt != "" {
				args = append(args, tc.opt)
			}
			a := resolveBuildApp(t, args...)
			a.Extensions = exts
			out := t.TempDir()
			mustVal(prepareIOSHost(r, a.forIOS(), out))(t)
			assertContainsAll(t, "catalog", mustReadStr(t, filepath.Join(out, "renderer", "GofastrCompiledExtensions.swift")), "GofastrMediaLibrary.self")
			plist := mustRead(t, filepath.Join(out, "Info.plist"))
			wellFormed(t, "Info.plist", plist)
			_, val, ok := strings.Cut(string(plist), "<key>NSPhotoLibraryUsageDescription</key>")
			if ok != (tc.want != "") || (ok && !strings.HasPrefix(strings.TrimSpace(val), "<string>"+tc.want+"</string>")) {
				t.Fatalf("unexpected purpose:\n%s", plist)
			}
		})
	}
}

func TestIOSPhotoLibraryPurposeValidation(t *testing.T) {
	for _, p := range []string{strings.Repeat("x", 513), "bad\npurpose", string([]byte{0xff})} {
		assertCLI(t, 2, "--photo-library-usage", "build", "--platform", "ios-device", "--pkg", nativePkg, "--photo-library-usage", p, "--dry-run")
	}
}

func TestIOSNFCFlagsEntitlementsAndProvisioning(t *testing.T) {
	for _, args := range [][]string{
		{"doctor", "--platform", "ios-sim", "--ios-nfc"},
		{"doctor", "--platform", "ios-sim", "--ios-nfc-usage", "Scan NFC tags."},
		{"build", "--platform", "android-emu", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc", "--ios-nfc-usage", "Scan NFC tags.", "--dry-run"},
		{"build", "--platform", "ios-sim", "--renderer", "webview", "--pkg", nativePkg, "--ios-nfc", "--ios-nfc-usage", "Scan NFC tags.", "--dry-run"},
		{"build", "--platform", "macos", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc", "--ios-nfc-usage", "Scan NFC tags.", "--dry-run"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc", "--dry-run"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc", "--ios-nfc-usage", "   ", "--dry-run"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc-usage", "Scan NFC tags.", "--dry-run"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc", "--ios-nfc-usage", "Scan\ntags", "--dry-run"},
		{"build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc", "--ios-nfc-usage", strings.Repeat("x", 513), "--dry-run"},
	} {
		assertCLI(t, 2, "--ios-nfc", args...)
	}

	stdout, _ := assertCLI(t, 0, "", "build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--ios-nfc", "--ios-nfc-usage", "Scan NFC badges & passes.", "--out", t.TempDir(), "--dry-run")
	assertContainsAll(t, "dry-run plan", stdout, "-Xlinker -weak_framework -Xlinker CoreNFC", "SimulatorLinked.entitlements")

	plain := nativeApp(t).forIOS()
	assertNotContainsAny(t, "plain plist", renderIOSPlist(t, plain), "GofastrNFC", "NFCReaderUsageDescription")
	plainEnt := mustVal(provision.ParseEntitlements(renderAndroidTemplate(t, "templates/ios/DeviceFeatures.entitlements.tmpl", plain)))(t)
	if _, ok := plainEnt[provision.EntNFCReaderSessionFormats]; ok {
		t.Fatal("default entitlements included NFC formats")
	}

	enabled := plain
	enabled.IOSNFC, enabled.IOSNFCUsage = true, "Scan <badges> & tags."
	enabled.Extensions = []compiledExtension{plistExtension(t, "example.nfc/v1", nil, map[string]string{"NFCReaderUsageDescription": "Extension text."})}
	merged, _ := mergeIOSExtensionPlist(enabled)
	plist := renderIOSPlist(t, merged)
	assertContainsAll(t, "nfc plist", plist, "<key>GofastrNFC</key><true/>", "<key>NFCReaderUsageDescription</key><string>Scan &lt;badges&gt; &amp; tags.</string>")
	if strings.Count(plist, "<key>NFCReaderUsageDescription</key>") != 1 {
		t.Fatalf("duplicate NFCReaderUsageDescription in plist:\n%s", plist)
	}
	ent := mustVal(provision.ParseEntitlements(renderAndroidTemplate(t, "templates/ios/DeviceFeatures.entitlements.tmpl", enabled)))(t)
	if got, _ := ent[provision.EntNFCReaderSessionFormats].([]string); !slices.Equal(got, []string{"TAG"}) {
		t.Fatalf("nfc entitlement = %v, want [TAG]: App Store Connect rejects NDEF", got)
	}
	if !slices.Contains(newReleaseReport(enabled, "ios-sim").Features, "ios-nfc") {
		t.Fatal("release report omitted ios-nfc feature")
	}

	const id = "dev.gofastr.notes.nfc"
	prof, path := newFakeProfile(id), filepath.Join(t.TempDir(), "nfc.mobileprovision")
	mustWrite(t, path, "cms")
	injectProfileDecoder(t, func(_ *runner, _ string) ([]byte, error) { return prof.xml(), nil })
	deviceArgs := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run", "--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", prof.sha1(), "--provisioning-profile", path, "--ios-nfc", "--ios-nfc-usage", "Scan NFC tags."}
	for _, tc := range []struct {
		name     string
		grants   []string
		wantOK   bool
		wantText string
	}{
		{"missing", nil, false, provision.EntNFCReaderSessionFormats + " TAG not granted"},
		{"ndef only", []string{"NDEF"}, false, provision.EntNFCReaderSessionFormats + " TAG not granted"},
		{"tag", []string{"TAG"}, true, ""},
		{"ndef and tag", []string{"NDEF", "TAG"}, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prof.nfcFormats = tc.grants
			if code, _, stderr := runCLI(t, deviceArgs...); (code == 0) != tc.wantOK || (!tc.wantOK && !strings.Contains(stderr, tc.wantText)) {
				t.Fatalf("exit %d %s", code, stderr)
			}
		})
	}
	prof.nfcFormats, prof.appID = []string{"TAG"}, testTeam+".*"
	if code, _, stderr := runCLI(t, deviceArgs...); code == 0 || !strings.Contains(stderr, "use an explicit App ID") {
		t.Fatalf("wildcard profile accepted for ios-nfc: %d %s", code, stderr)
	}
}
