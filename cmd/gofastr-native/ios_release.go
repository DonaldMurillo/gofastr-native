package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/projectfs"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/provision"
	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/report"
	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

type deviceBundle struct {
	label, id, profilePath string
	keychain               bool
	profile                *provision.ProvisioningProfile
	entitlements           provision.EntitlementSet
}

type deviceSigner struct {
	identity, keychain, work string
	appStore                 bool
	bundles                  map[string]*deviceBundle
	order                    []string
}

func (s *deviceSigner) sign(r *runner, label, bundleID, bundle string) error {
	b := s.bundles[bundleID]
	if b == nil {
		return fmt.Errorf("no provisioning profile configured for %s", bundleID)
	}
	if err := r.do("embed the "+label+" provisioning profile as embedded.mobileprovision", func() error {
		return projectfs.CopyFileOwnerOnly(b.profilePath, filepath.Join(bundle, "embedded.mobileprovision"))
	}); err != nil {
		return err
	}
	entitlements := filepath.Join(s.work, "ios-device", strings.ReplaceAll(label, " ", "-")+".entitlements")
	if err := r.do("write the "+label+" entitlements", func() error {
		if b.entitlements == nil {
			return errors.New("entitlements were not generated")
		}
		return writeSource(entitlements, b.entitlements.Plist())
	}); err != nil {
		return err
	}
	args := []string{"--force", "--sign", s.identity}
	if s.keychain != "" {
		args = append(args, "--keychain", s.keychain)
	}
	args = append(args, "--entitlements", entitlements, "--generate-entitlement-der", "--timestamp=none", bundle)
	return r.run("sign the "+label+" with the owner identity", "codesign", args...)
}

func (a app) applyIOSNFCEntitlement(bundleID string, entitlements provision.EntitlementSet) {
	if bundleID == a.ID && a.IOSNFC {
		entitlements[provision.EntNFCReaderSessionFormats] = []string{"TAG"} // App Store Connect rejects "NDEF"
	}
}

func buildIOSDevice(r *runner, a app, out string, o releaseOptions) (string, error) {
	a = a.forIOS()
	if !r.dryRun && runtime.GOOS != "darwin" {
		return "", errors.New("--platform ios-device needs macOS with Xcode; use --dry-run to print the plan here")
	}
	s := o.ios
	if err := prepareIOSDeviceBuild(r, &a, out, s); err != nil {
		return "", err
	}
	signer := &deviceSigner{identity: s.identity, keychain: s.keychain, work: filepath.Join(out, "work"), bundles: map[string]*deviceBundle{}}
	add := func(label, id, profile string, keychain bool) {
		signer.bundles[id] = &deviceBundle{label: label, id: id, profilePath: profile, keychain: keychain}
		signer.order = append(signer.order, id)
	}
	if a.ReceiveShares {
		add("Share extension", a.ID+".Share", s.shareProfile, false)
	}
	if a.hasIOSWidgetExtension() {
		add("Widget extension", a.ID+".Widget", s.widgetProfile, false)
	}
	add("app", a.ID, s.appProfile, a.SecureStorage)

	identity, err := resolveSigningIdentity(r, s)
	if err != nil {
		return "", err
	}
	signer.identity = identity
	wantKind := map[bool]string{true: provision.ProfileAdHoc, false: provision.ProfileDevelopment}[o.release()]
	rep := newReleaseReport(a, "ios-device")
	rep.IOS = &report.ReportIOS{TeamID: s.teamID, MinimumOS: a.MinOS, Entitlements: map[string]map[string]any{}}
	if sha1HexRe.MatchString(identity) {
		rep.IOS.CertificateSHA1 = identity
	}
	decode := !r.dryRun || profileDecoderInjected
	exact := a.AppGroup != "" || a.ReceiveShares || a.Widgets || a.Push || a.IOSNFC
	distributionKind := ""
	for _, id := range signer.order {
		b := signer.bundles[id]
		if !decode {
			fmt.Fprintf(r.out, "    NOT CHECKED: %s provisioning profile kind, team, expiry, App ID, groups and certificate (dry run)\n", b.label)
			continue
		}
		content, err := decodeProvisioningProfile(r, b.profilePath)
		if err != nil {
			return "", fmt.Errorf("decode the %s provisioning profile: %w", b.label, err)
		}
		profile, err := provision.ParseProvisioningProfile(content)
		if err != nil {
			return "", fmt.Errorf("%s provisioning profile: %w", b.label, err)
		}
		associatedDomains := id == a.ID && len(a.IOSAssociatedDomains()) != 0
		req := provision.ProfileRequirement{BundleID: id, TeamID: s.teamID, AppGroup: a.AppGroup, WantKind: wantKind, Exact: exact || associatedDomains, Keychain: b.keychain}
		if sha1HexRe.MatchString(identity) {
			req.IdentitySHA1 = identity
		}
		if err := profile.Check(req, time.Now()); err != nil {
			return "", err
		}
		kind := profile.Kind()
		if distributionKind == "" {
			distributionKind = kind
		} else if kind != distributionKind {
			return "", fmt.Errorf("all provisioning profiles in one build must have the same kind (got %s and %s)", distributionKind, kind)
		}
		b.profile = &profile
		b.entitlements = provision.DeviceEntitlements(profile, id, s.teamID, a.AppGroup, b.keychain)
		if id == a.ID && a.SignInWithApple {
			b.entitlements[provision.EntSignInWithApple] = []string{"Default"}
		}
		a.applyIOSNFCEntitlement(id, b.entitlements)
		if associatedDomains {
			b.entitlements[provision.EntAssociatedDomains] = a.IOSAssociatedDomains()
		}
		if id == a.ID && a.Push {
			if env := profile.APSEnvironment; env != "development" && env != "production" {
				return "", errors.New("push requires a provisioning profile with aps-environment")
			} else {
				b.entitlements["aps-environment"] = env
			}
		}
		if id != a.ID {
			if _, leaked := b.entitlements[provision.EntKeychainGroups]; leaked {
				return "", fmt.Errorf("%s would carry keychain-access-groups; extensions must never share the app's private Keychain group", id)
			}
		}
		if err := b.entitlements.AllowedBy(profile); err != nil {
			return "", fmt.Errorf("%s entitlements exceed its profile: %w", b.label, err)
		}
		rep.IOS.Profiles = append(rep.IOS.Profiles, report.ReportIOSProfile{Bundle: id, UUID: profile.UUID, Name: profile.Name, Kind: kind, Expiry: profile.Expiry.UTC().Format(time.RFC3339)})
		rep.IOS.Entitlements[id] = b.entitlements
		rep.Check(b.label+" profile kind, team, expiry, App ID, groups and certificate", nil, kind)
	}
	if distributionKind == provision.ProfileAppStore {
		if s.forRun {
			return "", errors.New("App Store builds install only through TestFlight or App Store Connect; use build --platform ios-device instead of run")
		}
		if a.Icon == "" {
			return "", errors.New("App Store builds require --icon <1024x1024 opaque PNG> so actool can compile Assets.car")
		}
		signer.appStore = true
	}

	if a.IOSBuildMetadata, err = resolveIOSBuildMetadata(r, "iphoneos"); err != nil {
		return "", err
	}
	appDir, err := buildIOSFor(r, a, out, deviceTarget(a.MinOS), signer, o.release())
	if err != nil {
		return "", err
	}
	if err := verifyDeviceApp(r, a, appDir, signer, rep); err != nil {
		return "", err
	}
	ipa := filepath.Join(out, a.Exe+".ipa")
	executables := []string{a.Exe}
	for _, id := range signer.order {
		if id != a.ID {
			name := strings.TrimPrefix(id, a.ID+".")
			executables = append(executables, path.Join("PlugIns", name+".appex", name))
		}
	}
	if err := r.do("package "+ipa, func() error {
		if err := packIPA(appDir, ipa, executables); err != nil {
			return err
		}
		return rep.AddArtifact(ipa)
	}); err != nil {
		return "", err
	}
	if signer.appStore {
		rep.NotRun("upload to App Store Connect", "validate and upload with xcrun altool or Apple Transporter")
	} else {
		rep.NotRun("install and launch on a registered iPhone", "run --platform ios-device --device <id>, then check the app by hand")
	}
	if a.ReceiveShares || a.hasIOSWidgetExtension() {
		rep.NotRun("share extension, widget, and Live Activity on device", "manual device gate")
	}
	if a.SecureStorage {
		rep.NotRun("Keychain isolation on device (extension cannot read the app's item)", "manual device gate")
	}
	if err := r.do("write "+report.ReportName, func() error {
		rep.PrintChecks(r.out)
		if !o.release() {
			return nil
		}
		return rep.Write(out, time.Now())
	}); err != nil {
		return "", err
	}
	if signer.appStore {
		fmt.Fprintf(r.out, "\nApp Store IPA ready. Validate or upload with Apple Transporter or xcrun altool:\n  xcrun altool --validate-app -f %s -t ios --apiKey <KEY_ID> --apiIssuer <ISSUER_ID>\n  xcrun altool --upload-app -f %s -t ios --apiKey <KEY_ID> --apiIssuer <ISSUER_ID>\n", shellQuote(ipa), shellQuote(ipa))
	}
	return ipa, nil
}

func prepareIOSDeviceBuild(r *runner, a *app, out string, s iosSigning) error {
	if err := removeStale(r, out, a.Exe+".ipa"); err != nil {
		return err
	}
	if a.IOSAppIntents == "" {
		return nil
	}
	if r.dryRun {
		if !a.hasIOSWidgetExtension() && s.widgetProfile != "" {
			a.IOSControls = true
		}
		return nil
	}
	if _, err := loadIOSAppIntents(r, a); err != nil {
		return err
	}
	if a.IOSControls && s.widgetProfile == "" {
		return fmt.Errorf("--ios-app-intents declares controls for %s.Widget and requires --widget-provisioning-profile", a.ID)
	}
	if !a.hasIOSWidgetExtension() && s.widgetProfile != "" {
		return errors.New("--widget-provisioning-profile requires --widgets, --live-activities, or --ios-app-intents with controls")
	}
	return nil
}

func resolveSigningIdentity(r *runner, s iosSigning) (string, error) {
	if sha1HexRe.MatchString(s.identity) {
		return strings.ToUpper(s.identity), nil
	}
	args := []string{"find-identity", "-v", "-p", "codesigning"}
	if s.keychain != "" {
		args = append(args, s.keychain)
	}
	listing, err := r.output("find the codesigning identity "+s.identity, "", "security", args...)
	if err != nil {
		return "", err
	}
	if r.dryRun {
		fmt.Fprintln(r.out, "    NOT CHECKED: identity name resolves to exactly one certificate (dry run)")
		return s.identity, nil
	}
	return provision.ParseFindIdentity(listing, s.identity)
}

func verifyDeviceApp(r *runner, a app, appDir string, signer *deviceSigner, rep *report.ReleaseReport) error {
	if err := r.run("verify the signature", "codesign", "--verify", "--deep", "--strict", appDir); err != nil {
		return err
	}
	rep.Check("codesign --verify --deep --strict", nil, "")
	for _, id := range signer.order {
		b, bundle := signer.bundles[id], appDir
		if id != a.ID {
			bundle = filepath.Join(appDir, "PlugIns", strings.TrimPrefix(id, a.ID+".")+".appex")
		}
		dumped, err := r.outputBytes("read the signed "+b.label+" entitlements", nil, "codesign", "-d", "--entitlements", "-", "--xml", bundle)
		if err != nil {
			return err
		}
		if r.dryRun {
			continue
		}
		got, err := provision.ParseEntitlements(dumped)
		if err != nil {
			return fmt.Errorf("%s: %w", b.label, err)
		}
		if !got.Equal(b.entitlements) {
			return fmt.Errorf("the signed %s carries entitlements %v, want %v", b.label, got, b.entitlements)
		}
		rep.Check(b.label+" signed entitlements equal the generated set", nil, "")
	}
	if r.dryRun {
		rep.NotRun("doctor inspection of the signed app", "dry run")
		if signer.appStore {
			rep.NotRun("App Store bundle checks (Assets.car, PrivacyInfo.xcprivacy, DT* metadata)", "dry run")
		}
		return nil
	}
	var devices []devicekit.Device
	if appBundle := signer.bundles[a.ID]; appBundle.profile != nil {
		for _, udid := range appBundle.profile.Devices {
			devices = append(devices, devicekit.Device{UDID: udid})
		}
	}
	execute := func(name string, args ...string) ([]byte, error) {
		if name == "codesign" {
			return r.combinedOutputBytes("self-check: "+name, name, args...)
		}
		return r.outputBytes("self-check: "+name, nil, name, args...)
	}
	for _, c := range inspectDeviceApp(deviceDoctorOptions{app: appDir, scheme: a.URLScheme, allowAppStore: signer.appStore}, map[string]bool{}, devices, execute, time.Now()) {
		var err error
		if !c.ok {
			err = fmt.Errorf("%s (fix: %s)", c.got, c.fix)
		}
		rep.Check("doctor: "+c.name, err, "")
		if err != nil {
			return fmt.Errorf("self-check %s failed: %w", c.name, err)
		}
	}
	if signer.appStore {
		if err := verifyAppStoreBundle(appDir, rep); err != nil {
			return fmt.Errorf("App Store bundle check failed: %w", err)
		}
	}
	return nil
}

func packIPA(appDir, ipa string, executables []string) error {
	root := "Payload/" + filepath.Base(appDir)
	type item struct {
		name, src string
		dir       bool
		mode      fs.FileMode
	}
	items := []item{{name: "Payload/", dir: true}, {name: root + "/", dir: true}}
	err := filepath.WalkDir(appDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == appDir {
			return err
		}
		rel, err := filepath.Rel(appDir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symlink; the IPA packer refuses links", rel)
		case info.IsDir():
			items = append(items, item{name: root + "/" + rel + "/", dir: true})
		case info.Mode().IsRegular():
			mode := fs.FileMode(0o644)
			if slices.Contains(executables, rel) || info.Mode()&0o111 != 0 {
				mode = 0o755
			}
			items = append(items, item{name: root + "/" + rel, src: p, mode: mode})
		default:
			return fmt.Errorf("%s is not a regular file or directory", rel)
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].name < items[j].name })
	tmp := ipa + ".partial"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	fail := func(err error) error { f.Close(); os.Remove(tmp); return err }
	zw := zip.NewWriter(f)
	stamp := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, it := range items {
		h := &zip.FileHeader{Name: it.name, Modified: stamp}
		if it.dir {
			h.SetMode(fs.ModeDir | 0o755)
			if _, err := zw.CreateHeader(h); err != nil {
				return fail(err)
			}
			continue
		}
		h.Method = zip.Deflate
		h.SetMode(it.mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			return fail(err)
		}
		src, err := os.Open(it.src)
		if err != nil {
			return fail(err)
		}
		_, err = io.Copy(w, io.LimitReader(src, 2<<30))
		src.Close()
		if err != nil {
			return fail(err)
		}
	}
	if err := zw.Close(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, ipa)
}

func runIOSDevice(r *runner, a app, ipa string, opts runOpts) error {
	appDir, device := filepath.Join(filepath.Dir(ipa), a.Exe+".app"), opts.device
	if !r.dryRun {
		devices, err := readDeviceReport(func(name string, args ...string) ([]byte, error) {
			return r.outputBytes("read-only: "+name, nil, name, args...)
		})
		if err != nil {
			return fmt.Errorf("list devices: %w", err)
		}
		if !slices.ContainsFunc(devices, func(d devicekit.Device) bool { return installableDevice(d, device) }) {
			return fmt.Errorf("device %q is not a paired physical iPhone with Developer Mode on (check: gofastr-native doctor --platform ios-device --device %s)", device, device)
		}
	}
	check := shellJoin("xcrun", []string{"devicectl", "device", "info", "apps", "--device", device, "--bundle-id", a.ID})
	dir := ""
	if !r.dryRun {
		var err error
		if dir, err = os.MkdirTemp("", "gofastr-install-"); err != nil {
			return err
		}
		defer os.RemoveAll(dir)
	}
	report := filepath.Join(dir, "install.json")
	runErr := r.run("install the app on "+device, "xcrun", "devicectl", "device", "install", "app", "--device", device, "--json-output", report, appDir)
	if !r.dryRun {
		outcome := ""
		if content, err := os.ReadFile(report); err == nil {
			var parsed struct {
				Info struct {
					Outcome string `json:"outcome"`
				} `json:"info"`
			}
			if json.Unmarshal(content, &parsed) == nil {
				outcome = parsed.Info.Outcome
			}
		}
		switch {
		case outcome == "success" && runErr == nil:
		case outcome == "":
			fmt.Fprintf(r.out, "UNKNOWN: the install outcome is unclear (%v). Not retrying. Check it with:\n    %s\n", runErr, check)
			return errors.New("install outcome UNKNOWN")
		default:
			return fmt.Errorf("install failed (outcome %q): %v", outcome, runErr)
		}
	}
	if err := r.run("launch the app", "xcrun", "devicectl", "device", "process", "launch", "--device", device, a.ID); err != nil {
		return err
	}
	fmt.Fprintf(r.out, "\nRunning on device %s.\n  Installed apps: %s\n", device, check)
	return nil
}
