// Package brightness defines temporary app-window brightness requests.
package brightness

import "errors"

type Operation string

const (
	Set   Operation = "set"
	Reset Operation = "reset"
)

// Request sets a window override or restores the window's previous brightness.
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
