// Package car provides a compiled service extension (gofastr.car/v1) for
// CarPlay and Android Auto distraction-optimized templates, action allowlists,
// and bounded session-lifecycle observation.
//
// Applications explicitly register Definition() with nativeui.NewWithExtensions
// and issue typed operations with Service(Request). Platform adapters own no
// app routes or arbitrary presentation code; Go owns the template definitions,
// distraction limits, and continuation handling.
package car

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// Name is the versioned service extension identity and capability.
const Name = "gofastr.car/v1"

// Distraction-optimization limits aligned with CarPlay and Android Auto rules.
const (
	MaxStackDepth       = 5
	MaxListItems        = 12
	MaxGridItems        = 8
	MaxPaneRows         = 4
	MaxActions          = 2
	MaxTitleBytes       = 64
	MaxSubtitleBytes    = 96
	MaxGridTitleBytes   = 48
	MaxActionLabelBytes = 48
	MaxEmptyTextBytes   = 128
	MaxMessageBytes     = 240
	MaxInboxEvents      = 32
)

// TemplateKind selects one of the bounded car template layouts.
type TemplateKind string

const (
	TemplateList    TemplateKind = "list"
	TemplateGrid    TemplateKind = "grid"
	TemplateMessage TemplateKind = "message"
	TemplatePane    TemplateKind = "pane"
)

// SessionState reports the observed car projection session lifecycle state.
type SessionState string

const (
	SessionDisconnected SessionState = "disconnected"
	SessionConnected    SessionState = "connected"
	SessionForeground   SessionState = "foreground"
	SessionBackground   SessionState = "background"
)

// EventKind classifies an entry in the bounded car session/action inbox.
type EventKind string

const (
	EventConnected      EventKind = "connected"
	EventDisconnected   EventKind = "disconnected"
	EventForeground     EventKind = "foreground"
	EventBackground     EventKind = "background"
	EventAction         EventKind = "action"
	EventTemplatePopped EventKind = "template-popped"
)

// Operation names one explicit gofastr.car/v1 service request.
type Operation string

const (
	Status      Operation = "status"
	SetRoot     Operation = "set-root"
	Push        Operation = "push"
	Pop         Operation = "pop"
	PopToRoot   Operation = "pop-to-root"
	Update      Operation = "update"
	NextEvent   Operation = "next-event"
	Acknowledge Operation = "acknowledge"
)

// ListItem is one row in a list template.
type ListItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	ActionID string `json:"actionId,omitempty"`
}

// GridItem is one selectable tile in a grid template.
type GridItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	ActionID string `json:"actionId"`
}

// PaneRow is one read-only informational row in a pane template.
type PaneRow struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
}

// Action is one explicit driver-accessible template action button.
type Action struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Primary bool   `json:"primary,omitempty"`
}

// Template is one bounded car template pushed to or updated on the head-unit
// template stack.
type Template struct {
	ID        string       `json:"id"`
	Kind      TemplateKind `json:"kind"`
	Title     string       `json:"title"`
	Items     []ListItem   `json:"items,omitempty"`
	EmptyText string       `json:"emptyText,omitempty"`
	GridItems []GridItem   `json:"gridItems,omitempty"`
	Message   string       `json:"message,omitempty"`
	PaneRows  []PaneRow    `json:"paneRows,omitempty"`
	Actions   []Action     `json:"actions,omitempty"`
}

// Request is one typed gofastr.car/v1 operation payload.
type Request struct {
	Operation Operation `json:"operation"`
	Template  *Template `json:"template,omitempty"`
	EventID   string    `json:"eventId,omitempty"`
}

// Event is one bounded car lifecycle or allowlisted action event read from the
// adapter's FIFO inbox.
type Event struct {
	ID              string    `json:"id"`
	SessionID       string    `json:"sessionId"`
	Kind            EventKind `json:"kind"`
	ActionID        string    `json:"actionId,omitempty"`
	TemplateID      string    `json:"templateId,omitempty"`
	TimestampMillis int64     `json:"timestampMillis"`
}

// Result is the validated outcome returned by a gofastr.car/v1 service adapter.
type Result struct {
	Available     bool         `json:"available"`
	Connected     bool         `json:"connected"`
	State         SessionState `json:"state"`
	SessionID     string       `json:"sessionId,omitempty"`
	StackDepth    int          `json:"stackDepth"`
	PendingEvents int          `json:"pendingEvents"`
	Applied       bool         `json:"applied,omitempty"`
	HasEvent      bool         `json:"hasEvent,omitempty"`
	Event         *Event       `json:"event,omitempty"`
	Acknowledged  bool         `json:"acknowledged,omitempty"`
}

//go:embed gofastr-native.extension.json GofastrCar.swift CarTemplatePolicy.swift GofastrCar.java CarTemplatePolicy.java
var assets embed.FS

// ValidSessionID reports whether id matches ^car-[0-9a-f]{32}$.
func ValidSessionID(id string) bool {
	return validPrefixedHexID(id, "car-")
}

// ValidEventID reports whether id matches ^carevt-[0-9a-f]{32}$.
func ValidEventID(id string) bool {
	return validPrefixedHexID(id, "carevt-")
}

func validPrefixedHexID(id, prefix string) bool {
	if !strings.HasPrefix(id, prefix) || len(id) != len(prefix)+32 {
		return false
	}
	for i := len(prefix); i < len(id); i++ {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func validRequiredText(value string, maxBytes int) bool {
	return strings.TrimSpace(value) != "" && uitext.Plain(value, maxBytes)
}

func validOptionalText(value string, maxBytes int) bool {
	return value == "" || uitext.Plain(value, maxBytes)
}

func validSessionState(state SessionState) bool {
	switch state {
	case SessionDisconnected, SessionConnected, SessionForeground, SessionBackground:
		return true
	default:
		return false
	}
}

// Validate checks distraction bounds, allowed fields per kind, text limits,
// and duplicate identifiers on template.
func (template Template) Validate() error {
	if !behavior.SafeToken(template.ID) {
		return errors.New("car: invalid template id")
	}
	if !validRequiredText(template.Title, MaxTitleBytes) {
		return errors.New("car: invalid template title")
	}
	if len(template.Actions) > MaxActions {
		return fmt.Errorf("car: template actions exceed limit of %d", MaxActions)
	}
	if err := validateActions(template.Actions); err != nil {
		return err
	}
	switch template.Kind {
	case TemplateList:
		if len(template.GridItems) > 0 || template.Message != "" || len(template.PaneRows) > 0 {
			return errors.New("car: list template cannot include gridItems, message, or paneRows")
		}
		if len(template.Items) > MaxListItems {
			return fmt.Errorf("car: list items exceed limit of %d", MaxListItems)
		}
		if !validOptionalText(template.EmptyText, MaxEmptyTextBytes) {
			return errors.New("car: invalid list emptyText")
		}
		seen := make(map[string]bool, len(template.Items))
		for _, item := range template.Items {
			if !behavior.SafeToken(item.ID) || seen[item.ID] {
				return errors.New("car: invalid or duplicate list item id")
			}
			seen[item.ID] = true
			if !validRequiredText(item.Title, MaxTitleBytes) {
				return errors.New("car: invalid list item title")
			}
			if !validOptionalText(item.Subtitle, MaxSubtitleBytes) {
				return errors.New("car: invalid list item subtitle")
			}
			if item.ActionID != "" && !behavior.SafeToken(item.ActionID) {
				return errors.New("car: invalid list item actionId")
			}
		}
		return nil

	case TemplateGrid:
		if len(template.Items) > 0 || template.EmptyText != "" || template.Message != "" || len(template.PaneRows) > 0 {
			return errors.New("car: grid template cannot include items, emptyText, message, or paneRows")
		}
		if len(template.GridItems) < 1 || len(template.GridItems) > MaxGridItems {
			return fmt.Errorf("car: grid template requires 1 to %d gridItems", MaxGridItems)
		}
		seen := make(map[string]bool, len(template.GridItems))
		for _, item := range template.GridItems {
			if !behavior.SafeToken(item.ID) || seen[item.ID] {
				return errors.New("car: invalid or duplicate grid item id")
			}
			seen[item.ID] = true
			if !validRequiredText(item.Title, MaxGridTitleBytes) {
				return errors.New("car: invalid grid item title")
			}
			if !behavior.SafeToken(item.ActionID) {
				return errors.New("car: grid item requires a valid actionId")
			}
		}
		return nil

	case TemplateMessage:
		if len(template.Items) > 0 || template.EmptyText != "" || len(template.GridItems) > 0 || len(template.PaneRows) > 0 {
			return errors.New("car: message template cannot include items, emptyText, gridItems, or paneRows")
		}
		if !validRequiredText(template.Message, MaxMessageBytes) {
			return errors.New("car: message template requires plain message text within byte limit")
		}
		if len(template.Actions) < 1 {
			return errors.New("car: message template requires 1 to 2 actions")
		}
		return nil

	case TemplatePane:
		if len(template.Items) > 0 || template.EmptyText != "" || len(template.GridItems) > 0 || template.Message != "" {
			return errors.New("car: pane template cannot include items, emptyText, gridItems, or message")
		}
		if len(template.PaneRows) < 1 || len(template.PaneRows) > MaxPaneRows {
			return fmt.Errorf("car: pane template requires 1 to %d paneRows", MaxPaneRows)
		}
		if len(template.Actions) < 1 {
			return errors.New("car: pane template requires 1 to 2 actions")
		}
		seen := make(map[string]bool, len(template.PaneRows))
		for _, row := range template.PaneRows {
			if !behavior.SafeToken(row.ID) || seen[row.ID] {
				return errors.New("car: invalid or duplicate pane row id")
			}
			seen[row.ID] = true
			if !validRequiredText(row.Title, MaxTitleBytes) {
				return errors.New("car: invalid pane row title")
			}
			if !validOptionalText(row.Subtitle, MaxSubtitleBytes) {
				return errors.New("car: invalid pane row subtitle")
			}
		}
		return nil

	default:
		return fmt.Errorf("car: unsupported template kind %q", template.Kind)
	}
}

func validateActions(actions []Action) error {
	seen := make(map[string]bool, len(actions))
	primaries := 0
	for _, action := range actions {
		if !behavior.SafeToken(action.ID) || seen[action.ID] {
			return errors.New("car: invalid or duplicate action id")
		}
		seen[action.ID] = true
		if !validRequiredText(action.Label, MaxActionLabelBytes) {
			return errors.New("car: invalid action label")
		}
		if action.Primary {
			primaries++
			if primaries > 1 {
				return errors.New("car: at most one primary action is allowed per template")
			}
		}
	}
	return nil
}

// Validate checks the event's opaque IDs, timestamp, and kind-specific fields.
func (event Event) Validate() error {
	if !ValidEventID(event.ID) {
		return errors.New("car: invalid event id")
	}
	if !ValidSessionID(event.SessionID) {
		return errors.New("car: invalid event sessionId")
	}
	if event.TimestampMillis <= 0 {
		return errors.New("car: event timestampMillis must be positive")
	}
	switch event.Kind {
	case EventConnected, EventDisconnected, EventForeground, EventBackground:
		if event.ActionID != "" || event.TemplateID != "" {
			return errors.New("car: lifecycle event cannot include actionId or templateId")
		}
		return nil
	case EventAction:
		if !behavior.SafeToken(event.ActionID) || !behavior.SafeToken(event.TemplateID) {
			return errors.New("car: action event requires valid actionId and templateId")
		}
		return nil
	case EventTemplatePopped:
		if event.ActionID != "" || !behavior.SafeToken(event.TemplateID) {
			return errors.New("car: template-popped event requires templateId and forbids actionId")
		}
		return nil
	default:
		return fmt.Errorf("car: unsupported event kind %q", event.Kind)
	}
}

// Validate checks request operation and cross-operation field restrictions.
func (request Request) Validate() error {
	switch request.Operation {
	case Status, Pop, PopToRoot, NextEvent:
		if request.Template != nil || request.EventID != "" {
			return fmt.Errorf("car: %s forbids template and eventId", request.Operation)
		}
		return nil
	case SetRoot, Push, Update:
		if request.Template == nil {
			return fmt.Errorf("car: %s requires a template", request.Operation)
		}
		if request.EventID != "" {
			return fmt.Errorf("car: %s forbids eventId", request.Operation)
		}
		return request.Template.Validate()
	case Acknowledge:
		if request.Template != nil {
			return errors.New("car: acknowledge forbids template")
		}
		if !ValidEventID(request.EventID) {
			return errors.New("car: acknowledge requires a valid eventId")
		}
		return nil
	default:
		return fmt.Errorf("car: unsupported operation %q", request.Operation)
	}
}

// Accept validates a completed adapter result against the request that asked
// for it.
func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	if !validSessionState(result.State) {
		return fmt.Errorf("car: invalid session state %q", result.State)
	}
	if result.StackDepth < 0 || result.StackDepth > MaxStackDepth {
		return fmt.Errorf("car: stackDepth %d out of range 0..%d", result.StackDepth, MaxStackDepth)
	}
	if result.PendingEvents < 0 || result.PendingEvents > MaxInboxEvents {
		return fmt.Errorf("car: pendingEvents %d out of range 0..%d", result.PendingEvents, MaxInboxEvents)
	}
	if !result.Available {
		if result.Connected || result.State != SessionDisconnected || result.SessionID != "" || result.StackDepth != 0 {
			return errors.New("car: unavailable projection cannot report an active session or stack")
		}
	}
	if result.State == SessionDisconnected {
		if result.Connected || result.SessionID != "" || result.StackDepth != 0 {
			return errors.New("car: disconnected state cannot report connected, sessionId, or non-zero stackDepth")
		}
	} else {
		if !result.Available || !result.Connected || !ValidSessionID(result.SessionID) {
			return errors.New("car: active session state requires available, connected, and valid sessionId")
		}
	}

	switch request.Operation {
	case Status:
		if result.Applied || result.HasEvent || result.Event != nil || result.Acknowledged {
			return errors.New("car: status forbids applied, hasEvent, event, and acknowledged")
		}
		return nil

	case SetRoot:
		if result.HasEvent || result.Event != nil || result.Acknowledged {
			return errors.New("car: set-root forbids hasEvent, event, and acknowledged")
		}
		if result.Applied && (!result.Connected || result.StackDepth != 1) {
			return errors.New("car: applied set-root must report connected with stackDepth 1")
		}
		return nil

	case Push:
		if result.HasEvent || result.Event != nil || result.Acknowledged {
			return errors.New("car: push forbids hasEvent, event, and acknowledged")
		}
		if result.Applied && (!result.Connected || result.StackDepth < 2 || result.StackDepth > MaxStackDepth) {
			return errors.New("car: applied push must report connected with stackDepth 2..5")
		}
		return nil

	case Pop:
		if result.HasEvent || result.Event != nil || result.Acknowledged {
			return errors.New("car: pop forbids hasEvent, event, and acknowledged")
		}
		if result.Applied && (!result.Connected || result.StackDepth < 1 || result.StackDepth >= MaxStackDepth) {
			return errors.New("car: applied pop must report connected with stackDepth 1..4")
		}
		return nil

	case PopToRoot:
		if result.HasEvent || result.Event != nil || result.Acknowledged {
			return errors.New("car: pop-to-root forbids hasEvent, event, and acknowledged")
		}
		if result.Applied && (!result.Connected || result.StackDepth != 1) {
			return errors.New("car: applied pop-to-root must report connected with stackDepth 1")
		}
		return nil

	case Update:
		if result.HasEvent || result.Event != nil || result.Acknowledged {
			return errors.New("car: update forbids hasEvent, event, and acknowledged")
		}
		if result.Applied && (!result.Connected || result.StackDepth < 1 || result.StackDepth > MaxStackDepth) {
			return errors.New("car: applied update must report connected with stackDepth 1..5")
		}
		return nil

	case NextEvent:
		if result.Applied || result.Acknowledged {
			return errors.New("car: next-event forbids applied and acknowledged")
		}
		if result.HasEvent {
			if result.Event == nil {
				return errors.New("car: next-event with hasEvent requires event")
			}
			if result.PendingEvents < 1 {
				return errors.New("car: next-event with hasEvent requires pendingEvents >= 1")
			}
			return result.Event.Validate()
		}
		if result.Event != nil {
			return errors.New("car: next-event without hasEvent forbids event")
		}
		if result.PendingEvents != 0 {
			return errors.New("car: next-event without hasEvent must report pendingEvents 0")
		}
		return nil

	case Acknowledge:
		if result.Applied || result.HasEvent || result.Event != nil {
			return errors.New("car: acknowledge forbids applied, hasEvent, and event")
		}
		return nil

	default:
		return fmt.Errorf("car: unsupported operation %q", request.Operation)
	}
}

// Service builds a validated extension.ServiceOperation for
// nativeui.ServiceRequest.Extension.
func Service(req Request) (*extension.ServiceOperation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if len(payload) > extension.MaxPayload {
		return nil, fmt.Errorf("car: encoded payload exceeds %d bytes", extension.MaxPayload)
	}
	return &extension.ServiceOperation{Name: Name, Payload: string(payload)}, nil
}

// DecodeResult strictly decodes nativeui.ServiceResult.Extension from a
// completed gofastr.car/v1 service result.
func DecodeResult(raw string) (Result, error) {
	var result Result
	if err := extension.DecodeResult(raw, &result); err != nil {
		return Result{}, err
	}
	if !validSessionState(result.State) {
		return Result{}, fmt.Errorf("car: invalid session state %q", result.State)
	}
	if result.StackDepth < 0 || result.StackDepth > MaxStackDepth {
		return Result{}, fmt.Errorf("car: stackDepth %d out of range 0..%d", result.StackDepth, MaxStackDepth)
	}
	if result.PendingEvents < 0 || result.PendingEvents > MaxInboxEvents {
		return Result{}, fmt.Errorf("car: pendingEvents %d out of range 0..%d", result.PendingEvents, MaxInboxEvents)
	}
	if result.Event != nil {
		if err := result.Event.Validate(); err != nil {
			return Result{}, err
		}
	}
	return result, nil
}

func decodeRequest(operation extension.ServiceOperation) (Request, error) {
	if operation.Name != Name {
		return Request{}, errors.New("car: unexpected extension identity")
	}
	var req Request
	if err := extension.Decode(operation.Payload, &req); err != nil {
		return Request{}, err
	}
	return req, req.Validate()
}

// Definition supplies the embedded manifest, iOS and Android adapter sources,
// and authoritative Go request/result validators for nativeui.NewWithExtensions.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest: manifest,
		Assets:   assets,
		ValidateService: func(operation extension.ServiceOperation) error {
			_, err := decodeRequest(operation)
			return err
		},
		AcceptService: func(operation extension.ServiceOperation, raw string) error {
			req, err := decodeRequest(operation)
			if err != nil {
				return err
			}
			var res Result
			if err := extension.DecodeResult(raw, &res); err != nil {
				return err
			}
			return req.Accept(res)
		},
	}
}
