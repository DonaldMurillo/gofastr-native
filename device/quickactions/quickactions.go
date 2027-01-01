// Package quickactions describes dynamic home-screen app icon shortcuts
// (UIApplicationShortcutItem on iOS, ShortcutManager dynamic shortcuts on Android).
// Each item opens a validated local route through the app's normal navigation rules.
package quickactions

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	Publish         = "publish"
	Clear           = "clear"
	Status          = "status"
	MaxItems        = 4
	MaxPayloadBytes = 8 << 10
)

// Request publishes, clears, or inspects the app's dynamic home-screen quick actions.
type Request struct {
	Operation string `json:"operation"`
	Items     []Item `json:"items,omitempty"`
}

// Item describes one long-press app icon quick action. Never include secrets.
type Item struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Icon     string `json:"icon,omitempty"`
	Route    string `json:"route"`
}

// State reports the observed number of registered dynamic quick actions.
type State struct {
	Published bool `json:"published"`
	Count     int  `json:"count"`
}

// ValidIcon reports whether icon is a supported cross-platform quick-action symbol token.
func ValidIcon(icon string) bool {
	switch icon {
	case "add", "bell", "bookmark", "calendar", "call", "camera", "check", "compose", "folder", "home", "mail", "message", "person", "pin", "play", "search", "settings", "share", "star":
		return true
	default:
		return false
	}
}

func (request Request) Validate() error {
	switch request.Operation {
	case Publish:
		if len(request.Items) == 0 || len(request.Items) > MaxItems {
			return errors.New("quickactions: publish requires 1 to 4 items")
		}
		seen := map[string]bool{}
		for _, item := range request.Items {
			if err := validateItem(item, seen); err != nil {
				return err
			}
			seen[item.ID] = true
		}
		encoded, err := json.Marshal(request)
		if err != nil || len(encoded) > MaxPayloadBytes {
			return errors.New("quickactions: request exceeds 8 KiB")
		}
		return nil
	case Clear, Status:
		if len(request.Items) != 0 {
			return errors.New("quickactions: only publishing accepts items")
		}
		return nil
	default:
		return errors.New("quickactions: unsupported operation")
	}
}

func validateItem(item Item, seen map[string]bool) error {
	if item.ID == "" || !uitext.Token(item.ID, 64) || seen[item.ID] {
		return errors.New("quickactions: invalid or duplicate item id")
	}
	if strings.TrimSpace(item.Title) == "" || !uitext.Plain(item.Title, 64) || !uitext.Plain(item.Subtitle, 128) {
		return errors.New("quickactions: invalid item text")
	}
	if item.Icon != "" && !ValidIcon(item.Icon) {
		return errors.New("quickactions: invalid item icon")
	}
	if !uitext.LocalRoute(item.Route) {
		return errors.New("quickactions: invalid item route")
	}
	return nil
}

// Accept checks completed outcomes against the requested change.
func (request Request) Accept(state State) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if state.Count < 0 || state.Count > MaxItems || state.Published != (state.Count > 0) {
		return errors.New("quickactions: invalid observed state")
	}
	if request.Operation == Publish && (!state.Published || state.Count != len(request.Items)) {
		return errors.New("quickactions: published count does not match request")
	}
	if request.Operation == Clear && (state.Published || state.Count != 0) {
		return errors.New("quickactions: clear reported remaining items")
	}
	return nil
}
