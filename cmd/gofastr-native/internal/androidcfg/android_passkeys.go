package androidcfg

import (
	"fmt"
	"net"
	"strings"
	"unicode"
)

func ParseAndroidPasskeysRPIDs(value string) ([]string, error) {
	if value == "" {
		return nil, nil
	}
	return ParsePasskeysRPIDValues("--android-passkeys-rp-id", []string{value}, false)
}

func ParsePasskeysRPIDValues(flagName string, values []string, rejectBlank bool) ([]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	var ids []string
	seen := make(map[string]bool)
	for _, value := range values {
		if (rejectBlank && strings.TrimSpace(value) == "") || strings.ContainsFunc(value, unicode.IsControl) {
			return nil, fmt.Errorf("%s expects one or more lowercase registrable domains, got %q", flagName, value)
		}
		for _, raw := range strings.Split(value, ",") {
			rpID := strings.Trim(raw, " ")
			if !validAndroidPasskeyRPID(rpID) {
				return nil, fmt.Errorf("%s expects one or more lowercase registrable domains, got %q", flagName, rpID)
			}
			if !seen[rpID] {
				seen[rpID] = true
				ids = append(ids, rpID)
			}
		}
	}
	return ids, nil
}

func validAndroidPasskeyRPID(rpID string) bool {
	if rpID == "" || len(rpID) > 253 {
		return false
	}
	if strings.ContainsFunc(rpID, unicode.IsControl) || strings.ContainsAny(rpID, ":/\\?#@* \t\r\n") {
		return false
	}
	if net.ParseIP(rpID) != nil {
		return false
	}
	labels := strings.Split(rpID, ".")
	if len(labels) < 2 {
		return false
	}
	last := labels[len(labels)-1]
	if last == "" || last == "localhost" || last[0] < 'a' || last[0] > 'z' {
		return false
	}
	for _, label := range labels {
		if !AppLinkLabel.MatchString(label) {
			return false
		}
	}
	return true
}
