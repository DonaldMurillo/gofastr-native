// Package spotlight describes bounded public items published to OS search and
// App Entity indexes (CoreSpotlight + AppIntents EntityQuery on iOS).
// Never include secrets or sensitive personal records.
package spotlight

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
	MaxItems        = 64
	MaxKeywords     = 8
	MaxPayloadBytes = 64 << 10
)

// Request publishes, removes, or inspects searchable items for one optional Domain.
// When Domain matches a declared appintents.Entity ID on iOS, Siri and Shortcuts
// entity queries resolve against the same published list.
type Request struct {
	Operation string `json:"operation"`
	Domain    string `json:"domain,omitempty"`
	Items     []Item `json:"items,omitempty"`
}

// Item is one bounded public searchable record. Tapping a search result opens
// Route through the app's usual navigation and authorization checks.
type Item struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Subtitle string   `json:"subtitle,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
	Route    string   `json:"route"`
}

// State reports the observed indexed count for the target Domain.
type State struct {
	Published bool   `json:"published"`
	Domain    string `json:"domain,omitempty"`
	Count     int    `json:"count"`
}

func (request Request) Validate() error {
	if request.Domain != "" && !uitext.Token(request.Domain, 64) {
		return errors.New("spotlight: invalid domain")
	}
	switch request.Operation {
	case Publish:
		if len(request.Items) == 0 || len(request.Items) > MaxItems {
			return errors.New("spotlight: publish requires 1 to 64 items")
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
			return errors.New("spotlight: request exceeds 64 KiB")
		}
		return nil
	case Clear, Status:
		if len(request.Items) != 0 {
			return errors.New("spotlight: only publishing accepts items")
		}
		return nil
	default:
		return errors.New("spotlight: unsupported operation")
	}
}

func validateItem(item Item, seen map[string]bool) error {
	if item.ID == "" || !uitext.Token(item.ID, 64) || seen[item.ID] {
		return errors.New("spotlight: invalid or duplicate item id")
	}
	if strings.TrimSpace(item.Title) == "" || !uitext.Plain(item.Title, 128) || !uitext.Plain(item.Subtitle, 256) {
		return errors.New("spotlight: invalid item text")
	}
	if len(item.Keywords) > MaxKeywords {
		return errors.New("spotlight: too many keywords")
	}
	for _, kw := range item.Keywords {
		if strings.TrimSpace(kw) == "" || !uitext.Plain(kw, 48) {
			return errors.New("spotlight: invalid keyword")
		}
	}
	if !uitext.LocalRoute(item.Route) {
		return errors.New("spotlight: invalid item route")
	}
	return nil
}

// Accept checks completed outcomes against the requested change.
func (request Request) Accept(state State) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if state.Domain != "" && state.Domain != request.Domain {
		return errors.New("spotlight: result domain does not match request")
	}
	if state.Count < 0 || state.Count > MaxItems || state.Published != (state.Count > 0) {
		return errors.New("spotlight: invalid observed state")
	}
	if request.Operation == Publish && (!state.Published || state.Count != len(request.Items)) {
		return errors.New("spotlight: published count does not match request")
	}
	if request.Operation == Clear && (state.Published || state.Count != 0) {
		return errors.New("spotlight: clear reported remaining items")
	}
	return nil
}
