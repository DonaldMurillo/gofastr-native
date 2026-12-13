package main

import (
	"fmt"
	"strings"
	"unicode"
)

// iosPasskeysRPIDFlag accepts one or more --ios-passkeys-rp-id values, each
// carrying a single domain or a comma-separated list of domains.
type iosPasskeysRPIDFlag struct {
	values []string
}

func (f *iosPasskeysRPIDFlag) String() string {
	return strings.Join(f.values, ",")
}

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
	if len(values) == 0 {
		return nil, nil
	}
	var ids []string
	seen := make(map[string]bool)
	for _, value := range values {
		if strings.TrimSpace(value) == "" || strings.ContainsFunc(value, unicode.IsControl) {
			return nil, fmt.Errorf("--ios-passkeys-rp-id expects one or more lowercase registrable domains, got %q", value)
		}
		for _, raw := range strings.Split(value, ",") {
			rpID := strings.Trim(raw, " ")
			if !validAndroidPasskeyRPID(rpID) {
				return nil, fmt.Errorf("--ios-passkeys-rp-id expects one or more lowercase registrable domains, got %q", rpID)
			}
			if !seen[rpID] {
				seen[rpID] = true
				ids = append(ids, rpID)
			}
		}
	}
	return ids, nil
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
