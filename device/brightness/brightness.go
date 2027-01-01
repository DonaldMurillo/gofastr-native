// Package brightness defines temporary foreground brightness override requests.
//
// On Android, overrides apply to the focused app window only. On iOS (UIKit),
// UIKit exposes display-level brightness (UIWindowScene.screen.brightness), so
// the renderer adjusts the active display only while the requesting screen is
// active in a full-screen scene, restores the saved user brightness on reset,
// screen departure, deactivation, or stop, and yields without overwriting if
// the user adjusts brightness manually.
package brightness

import "errors"

type Operation string

const (
	Set   Operation = "set"
	Reset Operation = "reset"
)

// Request sets a temporary brightness override or restores the previous brightness.
type Request struct {
	Operation Operation `json:"operation"`
	Percent   *int      `json:"percent,omitempty"` // Required for Set, in [0, 100].
}

func (request Request) Validate() error {
	switch request.Operation {
	case Set:
		if request.Percent == nil || *request.Percent < 0 || *request.Percent > 100 {
			return errors.New("brightness: set requires a percent from 0 to 100")
		}
	case Reset:
		if request.Percent != nil {
			return errors.New("brightness: reset takes no percent")
		}
	default:
		return errors.New("brightness: unknown operation")
	}
	return nil
}
