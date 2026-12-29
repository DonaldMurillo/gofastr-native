package nativeui

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

func encode(response Response) (string, error) {
	encoded, err := json.Marshal(response)
	return string(encoded), err
}

// replaceable lists the core capabilities a compiled library may serve in
// place of a renderer, and the extension kind that may do so.
var replaceable = map[Capability]extension.Kind{
	CapabilityPhotos:  extension.FileKind,
	CapabilityCamera:  extension.FileKind,
	CapabilityScanner: extension.ServiceKind,
}

// IsCoreCapability reports whether capability belongs to the core protocol
// rather than to a compiled extension.
func IsCoreCapability(capability string) bool { return knownCapability(Capability(capability)) }

// CheckCoreCapabilities rejects a manifest that claims a core capability
// without listing it in "replaces", or that replaces one its kind cannot serve.
func CheckCoreCapabilities(manifest extension.Manifest) error {
	for _, replaced := range manifest.Replaces {
		if !knownCapability(Capability(replaced)) {
			return fmt.Errorf("nativeui: extension %s lists %q in replaces, which is not a core capability; replaces is only for core capabilities such as scanner/v1", manifest.Name, replaced)
		}
	}
	for _, capability := range manifest.Capabilities {
		if !knownCapability(Capability(capability)) {
			continue
		}
		kind, allowed := replaceable[Capability(capability)]
		if !allowed || kind != manifest.EffectiveKind() {
			return fmt.Errorf("nativeui: extension %s cannot serve core capability %q; choose a namespaced capability such as %s", manifest.Name, capability, manifest.Name)
		}
		if !slices.Contains(manifest.Replaces, capability) {
			return fmt.Errorf("nativeui: extension %s claims core capability %q; add it to \"replaces\" in %s if the library intentionally serves it", manifest.Name, capability, extension.ManifestName)
		}
	}
	return nil
}
