package extensiontest_test

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/barcode"
	"github.com/DonaldMurillo/gofastr-native/extension/capture"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
	"github.com/DonaldMurillo/gofastr-native/extension/health"
	"github.com/DonaldMurillo/gofastr-native/extension/maps"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/extension/photos"
)

func TestBuiltInExtensionsPassTheirOwnContract(t *testing.T) {
	for _, definition := range []extension.Definition{media.Definition(), photos.Definition(), capture.Definition(), barcode.Definition(), maps.Definition(), health.Definition()} {
		t.Run(definition.Manifest.Name, func(t *testing.T) { extensiontest.Check(t, definition) })
	}
}
