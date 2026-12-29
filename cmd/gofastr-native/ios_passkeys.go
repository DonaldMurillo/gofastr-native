package main

import (
	"strings"

	"github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native/internal/androidcfg"
)

// iosPasskeysRPIDFlag accepts one or more --ios-passkeys-rp-id values, each
// carrying a single domain or a comma-separated list of domains.
type iosPasskeysRPIDFlag struct{ values []string }

func (f *iosPasskeysRPIDFlag) String() string { return strings.Join(f.values, ",") }

func (f *iosPasskeysRPIDFlag) Set(value string) error {
	f.values = append(f.values, value)
	return nil
}

func parseIOSPasskeysRPIDs(value string) ([]string, error) {
	if value == "" {
		return nil, nil
	}
	return parseIOSPasskeysRPIDValues([]string{value})
}

func parseIOSPasskeysRPIDValues(values []string) ([]string, error) {
	return androidcfg.ParsePasskeysRPIDValues("--ios-passkeys-rp-id", values, true)
}

// IOSAssociatedDomains returns the deduplicated, deterministically ordered
// com.apple.developer.associated-domains entitlement entries for the iOS app.
// Universal Link hosts precede passkey webcredentials entries so neither
// feature clobbers the other.
func (a app) IOSAssociatedDomains() []string {
	var domains []string
	seen := make(map[string]bool)
	add := func(entry string) {
		if !seen[entry] {
			seen[entry] = true
			domains = append(domains, entry)
		}
	}
	for _, host := range a.AppLinkHosts {
		add("applinks:" + host)
	}
	if a.Renderer == "native" {
		for _, rpID := range a.IOSPasskeysRPIDs {
			add("webcredentials:" + rpID)
		}
	}
	return domains
}
