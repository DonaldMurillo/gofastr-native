package main

import (
	"cmp"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// iosPlistString is one Info.plist purpose key and its text.
type iosPlistString struct{ Key, Value string }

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
// extensions declare.
func mergeIOSExtensionPlist(a app) (app, []string) {
	appUsage := map[string]string{
		"NSCameraUsageDescription":            a.CameraUsage,
		"NSMicrophoneUsageDescription":        a.MicrophoneUsage,
		"NSLocalNetworkUsageDescription":      a.IOSLocalNetworkUsage,
		"NSMotionUsageDescription":            a.IOSMotionUsage,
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
	owned(a.BluetoothLE, "NSBluetoothAlwaysUsageDescription")
	owned(a.IOSNFC, "NFCReaderUsageDescription")
	definitions := slices.Clone(a.Extensions)
	slices.SortStableFunc(definitions, func(x, y compiledExtension) int { return cmp.Compare(x.manifest.Name, y.manifest.Name) })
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
	a.IOSBonjourServices, a.IOSExtensionUsage = uniqueBonjourServices(services), nil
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
