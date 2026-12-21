package main

import (
	"bytes"
	"context"
	"flag"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func writeTestPNG(t *testing.T, path string, w, h int, c color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestParseXcodeVersion(t *testing.T) {
	for _, tc := range []struct {
		in        string
		wantCode  string
		wantBuild string
	}{
		{"Xcode 27.2\nBuild version 27B52\n", "2720", "27B52"},
		{"Xcode 16.2.1\nBuild version 16C5032b\n", "1621", "16C5032b"},
		{"Xcode 15.0\nBuild version 15A240d\n", "1500", "15A240d"},
	} {
		code, build, err := parseXcodeVersion(tc.in)
		if err != nil || code != tc.wantCode || build != tc.wantBuild {
			t.Errorf("parseXcodeVersion(%q) = (%q, %q, %v), want (%q, %q, nil)", tc.in, code, build, err, tc.wantCode, tc.wantBuild)
		}
	}
	for _, bad := range []string{
		"",
		"Xcode 16\nBuild version 16A1\n",
		"Xcode 16.2\n",
		"Xcode 16.10\nBuild version 16A1\n",
	} {
		if _, _, err := parseXcodeVersion(bad); err == nil {
			t.Errorf("parseXcodeVersion(%q) succeeded, want error", bad)
		}
	}
}

func TestCheckIOSIconAndOpaque1024PNG(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "small.png")
	wide := filepath.Join(dir, "wide.png")
	transparent := filepath.Join(dir, "alpha.png")
	ok1024 := filepath.Join(dir, "ok1024.png")
	ok2048 := filepath.Join(dir, "ok2048.png")

	opaquePurple := color.NRGBA{R: 34, G: 24, B: 56, A: 255}
	writeTestPNG(t, small, 512, 512, opaquePurple)
	writeTestPNG(t, wide, 1024, 512, opaquePurple)
	writeTestPNG(t, transparent, 1024, 1024, color.NRGBA{R: 34, G: 24, B: 56, A: 200})
	writeTestPNG(t, ok1024, 1024, 1024, opaquePurple)
	writeTestPNG(t, ok2048, 2048, 2048, opaquePurple)

	if _, err := checkIOSIcon(small); err == nil || !strings.Contains(err.Error(), "1024x1024") {
		t.Fatalf("small icon: got %v", err)
	}
	if _, err := checkIOSIcon(wide); err == nil || !strings.Contains(err.Error(), "1024x1024") {
		t.Fatalf("wide icon: got %v", err)
	}
	if _, err := checkIOSIcon(transparent); err == nil || !strings.Contains(err.Error(), "opaque") {
		t.Fatalf("transparent icon: got %v", err)
	}
	if _, err := checkIOSIcon(ok1024); err != nil {
		t.Fatalf("1024 opaque icon rejected: %v", err)
	}

	for name, src := range map[string]string{"1024": ok1024, "2048": ok2048} {
		dst := filepath.Join(dir, "out-"+name+".png")
		if err := writeOpaque1024PNG(src, dst); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		raw, err := os.ReadFile(dst)
		if err != nil {
			t.Fatal(err)
		}
		// PNG IHDR color type byte at offset 25 must be 2 (TrueColor RGB, no alpha).
		if len(raw) < 26 || raw[25] != 2 {
			t.Fatalf("%s output PNG color type = %d, want 2 (RGB without alpha)", name, raw[25])
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil || cfg.Width != 1024 || cfg.Height != 1024 {
			t.Fatalf("%s output size %dx%d (err=%v), want 1024x1024", name, cfg.Width, cfg.Height, err)
		}
	}
}

func TestMergePlistDict(t *testing.T) {
	a, err := newApp("example.com/app", "demo", "dev.example.demo", "Demo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	a.Icon = "/tmp/icon.png"
	base, err := render("templates/ios/Info.plist.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	partial := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleIcons</key>
	<dict>
		<key>CFBundlePrimaryIcon</key>
		<dict>
			<key>CFBundleIconFiles</key>
			<array>
				<string>AppIcon60x60</string>
			</array>
			<key>CFBundleIconName</key>
			<string>AppIcon</string>
		</dict>
	</dict>
</dict>
</plist>`)
	merged, err := mergePlistDict(base, partial)
	if err != nil {
		t.Fatal(err)
	}
	root, err := plistRoot(merged)
	if err != nil {
		t.Fatal(err)
	}
	if root.field("CFBundleIconName").Text != "AppIcon" {
		t.Fatalf("missing CFBundleIconName in merged plist")
	}
	if root.field("CFBundleIcons").XMLName.Local != "dict" {
		t.Fatalf("missing CFBundleIcons dict in merged plist")
	}
	if _, err := mergePlistDict(merged, partial); err == nil || !strings.Contains(err.Error(), "duplicates") {
		t.Fatalf("duplicate key merge should fail, got %v", err)
	}
}

func TestIOSPrivacyManifestDefaultAndCustom(t *testing.T) {
	a, err := newApp("example.com/app", "demo", "dev.example.demo", "Demo", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	content, err := render("templates/ios/PrivacyInfo.xcprivacy.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plistRoot(content); err != nil {
		t.Fatalf("default privacy manifest invalid XML plist: %v", err)
	}
	text := string(content)
	for _, want := range []string{"NSPrivacyAccessedAPICategoryUserDefaults", "CA92.1", "NSPrivacyAccessedAPICategoryFileTimestamp", "C617.1", "3B52.1", "NSPrivacyAccessedAPICategorySystemBootTime", "35F9.1"} {
		if !strings.Contains(text, want) {
			t.Errorf("default privacy manifest missing %q", want)
		}
	}
	if strings.Contains(text, "1C8F.1") {
		t.Error("default privacy manifest without app-group should not include 1C8F.1")
	}
	a.AppGroup = "group.dev.example.demo"
	withGroup, err := render("templates/ios/PrivacyInfo.xcprivacy.tmpl", a)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withGroup), "1C8F.1") {
		t.Error("privacy manifest with app-group should include 1C8F.1")
	}

	dir := t.TempDir()
	badPath := filepath.Join(dir, "bad.xcprivacy")
	if err := os.WriteFile(badPath, []byte("not xml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkIOSPrivacyManifest(badPath); err == nil {
		t.Fatal("invalid privacy manifest accepted")
	}
	goodPath := filepath.Join(dir, "PrivacyInfo.xcprivacy")
	if err := os.WriteFile(goodPath, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := checkIOSPrivacyManifest(goodPath); err != nil {
		t.Fatalf("valid privacy manifest rejected: %v", err)
	}
}

func TestIOSPackagingFlagValidation(t *testing.T) {
	for _, option := range []string{"--ios-privacy-manifest=PrivacyInfo.xcprivacy", "--ios-non-exempt-encryption"} {
		for _, tc := range []struct {
			command, platform, message string
		}{
			{"build", "android-emu", "applies only to --platform ios-sim or ios-device"},
			{"doctor", "ios-device", "apply only to build and run"},
			{"dev", "ios-sim", "apply only to build and run"},
		} {
			t.Run(tc.command+"/"+option, func(t *testing.T) {
				code, _, stderr := runCLI(t, tc.command, "--platform", tc.platform, "--pkg", nativePkg, "--dry-run", option)
				if code != 2 || !strings.Contains(stderr, tc.message) {
					t.Fatalf("exit %d, stderr=%s", code, stderr)
				}
			})
		}
	}
}

func TestIOSDeviceEncryptionPlist(t *testing.T) {
	for _, tc := range []struct {
		name, option, want string
	}{
		{"default", "", "false"},
		{"opt in", "--ios-non-exempt-encryption", "true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flags := registerBuildFlags(flag.NewFlagSet("build", flag.ContinueOnError))
			args := []string{"--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run"}
			if tc.option != "" {
				args = append(args, tc.option)
			}
			if err := flags.fs.Parse(args); err != nil {
				t.Fatal(err)
			}
			var stderr, stdout bytes.Buffer
			if code := flags.validate("build", &stderr); code != 0 {
				t.Fatal(stderr.String())
			}
			r := &runner{ctx: context.Background(), out: &stdout, dryRun: true}
			a, code := flags.resolveApp(r, &stderr)
			if code != 0 {
				t.Fatal(stderr.String())
			}
			a.applyProfile(releaseOptions{profile: profileRelease, buildNumber: 7}, "ios-device")
			plist, err := render("templates/ios/Info.plist.tmpl", a.forIOS())
			if err != nil {
				t.Fatal(err)
			}
			root, err := plistRoot(plist)
			if err != nil {
				t.Fatal(err)
			}
			if got := root.field("ITSAppUsesNonExemptEncryption").XMLName.Local; got != tc.want {
				t.Errorf("ITSAppUsesNonExemptEncryption = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAppStoreEntitlementsAndInspectProvisioning(t *testing.T) {
	now := time.Now()
	store := newFakeProfile("dev.gofastr.store")
	store.devices = nil
	store.getTaskAllow = false
	store.betaReportsActive = true

	p := parsedFake(t, store)
	if p.kind() != profileAppStore {
		t.Fatalf("kind = %s, want %s", p.kind(), profileAppStore)
	}
	req := profileRequirement{bundleID: "dev.gofastr.store", teamID: testTeam, wantKind: profileAdHoc, identitySHA1: store.sha1()}
	if err := p.check(req, now); err != nil {
		t.Fatalf("App Store profile rejected for release: %v", err)
	}
	ent := deviceEntitlements(p, "dev.gofastr.store", testTeam, "", false)
	if got, ok := ent[entBetaReportsActive].(bool); !ok || !got {
		t.Fatalf("expected beta-reports-active=true in App Store entitlements, got %v", ent)
	}
	if err := ent.allowedBy(p); err != nil {
		t.Fatalf("App Store entitlements rejected by own profile: %v", err)
	}
	withoutBeta := store
	withoutBeta.betaReportsActive = false
	if err := ent.allowedBy(parsedFake(t, withoutBeta)); err == nil || !strings.Contains(err.Error(), "beta-reports-active=true not granted") {
		t.Fatalf("profile without beta-reports-active grant returned %v", err)
	}

	// doctor mode (allowAppStore=false) must refuse direct device install of an App Store profile.
	if _, err := inspectProvisioning(store.xml(), "dev.gofastr.store", testTeam, nil, now); err == nil {
		t.Fatal("doctor inspectProvisioning accepted App Store profile")
	}
	// build self-check mode (allowAppStore=true) must accept a valid App Store profile.
	msg, err := inspectProvisioningMode(store.xml(), "dev.gofastr.store", testTeam, nil, now, true)
	if err != nil || !strings.Contains(msg, "App Store distribution profile") {
		t.Fatalf("inspectProvisioningMode(allowAppStore=true) = (%q, %v)", msg, err)
	}
}

func TestIOSAppStoreDryRunPlan(t *testing.T) {
	const id = "dev.gofastr.notes.storetest"
	const group = "group.dev.gofastr.notes.storetest"
	dir := t.TempDir()
	iconPath := filepath.Join(dir, "appicon.png")
	writeTestPNG(t, iconPath, 1024, 1024, color.NRGBA{R: 18, G: 18, B: 24, A: 255})

	appProf := newFakeProfile(id)
	appProf.devices = nil
	appProf.getTaskAllow = false
	appProf.betaReportsActive = true
	appProf.groups = []string{group}

	shareProf := newFakeProfile(id + ".Share")
	shareProf.cert = appProf.cert
	shareProf.devices = nil
	shareProf.getTaskAllow = false
	shareProf.groups = []string{group}
	shareProf.keychain = nil

	adHocShare := shareProf
	adHocShare.devices = []string{"00008110-000A1B2C3D4E5F60"}

	profiles := map[string]fakeProfile{}
	writeProf := func(name string, f fakeProfile) string {
		p := filepath.Join(dir, name+".mobileprovision")
		if err := os.WriteFile(p, []byte("cms-standin"), 0o600); err != nil {
			t.Fatal(err)
		}
		profiles[p] = f
		return p
	}
	appPath := writeProf("app", appProf)
	sharePath := writeProf("share", shareProf)
	adHocSharePath := writeProf("share-adhoc", adHocShare)

	restore, injected := decodeProvisioningProfile, profileDecoderInjected
	t.Cleanup(func() { decodeProvisioningProfile, profileDecoderInjected = restore, injected })
	profileDecoderInjected = true
	decodeProvisioningProfile = func(_ *runner, path string) ([]byte, error) {
		f, ok := profiles[path]
		if !ok {
			return nil, os.ErrNotExist
		}
		return f.xml(), nil
	}

	// Missing --icon is rejected for App Store profile.
	code, _, stderr := runCLI(t, "build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run",
		"--profile", "release", "--build-number", "7",
		"--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", appProf.sha1(),
		"--provisioning-profile", appPath)
	if code == 0 || !strings.Contains(stderr, "App Store builds require --icon") {
		t.Fatalf("missing icon: exit %d, stderr=%s", code, stderr)
	}

	// `run` is rejected for App Store profile.
	code, _, stderr = runCLI(t, "run", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run",
		"--profile", "release", "--build-number", "7", "--device", "00008110-000A1B2C3D4E5F60",
		"--icon", iconPath,
		"--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", appProf.sha1(),
		"--provisioning-profile", appPath)
	if code == 0 || !strings.Contains(stderr, "TestFlight or App Store Connect") {
		t.Fatalf("run with App Store profile: exit %d, stderr=%s", code, stderr)
	}

	// Mixing App Store app profile with ad-hoc extension profile is rejected.
	code, _, stderr = runCLI(t, "build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run",
		"--profile", "release", "--build-number", "7", "--icon", iconPath,
		"--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", appProf.sha1(),
		"--provisioning-profile", appPath,
		"--receive-shares", "--app-group", group, "--share-provisioning-profile", adHocSharePath)
	if code == 0 || !strings.Contains(stderr, "same kind") {
		t.Fatalf("mixed profile kinds: exit %d, stderr=%s", code, stderr)
	}

	// Complete App Store dry run plans the icon, privacy manifest, SDK metadata, signing, and upload guidance.
	out := t.TempDir()
	args := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run",
		"--profile", "release", "--build-number", "7", "--icon", iconPath,
		"--id", id, "--out", out, "--team-id", testTeam, "--sign-identity", appProf.sha1(),
		"--provisioning-profile", appPath,
		"--receive-shares", "--app-group", group, "--share-provisioning-profile", sharePath}
	code, stdout, stderr := runCLI(t, args...)
	if code != 0 {
		t.Fatalf("App Store dry run failed: exit %d\n%s\n%s", code, stdout, stderr)
	}
	plan := planText(stdout)
	for _, want := range []string{
		"xcodebuild -version",
		"--show-sdk-version",
		"--show-sdk-build-version",
		"xcrun actool",
		"--app-icon AppIcon",
		"PrivacyInfo.xcprivacy",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("App Store plan lacks %q:\n%s", want, plan)
		}
	}
	checkIOSSigningPlan(t, plan, 2, true)

	manifest := filepath.Join(out, "PrivacyInfo.xcprivacy")
	if err := os.WriteFile(manifest, []byte(`<plist version="1.0"><dict/></plist>`), 0o600); err != nil {
		t.Fatal(err)
	}
	insideIcon := filepath.Join(out, "icon.png")
	writeTestPNG(t, insideIcon, 1024, 1024, color.NRGBA{A: 255})
	for _, tc := range []struct{ option, path string }{
		{"--ios-privacy-manifest", manifest},
		{"--icon", insideIcon},
	} {
		code, _, stderr = runCLI(t, append(args, tc.option, tc.path)...)
		if code != 2 || !strings.Contains(stderr, tc.option+" must not live inside --out") {
			t.Fatalf("%s inside --out: exit %d, stderr=%s", tc.option, code, stderr)
		}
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
	meta, err := resolveIOSBuildMetadata(r, "iphoneos")
	if err != nil {
		t.Fatalf("resolveIOSBuildMetadata: %v\n%s", err, log.String())
	}

	a, err := newApp("example.com/storeapp", "storeapp", "dev.example.storeapp", "Store App", "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	a = a.forIOS()
	a.Icon = iconPath
	a.IOSDevice = true
	a.IOSPlatform = "iphoneos"
	a.IOSSupportedPlatform = "iPhoneOS"
	a.IOSBuildMetadata = meta

	appDir := filepath.Join(dir, "Storeapp.app")
	work := filepath.Join(dir, "work")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRendered("templates/ios/Info.plist.tmpl", filepath.Join(appDir, "Info.plist"), a); err != nil {
		t.Fatal(err)
	}
	if err := addIOSIcon(r, a, work, appDir, deviceTarget(a.MinOS)); err != nil {
		t.Fatalf("addIOSIcon: %v\n%s", err, log.String())
	}
	if err := addIOSPrivacyManifest(r, a, appDir); err != nil {
		t.Fatalf("addIOSPrivacyManifest: %v\n%s", err, log.String())
	}
	if out, err := exec.Command("plutil", "-lint", filepath.Join(appDir, "Info.plist")).CombinedOutput(); err != nil {
		t.Fatalf("plutil -lint Info.plist failed: %v\n%s", err, out)
	}
	if out, err := exec.Command("plutil", "-lint", filepath.Join(appDir, "PrivacyInfo.xcprivacy")).CombinedOutput(); err != nil {
		t.Fatalf("plutil -lint PrivacyInfo.xcprivacy failed: %v\n%s", err, out)
	}
	plist, err := os.ReadFile(filepath.Join(appDir, "Info.plist"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := plistRoot(plist)
	if err != nil {
		t.Fatal(err)
	}
	if got := root.field("ITSAppUsesNonExemptEncryption").XMLName.Local; got != "false" {
		t.Errorf("App Store ITSAppUsesNonExemptEncryption = %q, want false", got)
	}
	rep := newReleaseReport(a, "ios-device")
	if err := verifyAppStoreBundle(appDir, rep); err != nil {
		t.Fatalf("verifyAppStoreBundle failed: %v", err)
	}
	if len(rep.Checks) != 3 {
		t.Fatalf("expected 3 App Store bundle checks, got %d: %+v", len(rep.Checks), rep.Checks)
	}
	for _, c := range rep.Checks {
		if c.Status != "PASS" {
			t.Errorf("check %q = %s (%s)", c.Name, c.Status, c.Detail)
		}
	}
}
