// Package statusbar controls the icon appearance of a foreground screen's status bar.
package statusbar

import "errors"

// Operation identifies an operation under status-bar/v1.
type Operation string

const (
	LightIcons Operation = "light-icons"
	DarkIcons  Operation = "dark-icons"
	Reset      Operation = "reset"
)

// Request selects icon colors for the current screen or restores the app theme.
type Request struct {
	Operation Operation `json:"operation"`
}

// Validate checks the operation without accessing the window.
func (request Request) Validate() error {
	switch request.Operation {
	case LightIcons, DarkIcons, Reset:
		return nil
	default:
		return errors.New("statusbar: invalid icon appearance operation")
	}
}
