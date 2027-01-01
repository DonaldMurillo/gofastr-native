// Package widgets describes app-published home-screen summaries. The app owns
// their content; the OS displays the latest snapshot without starting Go.
package widgets

import (
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	Publish          = "publish"
	Clear            = "clear"
	Status           = "status"
	MaxItems         = 4
	MaxActions       = 3
	MaxKinds         = 8
	MaxSnapshotBytes = 16 << 10
)

// Request publishes, removes, or inspects a widget snapshot. Kind selects an
// optional named widget slot; an empty Kind targets the default summary widget.
type Request struct {
	Operation string    `json:"operation"`
	Kind      string    `json:"kind,omitempty"`
	Snapshot  *Snapshot `json:"snapshot,omitempty"`
}

// Snapshot is a public home-screen or lock-screen summary. Never include secrets.
// A tap opens Route through the app's usual navigation and authorization rules.
// Optional Actions render up to MaxActions buttons that each open their own
// validated local route on renderers advertising widget-actions/v1.
type Snapshot struct {
	Title     string     `json:"title"`
	Text      string     `json:"text,omitempty"`
	Route     string     `json:"route"`
	Items     []Item     `json:"items,omitempty"`
	Actions   []Action   `json:"actions,omitempty"`
	Accessory *Accessory `json:"accessory,omitempty"`
}

// Accessory carries compact Lock Screen, StandBy, and circular/inline widget data.
type Accessory struct {
	Inline   string   `json:"inline,omitempty"`
	Label    string   `json:"label,omitempty"`
	Value    string   `json:"value,omitempty"`
	Progress *float64 `json:"progress,omitempty"`
	Icon     string   `json:"icon,omitempty"`
}

// Item is summary text. Widget taps open the snapshot's route.
type Item struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
}

// Action is an interactive widget button that opens a validated local route
// through the app's usual navigation and authorization rules.
type Action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Route string `json:"route"`
	Icon  string `json:"icon,omitempty"`
	Style string `json:"style,omitempty"`
}

// State reports whether a snapshot is stored. It does not prove that a widget
// is installed or that the OS has displayed the latest snapshot.
type State struct {
	Published bool   `json:"published"`
	Kind      string `json:"kind,omitempty"`
}

// ValidIcon reports whether icon is a supported cross-platform widget symbol token.
func ValidIcon(icon string) bool {
	switch icon {
	case "add", "app", "bell", "bolt", "bookmark", "calendar", "camera", "check", "clock", "compose", "dot", "message", "pause", "person", "pin", "play", "refresh", "search", "star":
		return true
	default:
		return false
	}
}

func (request Request) Validate() error {
	if request.Kind != "" && !uitext.Token(request.Kind, 64) {
		return errors.New("widgets: invalid kind")
	}
	switch request.Operation {
	case Publish:
		if request.Snapshot == nil {
			return errors.New("widgets: publishing requires a snapshot")
		}
		return request.Snapshot.Validate()
	case Clear, Status:
		if request.Snapshot != nil {
			return errors.New("widgets: only publishing accepts a snapshot")
		}
		return nil
	default:
		return errors.New("widgets: unsupported operation")
	}
}

func (snapshot Snapshot) Validate() error {
	if !uitext.Plain(snapshot.Title, 200) || snapshot.Title == "" || !uitext.Multiline(snapshot.Text, 2048) || !uitext.LocalRoute(snapshot.Route) || len(snapshot.Items) > MaxItems || len(snapshot.Actions) > MaxActions {
		return errors.New("widgets: invalid snapshot text, route, item count, or action count")
	}
	seen := map[string]bool{}
	for _, item := range snapshot.Items {
		if item.ID == "" || !uitext.Token(item.ID, 64) || seen[item.ID] || item.Title == "" || !uitext.Plain(item.Title, 200) || !uitext.Multiline(item.Subtitle, 512) {
			return errors.New("widgets: invalid or duplicate item")
		}
		seen[item.ID] = true
	}
	seenActions := map[string]bool{}
	for _, action := range snapshot.Actions {
		if action.ID == "" || !uitext.Token(action.ID, 64) || seenActions[action.ID] || strings.TrimSpace(action.Label) == "" || !uitext.Plain(action.Label, 64) || !uitext.LocalRoute(action.Route) {
			return errors.New("widgets: invalid or duplicate action")
		}
		if action.Icon != "" && !ValidIcon(action.Icon) {
			return errors.New("widgets: invalid action icon")
		}
		if action.Style != "" && action.Style != "primary" && action.Style != "destructive" {
			return errors.New("widgets: invalid action style")
		}
		seenActions[action.ID] = true
	}
	if err := snapshot.Accessory.Validate(); err != nil {
		return err
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil || len(encoded) > MaxSnapshotBytes {
		return errors.New("widgets: snapshot exceeds 16 KiB")
	}
	return nil
}

// Validate checks compact accessory bounds when present.
func (a *Accessory) Validate() error {
	if a == nil {
		return nil
	}
	if !uitext.Plain(a.Inline, 64) || !uitext.Plain(a.Label, 32) || !uitext.Plain(a.Value, 32) {
		return errors.New("widgets: invalid accessory text")
	}
	if a.Icon != "" && !ValidIcon(a.Icon) {
		return errors.New("widgets: invalid accessory icon")
	}
	if a.Progress != nil && (math.IsNaN(*a.Progress) || math.IsInf(*a.Progress, 0) || *a.Progress < 0 || *a.Progress > 1) {
		return errors.New("widgets: invalid accessory progress")
	}
	if strings.TrimSpace(a.Inline) == "" && strings.TrimSpace(a.Label) == "" && strings.TrimSpace(a.Value) == "" && a.Progress == nil && a.Icon == "" {
		return errors.New("widgets: accessory requires at least one field")
	}
	return nil
}

// Accept checks completed outcomes against the requested state change.
func (request Request) Accept(state State) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if state.Kind != "" && state.Kind != request.Kind {
		return errors.New("widgets: result kind does not match request")
	}
	if request.Operation == Publish && !state.Published || request.Operation == Clear && state.Published {
		return errors.New("widgets: result does not match the requested change")
	}
	return nil
}
