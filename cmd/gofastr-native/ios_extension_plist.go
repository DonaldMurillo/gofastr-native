package main

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// iosPlistString is one Info.plist purpose key and its text.
type iosPlistString struct {
	Key, Value string
}

// parseIOSBonjourServices splits --ios-bonjour-services and checks each entry
// is a DNS-SD service type such as _example._tcp.
func parseIOSBonjourServices(raw string) ([]string, error) {
	var services []string
	for _, part := range strings.Split(raw, ",") {
		service := strings.TrimSpace(part)
		if service == "" {
			continue
		}
		if !extension.ValidBonjourService(service) {
			return nil, fmt.Errorf("--ios-bonjour-services: %q is not a Bonjour service type; use _name._tcp or _name._udp", service)
		}
		services = append(services, service)
	}
	return services, nil
}

// mergeIOSExtensionPlist adds the Info.plist requirements that compiled
// extensions declare. Bonjour services are the union of the app's and every
// extension's, sorted, with case-insensitive duplicates removed in favor of
// the app's spelling. A purpose key the app already supplies (camera,
// microphone, local network) keeps the app's text. Only the app can enable
// camera and microphone access. For other keys, the first extension by name
// supplies the text. The build reports additions and conflicting declarations.
func mergeIOSExtensionPlist(a app) (app, []string) {
	// Keys Info.plist.tmpl already writes for the app's own features. A
	// feature that is on owns its key even when its text is empty.
	appUsage := map[string]string{
		"NSCameraUsageDescription":            a.CameraUsage,
		"NSMicrophoneUsageDescription":        a.MicrophoneUsage,
		"NSLocalNetworkUsageDescription":      a.IOSLocalNetworkUsage,
		"NSPhotoLibraryUsageDescription":      a.PhotoLibraryUsage,
		"NSSpeechRecognitionUsageDescription": a.SpeechUsage,
	}
	owned := func(on bool, keys ...string) {
		for _, key := range keys {
			if on {
				appUsage[key] = "app"
			}
		}
	}
	owned(a.Calendar, "NSCalendarsFullAccessUsageDescription", "NSCalendarsWriteOnlyAccessUsageDescription", "NSCalendarsUsageDescription")
	owned(a.SecureStorage, "NSFaceIDUsageDescription")
	owned(a.Location, "NSLocationWhenInUseUsageDescription")
	definitions := slices.Clone(a.Extensions)
	sort.SliceStable(definitions, func(first, second int) bool {
		return definitions[first].manifest.Name < definitions[second].manifest.Name
	})
	services := slices.Clone(a.IOSBonjourServices)
	chosen, owners := map[string]string{}, map[string]string{}
	var notes []string
	for _, definition := range definitions {
		ios := definition.manifest.IOS
		for _, service := range ios.BonjourServices {
			if !slices.ContainsFunc(services, func(existing string) bool { return strings.EqualFold(existing, service) }) {
				services = append(services, service)
				notes = append(notes, fmt.Sprintf("%s adds %s to NSBonjourServices", definition.manifest.Name, service))
			}
		}
		for _, key := range slices.Sorted(maps.Keys(ios.UsageDescriptions)) {
			text := ios.UsageDescriptions[key]
			if appUsage[key] != "" {
				continue
			}
			if key == "NSCameraUsageDescription" || key == "NSMicrophoneUsageDescription" {
				notes = append(notes, fmt.Sprintf("%s declares %s; camera and microphone access require app-supplied purpose text", definition.manifest.Name, key))
				continue
			}
			if existing, taken := chosen[key]; taken {
				if existing != text {
					notes = append(notes, fmt.Sprintf("%s also declares %s; Info.plist uses the text from %s", definition.manifest.Name, key, owners[key]))
				}
				continue
			}
			chosen[key], owners[key] = text, definition.manifest.Name
			notes = append(notes, fmt.Sprintf("%s adds %s to Info.plist", definition.manifest.Name, key))
		}
	}
	a.IOSBonjourServices = uniqueBonjourServices(services)
	a.IOSExtensionUsage = nil
	for _, key := range slices.Sorted(maps.Keys(chosen)) {
		a.IOSExtensionUsage = append(a.IOSExtensionUsage, iosPlistString{Key: key, Value: chosen[key]})
	}
	return a, notes
}

// uniqueBonjourServices drops services that match an earlier one ignoring
// case, since DNS-SD names compare case-insensitively, so the app's spelling
// wins over an extension's. The result is sorted.
func uniqueBonjourServices(services []string) []string {
	seen := map[string]bool{}
	var result []string
	for _, service := range services {
		if folded := strings.ToLower(service); !seen[folded] {
			seen[folded] = true
			result = append(result, service)
		}
	}
	slices.Sort(result)
	return result
}

func printIOSPlistNotes(output io.Writer, notes []string) {
	for _, note := range notes {
		fmt.Fprintln(output, "note:", note)
	}
}
