// Package iosintentbind adapts a compiled shortcut and its text inputs for gomobile.
package iosintentbind

import (
	"encoding/json"
	"errors"

	"github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

// Route receives a constant declaration from the generated host. Only the
// values object comes from the invocation. Never expose its contents in errors.
func Route(declaration, inputs string) (string, error) {
	var intent appintents.Intent
	var values map[string]string
	if len(inputs) > 16<<10 || json.Unmarshal([]byte(declaration), &intent) != nil ||
		json.Unmarshal([]byte(inputs), &values) != nil || values == nil {
		return "", errors.New("invalid shortcut")
	}
	return intent.Route(values)
}
