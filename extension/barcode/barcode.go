// Package barcode is the compiled Android adapter for device/scanner.
//
// Register Definition with nativeui.NewWithExtensions and request scans with
// nativeui.ServiceRequest.Scan, the same scanner/v1 service the native iOS
// renderer implements. The adapter is opt-in so apps that never scan do not
// link the decoder.
package barcode

import (
	"embed"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

//go:embed gofastr-native.extension.json GofastrBarcode.java GofastrLiveBarcode.java
var assets embed.FS

// Definition registers the Android scanner/v1 adapter. It is a service
// extension that replaces the core scanner/v1 capability, so it takes no
// requests of its own: apps request scans with nativeui.ServiceRequest.Scan.
func Definition() extension.Definition {
	content, _ := assets.ReadFile(extension.ManifestName)
	manifest, _ := extension.ParseManifest(content)
	return extension.Definition{Manifest: manifest, Assets: assets}
}
