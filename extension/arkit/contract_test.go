package arkit_test

import (
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/arkit"
	"github.com/DonaldMurillo/gofastr-native/extension/extensiontest"
)

func TestLibraryContract(t *testing.T) {
	extensiontest.Check(t, arkit.Definition())
}
