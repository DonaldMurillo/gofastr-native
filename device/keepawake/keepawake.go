// Package keepawake describes requests to keep a foreground screen awake.
package keepawake

// Set is the advertised operation for changing the screen's keep-awake request.
const Set = "set"

// Request sets or releases keep-awake for the current screen. The renderer
// releases it when that screen leaves the foreground.
type Request struct {
	Enabled bool `json:"enabled"`
}
