// Package notifications describes explicit, application-scoped local reminders.
package notifications

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	Schedule = "schedule"
	Cancel   = "cancel"
	Status   = "status"
)

// Repeat sets a fixed interval between scheduled occurrences. The zero value
// schedules one occurrence.
type Repeat string

const (
	RepeatEvery24Hours Repeat = "every-24-hours"
	RepeatEvery7Days   Repeat = "every-7-days"
)

// MaxActions bounds the action buttons attached to one local notification.
// Android displays at most three action buttons on a notification.
const MaxActions = 3

// Action describes one explicit button on a delivered local notification that
// opens a registered local route when tapped.
type Action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Route string `json:"route"`
}

// Request uses the device's local calendar; the host must reject past times and
// nonexistent local times without requesting permission for cancel or status.
type Request struct {
	Operation  string   `json:"operation"`
	Identifier string   `json:"identifier"`
	Title      string   `json:"title,omitempty"`
	Body       string   `json:"body,omitempty"`
	Route      string   `json:"route,omitempty"`
	Date       string   `json:"date,omitempty"`
	Time       string   `json:"time,omitempty"`
	Repeat     Repeat   `json:"repeat,omitempty"`
	Actions    []Action `json:"actions,omitempty"`
}

// Validate checks shape only, never interprets a schedule in the Go timezone.
func (request Request) Validate() error {
	if request.Identifier == "" || !uitext.Token(request.Identifier, 128) {
		return errors.New("notifications: a stable application-scoped identifier is required")
	}
	if !uitext.Plain(request.Title, 200) || !uitext.NoNUL(request.Body, 64<<10) {
		return errors.New("notifications: invalid reminder text")
	}
	switch request.Operation {
	case Cancel, Status:
		if request.Date != "" || request.Time != "" || request.Route != "" || request.Title != "" || request.Body != "" || request.Repeat != "" || len(request.Actions) != 0 {
			return errors.New("notifications: only scheduling accepts reminder content")
		}
		return nil
	case Schedule:
	default:
		return errors.New("notifications: unsupported operation")
	}
	switch request.Repeat {
	case "", RepeatEvery24Hours, RepeatEvery7Days:
	default:
		return errors.New("notifications: unsupported repeat interval")
	}
	date, dateErr := time.Parse("2006-01-02", request.Date)
	clock, timeErr := time.Parse("15:04", request.Time)
	if request.Title == "" || dateErr != nil || date.Year() < 1 || date.Format("2006-01-02") != request.Date || timeErr != nil || clock.Format("15:04") != request.Time {
		return errors.New("notifications: a title, canonical YYYY-MM-DD date and HH:MM local time are required")
	}
	if !validLocalRoute(request.Route) {
		return errors.New("notifications: a registered local route is required")
	}
	if len(request.Actions) > MaxActions {
		return errors.New("notifications: at most 3 actions are allowed")
	}
	seenActions := make(map[string]bool, len(request.Actions))
	for _, action := range request.Actions {
		if action.ID == "" || !uitext.Token(action.ID, 64) || seenActions[action.ID] {
			return errors.New("notifications: each action requires a unique identifier")
		}
		if strings.TrimSpace(action.Label) == "" || !uitext.Plain(action.Label, 48) {
			return errors.New("notifications: each action requires a plain label")
		}
		if !validLocalRoute(action.Route) {
			return errors.New("notifications: each action requires a registered local route")
		}
		seenActions[action.ID] = true
	}
	return nil
}

func validLocalRoute(route string) bool {
	parsed, err := url.ParseRequestURI(route)
	return err == nil && !parsed.IsAbs() && parsed.Host == "" && strings.HasPrefix(route, "/") && !strings.HasPrefix(route, "//") && !strings.ContainsAny(route, "#\\") && len(route) <= 4096
}
