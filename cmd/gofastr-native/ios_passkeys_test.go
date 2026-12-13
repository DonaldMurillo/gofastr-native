package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestIOSPasskeysRPIDFlag(t *testing.T) {
	got, err := parseIOSPasskeysRPIDs("example.com, auth.example.com, example.com, xn--bcher-kva.example")
	want := []string{"example.com", "auth.example.com", "xn--bcher-kva.example"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("parseIOSPasskeysRPIDs valid = %v, %v; want %v", got, err, want)
	}
	gotRepeated, err := parseIOSPasskeysRPIDValues([]string{"example.com", "auth.example.com, example.com", "xn--bcher-kva.example"})
	if err != nil || !slices.Equal(gotRepeated, want) {
		t.Fatalf("parseIOSPasskeysRPIDValues repeated = %v, %v; want %v", gotRepeated, err, want)
	}
	if empty, err := parseIOSPasskeysRPIDs(""); err != nil || len(empty) != 0 {
		t.Fatalf("parseIOSPasskeysRPIDs empty = %v, %v; want nil, nil", empty, err)
	}
	longLabel := strings.Repeat("a", 64) + ".example.com"
	for _, invalid := range []string{
		" ", "example.com,", ",example.com", "example.com,,auth.example.com",
		"localhost", "sub.localhost", "127.0.0.1", "::1",
		"*.example.com", "https://example.com", "example.com/login", "example.com:443",
		"user@example.com", "Example.com", ".example.com", "example.com.",
		"-example.com", "example-.com", "example.com\n", "example.com\x00",
		"example.123", longLabel,
	} {
		if _, err := parseIOSPasskeysRPIDs(invalid); err == nil {
			t.Errorf("accepted invalid --ios-passkeys-rp-id %q", invalid)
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
		var stdout, stderr bytes.Buffer
		if code := run(context.Background(), args, &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "--ios-passkeys-rp-id") {
			t.Errorf("expected flag error for %v, got %d, %s", args, code, stderr.String())
		}
	}

	// Verify repeated and comma-separated --ios-passkeys-rp-id flags are accepted on native iOS dry-run.
	code, stdout, stderr := runCLI(t, "build", "--platform", "ios-sim", "--renderer", "native", "--pkg", nativePkg, "--dry-run",
		"--ios-passkeys-rp-id", "example.com", "--ios-passkeys-rp-id", "auth.example.com,example.com")
	if code != 0 {
		t.Fatalf("valid --ios-passkeys-rp-id dry-run failed (%d): %s\n%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "__TEXT -Xlinker __entitlements") {
		t.Fatalf("dry-run plan did not link simulator Associated Domains entitlements:\n%s", stdout)
	}
	for _, line := range strings.Split(stdout, "\n") {
		if strings.Contains(line, "codesign ") && strings.Contains(line, "--entitlements") {
			t.Fatalf("the simulator signature must omit Associated Domains entitlements: %s", line)
		}
	}
}

func TestIOSPasskeysEntitlementsMergingAndHostOptIn(t *testing.T) {
	cases := []struct {
		name           string
		renderer       string
		appLinkHosts   []string
		passkeyRPIDs   []string
		wantDomains    []string
		wantSwiftToken string
	}{
		{
			name:     "default native omits passkeys and associated domains",
			renderer: "native",
		},
		{
			name:           "passkeys only",
			renderer:       "native",
			passkeyRPIDs:   []string{"example.com", "auth.example.com"},
			wantDomains:    []string{"webcredentials:example.com", "webcredentials:auth.example.com"},
			wantSwiftToken: `passkeys: MobilePasskeysConfiguration(relyingPartyIDs: ["example.com", "auth.example.com"])`,
		},
		{
			name:         "universal links only",
			renderer:     "native",
			appLinkHosts: []string{"links.example.org", "example.com"},
			wantDomains:  []string{"applinks:links.example.org", "applinks:example.com"},
		},
		{
			name:           "merges applinks and webcredentials deterministically without clobbering",
			renderer:       "native",
			appLinkHosts:   []string{"example.com", "links.example.org", "example.com"},
			passkeyRPIDs:   []string{"example.com", "auth.example.com", "example.com"},
			wantDomains:    []string{"applinks:example.com", "applinks:links.example.org", "webcredentials:example.com", "webcredentials:auth.example.com"},
			wantSwiftToken: `passkeys: MobilePasskeysConfiguration(relyingPartyIDs: ["example.com", "auth.example.com", "example.com"])`,
		},
		{
			name:         "webview never receives webcredentials or passkey host config",
			renderer:     "webview",
			passkeyRPIDs: []string{"example.com"},
			wantDomains:  nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := nativeApp(t).forIOS()
			a.Renderer = tc.renderer
			a.AppLinkHosts = tc.appLinkHosts
			a.IOSPasskeysRPIDs = tc.passkeyRPIDs

			plist, err := render("templates/ios/DeviceFeatures.entitlements.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			entitlements, err := parseEntitlements(plist)
			if err != nil {
				t.Fatal(err)
			}
			gotRaw, present := entitlements[entAssociatedDomains]
			gotDomains, _ := gotRaw.([]string)
			if present != (len(tc.wantDomains) != 0) || !slices.Equal(gotDomains, tc.wantDomains) {
				t.Fatalf("associated-domains = %v (present=%v), want %v", gotDomains, present, tc.wantDomains)
			}

			swift, err := render("templates/ios/App.swift.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			hasConfig := bytes.Contains(swift, []byte("MobilePasskeysConfiguration"))
			wantConfig := tc.wantSwiftToken != ""
			if hasConfig != wantConfig {
				t.Fatalf("host template MobilePasskeysConfiguration = %v, want %v:\n%s", hasConfig, wantConfig, swift)
			}
			if wantConfig && !bytes.Contains(swift, []byte(tc.wantSwiftToken)) {
				t.Fatalf("host template missing %s:\n%s", tc.wantSwiftToken, swift)
			}

			rep := newReleaseReport(a, "ios-sim")
			if slices.Contains(rep.Features, "passkeys") != (len(tc.passkeyRPIDs) != 0) {
				t.Fatalf("release report features = %v, want passkeys=%v", rep.Features, len(tc.passkeyRPIDs) != 0)
			}
		})
	}
}

func TestIOSPasskeysDeviceProfileGrants(t *testing.T) {
	const id = "dev.gofastr.notes.passkeys"
	profile := newFakeProfile(id)
	path := filepath.Join(t.TempDir(), "passkeys.mobileprovision")
	if err := os.WriteFile(path, []byte("cms-wrapped stand-in"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore, injected := decodeProvisioningProfile, profileDecoderInjected
	t.Cleanup(func() { decodeProvisioningProfile, profileDecoderInjected = restore, injected })
	profileDecoderInjected = true
	decodeProvisioningProfile = func(_ *runner, _ string) ([]byte, error) { return profile.xml(), nil }

	args := []string{"build", "--platform", "ios-device", "--pkg", nativePkg, "--renderer", "native", "--dry-run",
		"--id", id, "--out", t.TempDir(), "--team-id", testTeam, "--sign-identity", profile.sha1(),
		"--provisioning-profile", path,
		"--app-link-hosts", "links.example.org",
		"--ios-passkeys-rp-id", "example.com,auth.example.com"}

	for _, tc := range []struct {
		name     string
		grants   []string
		wantOK   bool
		wantText string
	}{
		{
			name:     "missing associated domains",
			grants:   nil,
			wantOK:   false,
			wantText: entAssociatedDomains + " webcredentials:example.com not granted",
		},
		{
			name:     "applinks granted without webcredentials",
			grants:   []string{"applinks:links.example.org"},
			wantOK:   false,
			wantText: entAssociatedDomains + " webcredentials:example.com not granted",
		},
		{
			name:   "exact applinks and webcredentials granted",
			grants: []string{"applinks:links.example.org", "webcredentials:example.com", "webcredentials:auth.example.com"},
			wantOK: true,
		},
		{
			name:   "wildcard associated domains granted",
			grants: []string{"*"},
			wantOK: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile.associatedDomains = tc.grants
			code, _, stderr := runCLI(t, args...)
			if (code == 0) != tc.wantOK {
				t.Fatalf("exit %d, wantOK=%v, stderr=%s", code, tc.wantOK, stderr)
			}
			if !tc.wantOK && !strings.Contains(stderr, tc.wantText) {
				t.Fatalf("stderr = %q, want substring %q", stderr, tc.wantText)
			}
		})
	}

	profile.associatedDomains = []string{"*"}
	profile.appID = testTeam + ".*"
	code, _, stderr := runCLI(t, args...)
	if code == 0 || !strings.Contains(stderr, "use an explicit App ID") {
		t.Fatalf("wildcard App ID with passkeys associated domains: exit %d, %s", code, stderr)
	}
}
