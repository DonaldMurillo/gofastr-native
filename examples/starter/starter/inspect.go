//go:build gofastr_inspect

package starter

import "github.com/DonaldMurillo/gofastr-native/nativeui"

// InspectApp hands the started app to gofastr-native preview and inspect.
// Only builds with the gofastr_inspect tag include it, so gomobile never
// binds it.
func InspectApp() *nativeui.App {
	state.RLock()
	defer state.RUnlock()
	return state.app
}
