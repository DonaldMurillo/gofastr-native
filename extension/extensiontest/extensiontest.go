// Package extensiontest lets an extension library test its own contract with
// go test, outside any app.
//
//	func TestLibraryContract(t *testing.T) {
//		extensiontest.Check(t, mylib.Definition())
//	}
//
// Check registers the definition the way an app would, confirms the package
// published its WebView asset at init, and runs extensionlint's checks: the
// manifest, the adapter API version, core capabilities, the Swift and Java
// factory declarations and, when Node is installed, the WebView registration.
// It does not compile Swift or Java or run adapters on a device.
package extensiontest

import (
	"context"
	"errors"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/extensionlint"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
)

// Check fails t for every contract problem in definition and logs warnings.
func Check(t testing.TB, definition extension.Definition) {
	t.Helper()
	if _, err := extension.New(definition); err != nil {
		t.Fatalf("register %s: %v", definition.Manifest.Name, err)
	}
	if definition.Manifest.HasWebView() {
		if _, err := webassets.Module(definition); err != nil {
			t.Errorf("%s: %v (call webassets.Register(Definition()) in the package's init)", definition.Manifest.Name, err)
		}
	}
	problems := extensionlint.Static(definition.Manifest, definition.Assets)
	registration, err := extensionlint.Registration(context.Background(), definition.Manifest, definition.Assets)
	switch {
	case errors.Is(err, extensionlint.ErrNoNode):
		t.Logf("%s: %v", definition.Manifest.Name, err)
	case err != nil:
		t.Errorf("%s: WebView registration check: %v", definition.Manifest.Name, err)
	}
	for _, problem := range append(problems, registration...) {
		if problem.Warning {
			t.Logf("%s: %s", definition.Manifest.Name, problem)
		} else {
			t.Errorf("%s: %s", definition.Manifest.Name, problem)
		}
	}
}
