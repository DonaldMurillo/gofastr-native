// Package iosintentbind adapts compiled App Intents and their typed inputs for gomobile.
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

// Resolve validates typed parameter inputs and returns a JSON-encoded
// appintents.Resolution containing the validated route, mode, action, values,
// and optional Siri dialog. Never expose input contents in errors.
func Resolve(declaration, inputs, appName string) (string, error) {
	var intent appintents.Intent
	var values map[string]string
	if len(inputs) > 16<<10 || json.Unmarshal([]byte(declaration), &intent) != nil ||
		json.Unmarshal([]byte(inputs), &values) != nil || values == nil {
		return "", errors.New("invalid shortcut")
	}
	res, err := intent.Resolve(values, appName)
	if err != nil {
		return "", errors.New("invalid shortcut")
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return "", errors.New("invalid shortcut")
	}
	return string(encoded), nil
}
