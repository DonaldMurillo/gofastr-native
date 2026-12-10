// Package orientation defines requests for the foreground screen's app orientation.
package orientation

import "errors"

// Operation is an app orientation preference supported by the renderer.
type Operation string

const (
	Portrait  Operation = "portrait"
	Landscape Operation = "landscape"
	// Reset restores the activity's preference from before the override.
	Reset Operation = "reset"
)

// Request changes the current screen's orientation preference. Completion
// reports that the renderer accepted the request. The OS decides the orientation.
type Request struct {
	Operation Operation `json:"operation"`
}

func (request Request) Validate() error {
	switch request.Operation {
	case Portrait, Landscape, Reset:
		return nil
	default:
		return errors.New("orientation: invalid operation")
	}
}
