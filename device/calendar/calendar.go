// Package calendar defines bounded calendar event operations.
//
// Edit opens the system editor for a new event. The platform may report its
// outcome without returning an event identifier. Other operations use the
// platform calendar store directly. Discover support through calendar/v1.
package calendar

import (
	"errors"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type Operation string

const (
	Status    Operation = "status"
	Add       Operation = "add"
	Read      Operation = "read"
	Edit      Operation = "edit"
	Calendars Operation = "calendars" // Lists writable event calendars.
	Update    Operation = "update"    // Replaces the editable fields of an existing event.
	Delete    Operation = "delete"

	DefaultLimit = 20
	MaxLimit     = 100
)

type Event struct {
	Identifier string    `json:"identifier,omitempty"`
	Title      string    `json:"title"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	AllDay     bool      `json:"allDay"`
	Location   string    `json:"location,omitempty"`
	Notes      string    `json:"notes,omitempty"`
	// CanModify indicates a read result can be passed to Update or Delete.
	CanModify bool `json:"canModify,omitempty"`
}

// Destination is a writable event calendar returned by Calendars.
type Destination struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
}

// EditorOutcome records what the host observed when the system editor closed.
type EditorOutcome string

const (
	EditorClosed  EditorOutcome = "closed" // The save outcome is unknown.
	EditorSaved   EditorOutcome = "saved"
	EditorDeleted EditorOutcome = "deleted"
)

type Request struct {
	Operation Operation `json:"operation"`
	Event     *Event    `json:"event,omitempty"`
	From      time.Time `json:"from,omitzero"`
	To        time.Time `json:"to,omitzero"`
	Limit     int       `json:"limit,omitempty"`
	// Identifier selects an existing event for Update or Delete.
	Identifier string `json:"identifier,omitempty"`
	// CalendarIdentifier selects a writable destination for Add, Edit or Update.
	CalendarIdentifier string `json:"calendarIdentifier,omitempty"`
}

type Result struct {
	Authorization string        `json:"authorization,omitempty"`
	Identifier    string        `json:"identifier,omitempty"`
	Events        []Event       `json:"events,omitempty"`
	Calendars     []Destination `json:"calendars,omitempty"`
	// An omitted EditorOutcome also means the save outcome is unknown.
	EditorOutcome EditorOutcome `json:"editorOutcome,omitempty"`
}

func validID(id string) bool { return strings.TrimSpace(id) != "" && uitext.Plain(id, 512) }

func (event Event) validate(result bool) error {
	if !uitext.Plain(event.Title, 200) || strings.TrimSpace(event.Title) == "" || !uitext.Plain(event.Location, 200) || !uitext.Plain(event.Notes, 2000) || event.Start.IsZero() || event.End.IsZero() || event.End.Before(event.Start) || event.Start.Year() < 1 || event.End.Year() > 9999 || (result && !validID(event.Identifier)) || (!result && (event.Identifier != "" || event.CanModify)) {
		return errors.New("calendar: invalid event")
	}
	return nil
}

// allDayBounds reports whether both times fall on midnight in their own
// offsets and end is a later day: the editor receives whole calendar dates.
func allDayBounds(start, end time.Time) bool {
	midnight := func(t time.Time) bool {
		return t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0
	}
	if !midnight(start) || !midnight(end) {
		return false
	}
	sy, sm, sd := start.Date()
	ey, em, ed := end.Date()
	return time.Date(ey, em, ed, 0, 0, 0, 0, time.UTC).After(time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC))
}

func (request Request) EffectiveLimit() int {
	if request.Limit == 0 {
		return DefaultLimit
	}
	return request.Limit
}

func (request Request) Validate() error {
	if request.Operation != Read && (!request.From.IsZero() || !request.To.IsZero() || request.Limit != 0) {
		return errors.New("calendar: unexpected range")
	}
	switch request.Operation {
	case Update, Delete:
		if !validID(request.Identifier) {
			return errors.New("calendar: valid event identifier required")
		}
	default:
		if request.Identifier != "" {
			return errors.New("calendar: unexpected event identifier")
		}
	}
	switch request.Operation {
	case Status, Calendars, Delete, Read:
		if request.Event != nil || request.CalendarIdentifier != "" {
			return errors.New("calendar: unexpected event or destination")
		}
		if request.Operation == Read && (request.From.IsZero() || request.To.IsZero() || !request.To.After(request.From) || request.To.Sub(request.From) > 366*24*time.Hour || request.From.Year() < 1 || request.To.Year() > 9999 || request.Limit < 0 || request.Limit > MaxLimit) {
			return errors.New("calendar: invalid range or limit")
		}
	case Add, Edit, Update:
		if request.CalendarIdentifier != "" && !validID(request.CalendarIdentifier) {
			return errors.New("calendar: invalid destination identifier")
		}
		if request.Event == nil {
			return errors.New("calendar: event required")
		}
		if err := request.Event.validate(false); err != nil {
			return err
		}
		if request.Operation != Add && request.Event.AllDay && !allDayBounds(request.Event.Start, request.Event.End) {
			return errors.New("calendar: all-day events need midnight boundaries and a positive span")
		}
	default:
		return errors.New("calendar: unknown operation")
	}
	return nil
}

func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	op := request.Operation
	if (op != Status && result.Authorization != "") ||
		(op != Add && op != Update && result.Identifier != "") ||
		(op != Edit && result.EditorOutcome != "") ||
		(op != Calendars && result.Calendars != nil) ||
		(op != Read && result.Events != nil) {
		return errors.New("calendar: unexpected result fields")
	}
	switch op {
	case Status:
		switch result.Authorization {
		case "full", "writeOnly", "denied", "restricted", "notDetermined":
			return nil
		}
	case Add, Update:
		if validID(result.Identifier) {
			return nil
		}
	case Edit:
		switch result.EditorOutcome {
		case "", EditorClosed, EditorSaved, EditorDeleted:
			return nil
		}
	case Delete:
		return nil
	case Calendars:
		if len(result.Calendars) > MaxLimit {
			break
		}
		seen := make(map[string]bool, len(result.Calendars))
		for _, destination := range result.Calendars {
			if !validID(destination.Identifier) || !uitext.Plain(destination.Title, 200) ||
				strings.TrimSpace(destination.Title) == "" || seen[destination.Identifier] {
				return errors.New("calendar: invalid destination")
			}
			seen[destination.Identifier] = true
		}
		return nil
	case Read:
		if len(result.Events) > request.EffectiveLimit() {
			break
		}
		for _, event := range result.Events {
			if err := event.validate(true); err != nil {
				return err
			}
			if !event.Start.Before(request.To) || event.End.Before(request.From) {
				return errors.New("calendar: unrelated event")
			}
		}
		return nil
	}
	return errors.New("calendar: invalid result")
}
