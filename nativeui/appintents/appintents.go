// Package appintents declares foreground iOS App Shortcuts in Go. A shortcut
// opens a local screen. The screen owns authorization and any subsequent write.
package appintents

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// Shortcuts is the ordered set of shortcuts published by one app.
type Shortcuts []Intent

// Intent describes an AppIntent and its AppShortcut. Keep ID stable across
// releases. Each phrase must include {app} once for Siri's application name.
type Intent struct {
	ID          string
	Title       string
	ShortTitle  string // defaults to Title
	Description string
	SystemImage string // SF Symbol, defaults to "app"
	Phrases     []string
	Parameters  []Parameter
	TargetRoute string // fixed local path, optionally with fixed query values
}

// Parameter is text collected by Shortcuts. ID is its key in Request.Values.
// Required text is prompted for when absent. Optional text may be omitted.
type Parameter struct {
	ID       string
	Title    string
	Optional bool
}

// Write emits the declarations for --ios-app-intents. Call it with os.Stdout
// in a Go main package separate from the app's mobile entry points.
func (s Shortcuts) Write(w io.Writer) error {
	if err := s.Validate(); err != nil {
		return err
	}
	return json.NewEncoder(w).Encode(s)
}

// Validate checks source metadata, unique identities and routing constraints.
func (s Shortcuts) Validate() error {
	if len(s) == 0 || len(s) > 10 {
		return errors.New("appintents: declare 1 to 10 shortcuts")
	}
	ids, phrases := map[string]bool{}, map[string]bool{}
	for index, intent := range s {
		if !validID(intent.ID) || ids[intent.ID] {
			return fmt.Errorf("appintents: invalid or duplicate ID at shortcut %d", index+1)
		}
		ids[intent.ID] = true
		if err := intent.validate(phrases); err != nil {
			return fmt.Errorf("appintents: %s: %w", intent.ID, err)
		}
	}
	return nil
}

func validID(id string) bool { return len(id) <= 64 && behavior.SafeToken(id) }

func label(s string) bool { return strings.TrimSpace(s) != "" && uitext.Plain(s, 128) }

func (i Intent) validate(phrases map[string]bool) error {
	if !label(i.Title) || i.ShortTitle != "" && !label(i.ShortTitle) || !uitext.Plain(i.Description, 512) {
		return errors.New("invalid title, short title or description")
	}
	if i.SystemImage != "" && (!validID(i.SystemImage) || strings.ContainsAny(i.SystemImage, ":-")) {
		return errors.New("invalid system image")
	}
	if len(i.Phrases) == 0 || len(i.Phrases) > 10 {
		return errors.New("provide 1 to 10 phrases")
	}
	for _, phrase := range i.Phrases {
		before, after, ok := strings.Cut(phrase, "{app}")
		if !ok || strings.ContainsAny(before+after, "{}") || !uitext.Plain(phrase, 256) {
			return errors.New("each phrase needs exactly one {app} placeholder")
		}
		key := strings.ToLower(strings.TrimSpace(phrase))
		if phrases[key] {
			return errors.New("duplicate phrase")
		}
		phrases[key] = true
	}
	return i.validateTarget()
}

func (i Intent) validateTarget() error {
	if !uitext.LocalRoute(i.TargetRoute) || len(i.Parameters) > 10 {
		return errors.New("invalid local target route or too many parameters")
	}
	_, raw, _ := strings.Cut(i.TargetRoute, "?")
	query, err := url.ParseQuery(raw)
	if err != nil || len(query)+len(i.Parameters) > 128 {
		return errors.New("invalid target query")
	}
	for key, values := range query {
		if !behavior.SafeToken(key) || key == "row" || len(values) != 1 {
			return errors.New("invalid or duplicate query key")
		}
	}
	for _, p := range i.Parameters {
		if !validID(p.ID) || p.ID == "row" || !label(p.Title) || query.Has(p.ID) {
			return errors.New("invalid parameter or duplicate query key")
		}
		query.Set(p.ID, "")
	}
	return nil
}

// Route encodes only declared text values into the destination's query.
// Values never select a path, action or other parameter.
func (i Intent) Route(values map[string]string) (string, error) {
	if err := i.validateTarget(); err != nil {
		return "", err
	}
	query := url.Values{}
	for _, p := range i.Parameters {
		value, ok := values[p.ID]
		if !ok && p.Optional {
			continue
		}
		if !uitext.Plain(value, 2048) || !p.Optional && strings.TrimSpace(value) == "" {
			return "", fmt.Errorf("appintents: missing or invalid %s", p.ID)
		}
		query.Set(p.ID, value)
	}
	if len(query) != len(values) {
		return "", errors.New("appintents: unknown parameter")
	}
	route := i.TargetRoute
	if len(query) != 0 {
		separator := "?"
		if strings.Contains(route, "?") {
			separator = "&"
		}
		route += separator + query.Encode()
	}
	if !uitext.LocalRoute(route) {
		return "", errors.New("appintents: invalid or oversized destination")
	}
	return route, nil
}
