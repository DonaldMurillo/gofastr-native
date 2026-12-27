package main

import (
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/devicekit"
)

func signatureTeam(signature string) string {
	for _, line := range strings.Split(signature, "\n") {
		if team, found := strings.CutPrefix(line, "TeamIdentifier="); found && team != "not set" {
			return strings.TrimSpace(team)
		}
	}
	return ""
}

type provisioningNode struct {
	XMLName  xml.Name
	Text     string             `xml:",chardata"`
	Children []provisioningNode `xml:",any"`
}

func (node provisioningNode) field(name string) provisioningNode {
	for i := 0; i+1 < len(node.Children); i += 2 {
		if node.Children[i].XMLName.Local == "key" && node.Children[i].Text == name {
			return node.Children[i+1]
		}
	}
	return provisioningNode{}
}

func (node provisioningNode) strings() []string {
	var out []string
	for _, c := range node.Children {
		if c.XMLName.Local == "string" {
			out = append(out, strings.TrimSpace(c.Text))
		}
	}
	return out
}

func (node provisioningNode) boolean() bool { return node.XMLName.Local == "true" }

func inspectProvisioning(content []byte, bundleID, team string, devices []devicekit.Device, now time.Time) (string, error) {
	return inspectProvisioningMode(content, bundleID, team, devices, now, false)
}

func inspectProvisioningMode(content []byte, bundleID, team string, devices []devicekit.Device, now time.Time, allowAppStore bool) (string, error) {
	profile, err := plistRoot(content)
	if err != nil {
		if len(content) > 4<<20 {
			return "oversized decoded profile", err
		}
		if strings.Contains(err.Error(), "top-level dictionary") {
			return "invalid profile dictionary", errors.New("profile dictionary missing")
		}
		return "invalid profile XML", err
	}
	expiry, err := time.Parse(time.RFC3339, profile.field("ExpirationDate").Text)
	if err != nil || !expiry.After(now) {
		return "expired or missing profile expiration", errors.New("profile expiration invalid")
	}
	entitlements := profile.field("Entitlements")
	application, pattern := entitlements.field("application-identifier").Text, team+"."+bundleID
	matches := application == pattern || strings.HasSuffix(application, ".*") && strings.HasPrefix(pattern, strings.TrimSuffix(application, "*"))
	if team == "" || !matches || entitlements.field("com.apple.developer.team-identifier").Text != team {
		return "profile app/team mismatch", errors.New("profile identity mismatch")
	}
	provisionedDevices := profile.field("ProvisionedDevices").Children
	allDevices, getTaskAllow := profile.field("ProvisionsAllDevices").boolean(), entitlements.field("get-task-allow").boolean()
	if len(provisionedDevices) == 0 && !allDevices {
		if allowAppStore && !getTaskAllow && application == pattern {
			return "unexpired until " + expiry.UTC().Format(time.RFC3339) + "; app/team match; App Store distribution profile", nil
		}
		return "App Store distribution profile (installs only through TestFlight or the App Store)", errors.New("App Store profile cannot install directly on a device")
	}
	for _, allowed := range provisionedDevices {
		for _, device := range devices {
			if allowed.XMLName.Local == "string" && allowed.Text == device.UDID {
				return "unexpired until " + expiry.UTC().Format(time.RFC3339) + "; app/team match; usable device allowed", nil
			}
		}
	}
	return "no selected usable device in profile allowlist", errors.New("device provisioning not established")
}

const (
	profileDevelopment = "development"
	profileAdHoc       = "ad-hoc"
	profileAppStore    = "app-store"
	profileEnterprise  = "enterprise"
)

type provisioningProfile struct {
	APSEnvironment, Name, UUID, Prefix, AppIdentifier, TeamEntitled string
	TeamIDs, Devices, KeychainGroups, AppGroups                     []string
	SignInWithApple, CertSHA1s, AssociatedDomains                   []string
	Expiry                                                          time.Time
	AllDevices, GetTaskAllow, BetaReportsActive                     bool
}

func plistRoot(content []byte) (provisioningNode, error) {
	if len(content) > 4<<20 {
		return provisioningNode{}, errors.New("profile exceeds 4 MiB")
	}
	var plist provisioningNode
	if err := xml.NewDecoder(bytes.NewReader(content)).Decode(&plist); err != nil {
		return provisioningNode{}, fmt.Errorf("invalid plist XML: %w", err)
	}
	if plist.XMLName.Local != "plist" || len(plist.Children) != 1 || plist.Children[0].XMLName.Local != "dict" {
		return provisioningNode{}, errors.New("plist has no top-level dictionary")
	}
	return plist.Children[0], nil
}

func parseProvisioningProfile(content []byte) (provisioningProfile, error) {
	root, err := plistRoot(content)
	if err != nil {
		return provisioningProfile{}, err
	}
	p := provisioningProfile{
		Name:       strings.TrimSpace(root.field("Name").Text),
		UUID:       strings.TrimSpace(root.field("UUID").Text),
		TeamIDs:    root.field("TeamIdentifier").strings(),
		Devices:    root.field("ProvisionedDevices").strings(),
		AllDevices: root.field("ProvisionsAllDevices").boolean(),
	}
	if prefixes := root.field("ApplicationIdentifierPrefix").strings(); len(prefixes) > 0 {
		p.Prefix = prefixes[0]
	}
	if p.Expiry, err = time.Parse(time.RFC3339, strings.TrimSpace(root.field("ExpirationDate").Text)); err != nil {
		return p, errors.New("profile has no valid ExpirationDate")
	}
	ent := root.field("Entitlements")
	p.APSEnvironment = strings.TrimSpace(ent.field("aps-environment").Text)
	p.AppIdentifier = strings.TrimSpace(ent.field("application-identifier").Text)
	p.TeamEntitled = strings.TrimSpace(ent.field("com.apple.developer.team-identifier").Text)
	p.GetTaskAllow, p.BetaReportsActive = ent.field("get-task-allow").boolean(), ent.field(entBetaReportsActive).boolean()
	p.KeychainGroups, p.AppGroups = ent.field("keychain-access-groups").strings(), ent.field("com.apple.security.application-groups").strings()
	p.SignInWithApple, p.AssociatedDomains = ent.field(entSignInWithApple).strings(), ent.field(entAssociatedDomains).strings()
	for _, cert := range root.field("DeveloperCertificates").Children {
		if cert.XMLName.Local != "data" {
			continue
		}
		der, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(cert.Text), ""))
		if err != nil {
			return p, errors.New("profile has an unreadable DeveloperCertificates entry")
		}
		sum := sha1.Sum(der)
		p.CertSHA1s = append(p.CertSHA1s, strings.ToUpper(hex.EncodeToString(sum[:])))
	}
	if p.UUID == "" || p.Prefix == "" || p.AppIdentifier == "" {
		return p, errors.New("profile lacks UUID, ApplicationIdentifierPrefix or application-identifier")
	}
	return p, nil
}

func (p provisioningProfile) kind() string {
	switch {
	case p.AllDevices:
		return profileEnterprise
	case len(p.Devices) == 0:
		return profileAppStore
	case p.GetTaskAllow:
		return profileDevelopment
	default:
		return profileAdHoc
	}
}

type profileRequirement struct {
	bundleID, teamID, appGroup, wantKind, identitySHA1 string
	exact, keychain                                    bool
}

func patternMatches(pattern, value string) bool {
	if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
		return strings.HasPrefix(value, prefix)
	}
	return pattern == value
}

func (p provisioningProfile) check(req profileRequirement, now time.Time) error {
	var problems []string
	switch kind := p.kind(); {
	case kind == profileEnterprise:
		problems = append(problems, "enterprise (ProvisionsAllDevices) profiles are not supported")
	case kind == profileAppStore:
		if req.wantKind != profileAdHoc && req.wantKind != profileAppStore {
			problems = append(problems, "this is an app-store profile; --profile debug needs a development profile")
		}
		if p.GetTaskAllow {
			problems = append(problems, "App Store profile must not grant get-task-allow")
		}
	case kind != req.wantKind:
		want := "--profile debug needs a development profile"
		if req.wantKind == profileAdHoc || req.wantKind == profileAppStore {
			want = "--profile release needs an ad hoc or App Store distribution profile"
		}
		problems = append(problems, fmt.Sprintf("this is a %s profile; %s", kind, want))
	}
	if !slices.Contains(p.TeamIDs, req.teamID) || p.TeamEntitled != req.teamID {
		problems = append(problems, fmt.Sprintf("profile team %v does not match --team-id %s", p.TeamIDs, req.teamID))
	}
	if !now.Before(p.Expiry) {
		problems = append(problems, "profile expired on "+p.Expiry.UTC().Format("2006-01-02"))
	}
	wantApp := p.Prefix + "." + req.bundleID
	requireExact := req.exact || p.kind() == profileAppStore
	switch {
	case strings.HasSuffix(p.AppIdentifier, "*") && requireExact:
		if p.kind() == profileAppStore {
			problems = append(problems, fmt.Sprintf("App Store distribution cannot use a wildcard App ID %s; use an explicit App ID for %s", p.AppIdentifier, req.bundleID))
		} else {
			problems = append(problems, fmt.Sprintf("wildcard App ID %s cannot carry the requested capabilities; use an explicit App ID for %s", p.AppIdentifier, req.bundleID))
		}
	case !patternMatches(p.AppIdentifier, wantApp):
		problems = append(problems, fmt.Sprintf("profile App ID %s does not cover %s", p.AppIdentifier, wantApp))
	}
	if req.appGroup != "" && !slices.Contains(p.AppGroups, req.appGroup) {
		problems = append(problems, fmt.Sprintf("profile does not allow app group %s", req.appGroup))
	}
	if req.keychain && !slices.ContainsFunc(p.KeychainGroups, func(pat string) bool { return patternMatches(pat, wantApp) }) {
		problems = append(problems, "profile keychain-access-groups do not cover "+wantApp)
	}
	if req.identitySHA1 != "" && !slices.Contains(p.CertSHA1s, req.identitySHA1) {
		problems = append(problems, "--sign-identity "+req.identitySHA1+" is not one of the profile's certificates")
	}
	if len(problems) > 0 {
		return fmt.Errorf("%s profile %q: %s", req.bundleID, p.Name, strings.Join(problems, "; "))
	}
	return nil
}

type entitlementSet map[string]any

const (
	entApplicationID     = "application-identifier"
	entTeamID            = "com.apple.developer.team-identifier"
	entGetTaskAllow      = "get-task-allow"
	entBetaReportsActive = "beta-reports-active"
	entKeychainGroups    = "keychain-access-groups"
	entAppGroups         = "com.apple.security.application-groups"
	entSignInWithApple   = "com.apple.developer.applesignin"
	entAssociatedDomains = "com.apple.developer.associated-domains"
)

// deviceEntitlements builds the entitlements for one bundle. Only the app
// gets keychain-access-groups: without it an extension's default
// Keychain group is its own identifier, so it cannot read the app's
// private items.
func deviceEntitlements(p provisioningProfile, bundleID, teamID, appGroup string, keychain bool) entitlementSet {
	e := entitlementSet{entApplicationID: p.Prefix + "." + bundleID, entTeamID: teamID, entGetTaskAllow: p.GetTaskAllow}
	if p.kind() == profileAppStore && p.BetaReportsActive {
		e[entBetaReportsActive] = true
	}
	if keychain {
		e[entKeychainGroups] = []string{p.Prefix + "." + bundleID}
	}
	if appGroup != "" {
		e[entAppGroups] = []string{appGroup}
	}
	return e
}

func (e entitlementSet) allowedBy(p provisioningProfile) error {
	var problems []string
	for _, key := range e.keys() {
		switch v := e[key].(type) {
		case string:
			ok := false
			switch key {
			case "aps-environment":
				ok = v == p.APSEnvironment && (v == "development" || v == "production")
			case entApplicationID:
				ok = patternMatches(p.AppIdentifier, v)
			case entTeamID:
				ok = p.TeamEntitled == v
			default:
				problems = append(problems, key+" is not a known entitlement")
				continue
			}
			if !ok {
				problems = append(problems, key+" "+v+" not granted")
			}
		case bool:
			if key != entGetTaskAllow || v != p.GetTaskAllow {
				if key != entBetaReportsActive || v != p.BetaReportsActive {
					problems = append(problems, fmt.Sprintf("%s=%t not granted", key, v))
				}
			}
		case []string:
			for _, item := range v {
				granted := false
				switch key {
				case entKeychainGroups:
					granted = slices.ContainsFunc(p.KeychainGroups, func(pat string) bool { return patternMatches(pat, item) })
				case entAppGroups:
					granted = slices.Contains(p.AppGroups, item)
				case entSignInWithApple:
					granted = slices.Contains(p.SignInWithApple, item)
				case entAssociatedDomains:
					granted = slices.ContainsFunc(p.AssociatedDomains, func(pat string) bool { return patternMatches(pat, item) })
				}
				if !granted {
					problems = append(problems, key+" "+item+" not granted")
				}
			}
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func (e entitlementSet) keys() []string { return slices.Sorted(maps.Keys(e)) }

func (e entitlementSet) plist() []byte {
	var b bytes.Buffer
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<plist version=\"1.0\">\n<dict>\n")
	for _, key := range e.keys() {
		fmt.Fprintf(&b, "\t<key>%s</key>\n", xmlEscapeString(key))
		switch v := e[key].(type) {
		case string:
			fmt.Fprintf(&b, "\t<string>%s</string>\n", xmlEscapeString(v))
		case bool:
			fmt.Fprintf(&b, "\t<%t/>\n", v)
		case []string:
			b.WriteString("\t<array>\n")
			for _, item := range v {
				fmt.Fprintf(&b, "\t\t<string>%s</string>\n", xmlEscapeString(item))
			}
			b.WriteString("\t</array>\n")
		}
	}
	b.WriteString("</dict>\n</plist>\n")
	return b.Bytes()
}

func parseEntitlements(content []byte) (entitlementSet, error) {
	start := bytes.Index(content, []byte("<?xml"))
	if start < 0 {
		start = bytes.Index(content, []byte("<plist"))
	}
	if start < 0 {
		return nil, errors.New("no entitlements plist in the output")
	}
	root, err := plistRoot(content[start:])
	if err != nil {
		return nil, err
	}
	e := entitlementSet{}
	for i := 0; i+1 < len(root.Children); i += 2 {
		if root.Children[i].XMLName.Local != "key" {
			return nil, errors.New("malformed entitlements dictionary")
		}
		key, val := root.Children[i].Text, root.Children[i+1]
		switch val.XMLName.Local {
		case "string":
			e[key] = val.Text
		case "true", "false":
			e[key] = val.boolean()
		case "array":
			e[key] = val.strings()
		default:
			return nil, fmt.Errorf("entitlement %s has an unsupported %s value", key, val.XMLName.Local)
		}
	}
	return e, nil
}

func (e entitlementSet) equal(other entitlementSet) bool {
	if len(e) != len(other) {
		return false
	}
	for key, v := range e {
		w, ok := other[key]
		if !ok {
			return false
		}
		if vs, ok := v.([]string); ok {
			if ws, ok := w.([]string); !ok || !slices.Equal(vs, ws) {
				return false
			}
		} else if v != w {
			return false
		}
	}
	return true
}

var findIdentityLine = regexp.MustCompile(`^\s*\d+\)\s+([0-9A-Fa-f]{40})\s+"(.*)"\s*$`)

func parseFindIdentity(listing, name string) (string, error) {
	var matches []string
	for _, line := range strings.Split(listing, "\n") {
		if m := findIdentityLine.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil && m[2] == name {
			if sha := strings.ToUpper(m[1]); !slices.Contains(matches, sha) {
				matches = append(matches, sha)
			}
		}
	}
	switch len(matches) {
	case 0:
		return "", fmt.Errorf("no valid codesigning identity named %q (security find-identity -v -p codesigning lists them)", name)
	case 1:
		return matches[0], nil
	}
	return "", fmt.Errorf("%d identities are named %q; pass --sign-identity <SHA-1> instead", len(matches), name)
}

var decodeProvisioningProfile = func(r *runner, profile string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("decoding a provisioning profile needs macOS (security cms)")
	}
	dir, err := os.MkdirTemp("", "gofastr-profile-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	decoded := filepath.Join(dir, "profile.plist")
	if err := r.run("decode "+filepath.Base(profile)+" (read-only)", "security", "cms", "-D", "-i", profile, "-o", decoded); err != nil {
		return nil, err
	}
	return os.ReadFile(decoded)
}

var profileDecoderInjected = false
