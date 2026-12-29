package nativeui

import (
	"errors"
	"fmt"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

// Where a ScrollTo target lands in the visible area.
const (
	ScrollToTop    = "top"
	ScrollToCenter = "center"
)

// ScrollTo opens a screen at one item. ID is a list row ID (Rows or
// Sections) or, on a view/v1 screen, a node ID. The renderer scrolls the
// item into view when the screen opens and again whenever ScrollTo changes;
// the same value on a refresh moves nothing, so the reader's place is kept.
// An ID that is not on the screen moves nothing either.
//
// On a Composer screen with AutoScroll, ScrollTo wins over opening at the
// newest content. UIKit, native Android and WebView scroll; other renderers
// ignore the field.
type ScrollTo struct {
	// ID is a safe token of at most 128 bytes.
	ID string `json:"id"`
	// Position is "" or ScrollToTop to put the item at the top of the
	// visible area, or ScrollToCenter to put it in the middle. Near either
	// end of the content the item lands as close as the content allows.
	Position string `json:"position,omitempty"`
	// Highlight tints the item briefly after the scroll. With Reduce Motion
	// the tint appears and disappears without a fade.
	Highlight bool `json:"highlight,omitempty"`
	// Token makes two requests for the same ID differ. Change it to scroll
	// to an item the screen already scrolled to. A safe token of at most 64
	// bytes, or empty.
	Token string `json:"token,omitempty"`
}

// LoadEarlier asks for older content when the reader nears the top of the
// screen's main scroll area: a list, or the scroll view of a view/v1 or
// Composer screen. The renderer runs Action with Values and "earlierPage" set to
// Page, once for each Page value: it does not ask again until Go sends a
// different Page, and an empty Page turns the hook off, for example when
// nothing older is left. Paging loads the next page at the end of a list
// from a button; LoadEarlier loads the page before the first row without
// one.
//
// The handler loads the page and the next screen carries the older rows and
// the next Page. Rows added above the reader keep the visible rows where
// they are. UIKit, native Android and WebView run the action; other
// renderers ignore the field, so keep another way to reach older content
// on screens they show.
type LoadEarlier struct {
	// Action names a handler declared on the route.
	Action string `json:"action"`
	// Values are sent with the action. "earlierPage" is reserved.
	Values map[string]string `json:"values,omitempty"`
	// Page identifies the page that would load. A safe token of at most 128
	// bytes, or empty for none.
	Page string `json:"page,omitempty"`
}

// LoadEarlierPageKey is the value key that carries LoadEarlier.Page.
const LoadEarlierPageKey = "earlierPage"

func validateScrollTo(target *ScrollTo) error {
	if target == nil {
		return nil
	}
	if len(target.ID) > 128 || !behavior.SafeToken(target.ID) {
		return errors.New("nativeui: scrollTo requires a safe id of at most 128 bytes")
	}
	if target.Position != "" && target.Position != ScrollToTop && target.Position != ScrollToCenter {
		return fmt.Errorf("nativeui: invalid scrollTo position %q", target.Position)
	}
	if target.Token != "" && (len(target.Token) > 64 || !behavior.SafeToken(target.Token)) {
		return errors.New("nativeui: scrollTo token must be a safe token of at most 64 bytes")
	}
	return nil
}

func validateLoadEarlier(screen Screen, actions map[string]Handle) error {
	hook := screen.LoadEarlier
	if hook == nil {
		return nil
	}
	if !behavior.SafeToken(hook.Action) || actions[hook.Action] == nil {
		return errors.New("nativeui: loadEarlier requires a declared route action")
	}
	if screen.List != nil && hook.Action == screen.List.ReorderAction {
		return errors.New("nativeui: loadEarlier action cannot be the list reorder action")
	}
	if hook.Action == screen.FileDropAction {
		return errors.New("nativeui: loadEarlier action cannot be the file drop action")
	}
	if screen.Composer != nil && hook.Action == screen.Composer.Action {
		return errors.New("nativeui: loadEarlier action cannot be the composer action")
	}
	for _, action := range screen.Actions {
		if action.ID == hook.Action && action.Commit {
			return errors.New("nativeui: loadEarlier action cannot commit")
		}
	}
	if hook.Page != "" && (len(hook.Page) > 128 || !behavior.SafeToken(hook.Page)) {
		return errors.New("nativeui: loadEarlier page must be a safe token of at most 128 bytes")
	}
	if _, reserved := hook.Values[LoadEarlierPageKey]; reserved {
		return errors.New(`nativeui: loadEarlier values cannot set "earlierPage"`)
	}
	if screen.List != nil && screen.List.Paging != nil && screen.List.Paging.Key == LoadEarlierPageKey {
		return errors.New(`nativeui: list paging cannot use the key "earlierPage" beside loadEarlier`)
	}
	if screen.List == nil && screen.View == nil {
		return errors.New("nativeui: loadEarlier needs a list or a view")
	}
	return validateActionValues(hook.Values)
}

// DropPlacement is where a drop landed, read from a drop action's values.
type DropPlacement struct {
	// Payload is the dragged node's DragSource.Payload.
	Payload string
	// Target is the ID of the drop target.
	Target string
	// Before and After are the node IDs of the items the node landed
	// between; see DropBeforeKey. Either may be empty.
	Before, After string
	// Positional reports that the renderer sent a position. It is false for
	// a target without Positions and for a renderer that ignores them.
	Positional bool
}

// DropPlacementFrom reads a drop action's values.
func DropPlacementFrom(values map[string]string) DropPlacement {
	before, hasBefore := values[DropBeforeKey]
	after, hasAfter := values[DropAfterKey]
	return DropPlacement{Payload: values["dragPayload"], Target: values["dropTarget"],
		Before: before, After: after, Positional: hasBefore || hasAfter}
}

// Insert returns ids with id moved, or added, at the placement. The order in
// Go may have changed since the renderer drew it, so neighbors are hints: id
// goes before Before when ids still holds it, otherwise after After, and
// otherwise at the end. ids is not changed.
func (placement DropPlacement) Insert(ids []string, id string) []string {
	out := make([]string, 0, len(ids)+1)
	for _, existing := range ids {
		if existing != id {
			out = append(out, existing)
		}
	}
	at := len(out)
	found := false
	if placement.Before != "" && placement.Before != id {
		for index, existing := range out {
			if existing == placement.Before {
				at, found = index, true
				break
			}
		}
	}
	if !found && placement.After != "" && placement.After != id {
		for index, existing := range out {
			if existing == placement.After {
				at = index + 1
				break
			}
		}
	}
	out = append(out, "")
	copy(out[at+1:], out[at:])
	out[at] = id
	return out
}
