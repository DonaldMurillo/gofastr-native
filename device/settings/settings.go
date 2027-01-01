// Package settings describes a handoff to the current app's system settings.
package settings

import "errors"

// OpenApp is the operation advertised for opening the current app's settings.
const OpenApp = "open-app"

// Request opens the system settings page for the app hosting the screen.
type Request struct {
	Operation string `json:"operation"`
}

func (request Request) Validate() error {
	if request.Operation != OpenApp {
		return errors.New("settings: unknown operation")
	}
	return nil
}

// Result confirms that the system accepted the launch request. Read permission
// status separately after the user returns to the app.
type Result struct {
	HandedOff bool `json:"handedOff"`
}
