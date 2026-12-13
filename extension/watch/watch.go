// Package watch provides an app-owned watch companion messaging and
// state-update compiled service extension (gofastr.watch/v1).
//
// Applications explicitly register Definition() with nativeui.NewWithExtensions
// and issue bounded service operations through Service(req). Inbound messages
// from a watch companion stay in an app-private bounded inbox until Go reads
// them with NextMessage and settles them with Acknowledge.
package watch

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

//go:embed gofastr-native.extension.json GofastrWatch.java WatchCompanionPolicy.java GofastrWatch.swift WatchCompanionPolicy.swift
var assets embed.FS

// Name is the versioned service extension identity and capability.
const Name = "gofastr.watch/v1"

// Operation identifies one watch companion service request.
type Operation string

const (
	// Status reads a no-prompt companion availability and queue snapshot.
	Status Operation = "status"
	// UpdateState publishes a monotonic app-owned key-value state snapshot.
	UpdateState Operation = "update-state"
	// SendMessage sends a bounded foreground message to a reachable companion.
	SendMessage Operation = "send-message"
	// NextMessage peeks the oldest unacknowledged watch-originated message.
	NextMessage Operation = "next-message"
	// Acknowledge removes a processed message ID from the watch inbox.
	Acknowledge Operation = "acknowledge"
)

// Bounded contract limits shared by the Go policy and native adapter.
const (
	MaxStateEntries      = 32
	MaxKeyBytes          = 64
	MaxValueBytes        = 1024
	MaxMessageTopicBytes = 64
	MaxInboxEntries      = 32
	MaxTimeoutMillis     = 10000
	DefaultTimeoutMillis = 5000

	// MaxRequestBytes bounds the complete JSON request, including escaped fields.
	MaxRequestBytes = extension.MaxPayload
	// MaxReplyBytes bounds the UTF-8 payload of a transport reply.
	MaxReplyBytes = 8192
	// MaxInboxPayloadBytes bounds the UTF-8 payload of one inbound message.
	MaxInboxPayloadBytes = 8192
)

var messageIDPattern = regexp.MustCompile(`^wmsg-[0-9a-f]{32}$`)

// ValidMessageID reports whether id is a well-formed opaque watch message ID.
func ValidMessageID(id string) bool {
	return messageIDPattern.MatchString(id)
}

func validToken(value string, maxBytes int) bool {
	return len(value) > 0 && uitext.Plain(value, maxBytes)
}

// Request describes one watch companion service operation.
type Request struct {
	Operation     Operation         `json:"operation"`
	Revision      int64             `json:"revision,omitempty"`
	Entries       map[string]string `json:"entries,omitempty"`
	Topic         string            `json:"topic,omitempty"`
	Payload       string            `json:"payload,omitempty"`
	TimeoutMillis int               `json:"timeoutMillis,omitempty"`
	MessageID     string            `json:"messageId,omitempty"`
}

// Message is one watch-originated inbound message held in the app-private inbox.
type Message struct {
	ID               string `json:"id"`
	Topic            string `json:"topic"`
	Payload          string `json:"payload"`
	ReceivedAtMillis int64  `json:"receivedAtMillis"`
}

// Result is the typed JSON result returned by a completed watch service request.
type Result struct {
	Paired             bool     `json:"paired,omitempty"`
	CompanionInstalled bool     `json:"companionInstalled,omitempty"`
	Reachable          bool     `json:"reachable,omitempty"`
	StateRevision      int64    `json:"stateRevision,omitempty"`
	PendingMessages    int      `json:"pendingMessages,omitempty"`
	AcceptedRevision   int64    `json:"acceptedRevision,omitempty"`
	Delivered          bool     `json:"delivered,omitempty"`
	MessageID          string   `json:"messageId,omitempty"`
	ReplyPayload       string   `json:"replyPayload,omitempty"`
	HasMessage         bool     `json:"hasMessage,omitempty"`
	Message            *Message `json:"message,omitempty"`
}

// Validate checks that message has a valid opaque ID, topic, payload, and timestamp.
func (message Message) Validate() error {
	if !ValidMessageID(message.ID) {
		return errors.New("watch: invalid message identifier")
	}
	if !validToken(message.Topic, MaxMessageTopicBytes) {
		return errors.New("watch: invalid message topic")
	}
	if !uitext.NoNUL(message.Payload, MaxInboxPayloadBytes) {
		return errors.New("watch: invalid or oversized message payload")
	}
	if message.ReceivedAtMillis <= 0 {
		return errors.New("watch: message received timestamp must be positive")
	}
	return nil
}

// Validate checks request fields and the encoded request size, including defaults.
func (request Request) Validate() error {
	_, err := request.encode()
	return err
}

func (request Request) validateFields() error {
	switch request.Operation {
	case Status:
		if request.Revision != 0 || request.Entries != nil || request.Topic != "" || request.Payload != "" || request.TimeoutMillis != 0 || request.MessageID != "" {
			return errors.New("watch: status takes no additional fields")
		}
		return nil

	case UpdateState:
		if request.Topic != "" || request.Payload != "" || request.TimeoutMillis != 0 || request.MessageID != "" {
			return errors.New("watch: update-state accepts only revision and entries")
		}
		if request.Revision < 1 {
			return errors.New("watch: update-state requires revision >= 1")
		}
		if len(request.Entries) > MaxStateEntries {
			return fmt.Errorf("watch: state exceeds %d entries", MaxStateEntries)
		}
		for key, value := range request.Entries {
			if !validToken(key, MaxKeyBytes) {
				return errors.New("watch: invalid state entry key")
			}
			if !uitext.NoNUL(value, MaxValueBytes) {
				return errors.New("watch: invalid or oversized state entry value")
			}
		}
		return nil

	case SendMessage:
		if request.Revision != 0 || request.Entries != nil || request.MessageID != "" {
			return errors.New("watch: send-message accepts only topic, payload and timeoutMillis")
		}
		if !validToken(request.Topic, MaxMessageTopicBytes) {
			return errors.New("watch: invalid message topic")
		}
		if !uitext.NoNUL(request.Payload, MaxRequestBytes) {
			return errors.New("watch: invalid or oversized message payload")
		}
		if request.TimeoutMillis < 0 || request.TimeoutMillis > MaxTimeoutMillis {
			return fmt.Errorf("watch: timeoutMillis must be between 1 and %d", MaxTimeoutMillis)
		}
		return nil

	case NextMessage:
		if request.Revision != 0 || request.Entries != nil || request.Topic != "" || request.Payload != "" || request.TimeoutMillis != 0 || request.MessageID != "" {
			return errors.New("watch: next-message takes no additional fields")
		}
		return nil

	case Acknowledge:
		if request.Revision != 0 || request.Entries != nil || request.Topic != "" || request.Payload != "" || request.TimeoutMillis != 0 {
			return errors.New("watch: acknowledge accepts only messageId")
		}
		if !ValidMessageID(request.MessageID) {
			return errors.New("watch: acknowledge requires a valid messageId")
		}
		return nil

	default:
		return fmt.Errorf("watch: unsupported operation %q", request.Operation)
	}
}

func (request Request) encode() ([]byte, error) {
	if request.Operation == SendMessage && request.TimeoutMillis == 0 {
		request.TimeoutMillis = DefaultTimeoutMillis
	}
	if err := request.validateFields(); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if len(encoded) > MaxRequestBytes {
		return nil, fmt.Errorf("watch: encoded service payload exceeds %d bytes", MaxRequestBytes)
	}
	return encoded, nil
}

// Service builds a validated extension.ServiceOperation for nativeui.ServiceRequest.Extension.
func Service(request Request) (*extension.ServiceOperation, error) {
	encoded, err := request.encode()
	if err != nil {
		return nil, err
	}
	return &extension.ServiceOperation{
		Name:    Name,
		Payload: string(encoded),
	}, nil
}

// DecodeResult strictly decodes a completed nativeui.ServiceResult.Extension JSON object.
func DecodeResult(raw string) (Result, error) {
	var result Result
	if _, err := decodeObjectKeys(raw, extension.MaxServiceResult); err != nil {
		return result, err
	}
	if err := extension.DecodeResult(raw, &result); err != nil {
		return result, err
	}
	if result.StateRevision < 0 || result.AcceptedRevision < 0 {
		return result, errors.New("watch: negative revision")
	}
	if result.PendingMessages < 0 || result.PendingMessages > MaxInboxEntries {
		return result, fmt.Errorf("watch: pendingMessages must be between 0 and %d", MaxInboxEntries)
	}
	if result.MessageID != "" && !ValidMessageID(result.MessageID) {
		return result, errors.New("watch: invalid messageId")
	}
	if !uitext.NoNUL(result.ReplyPayload, MaxReplyBytes) {
		return result, errors.New("watch: invalid or oversized replyPayload")
	}
	if result.Message != nil {
		if err := result.Message.Validate(); err != nil {
			return result, err
		}
	}
	return result, nil
}

// Accept checks that a completed Result matches the Request that asked for it.
func (request Request) Accept(result Result) error {
	if err := request.Validate(); err != nil {
		return err
	}
	return request.acceptResult(result)
}

func (request Request) acceptResult(result Result) error {
	switch request.Operation {
	case Status:
		if result.AcceptedRevision != 0 || result.Delivered || result.MessageID != "" || result.ReplyPayload != "" || result.HasMessage || result.Message != nil {
			return errors.New("watch: status result contains unexpected fields")
		}
		if result.StateRevision < 0 {
			return errors.New("watch: negative stateRevision")
		}
		if result.PendingMessages < 0 || result.PendingMessages > MaxInboxEntries {
			return fmt.Errorf("watch: pendingMessages must be between 0 and %d", MaxInboxEntries)
		}
		if result.Reachable && (!result.Paired || !result.CompanionInstalled) {
			return errors.New("watch: reachable companion must be paired and installed")
		}
		return nil

	case UpdateState:
		if result.Paired || result.CompanionInstalled || result.Reachable || result.StateRevision != 0 || result.PendingMessages != 0 || result.MessageID != "" || result.ReplyPayload != "" || result.HasMessage || result.Message != nil {
			return errors.New("watch: update-state result contains unexpected fields")
		}
		if result.AcceptedRevision != request.Revision {
			return errors.New("watch: acceptedRevision must match requested revision")
		}
		return nil

	case SendMessage:
		if result.Paired || result.CompanionInstalled || result.Reachable || result.StateRevision != 0 || result.PendingMessages != 0 || result.AcceptedRevision != 0 || result.Delivered || result.HasMessage || result.Message != nil {
			return errors.New("watch: send-message result contains unexpected fields")
		}
		if !ValidMessageID(result.MessageID) {
			return errors.New("watch: send-message requires a valid messageId")
		}
		if !uitext.NoNUL(result.ReplyPayload, MaxReplyBytes) {
			return errors.New("watch: invalid or oversized replyPayload")
		}
		return nil

	case NextMessage:
		if result.Paired || result.CompanionInstalled || result.Reachable || result.StateRevision != 0 || result.PendingMessages != 0 || result.AcceptedRevision != 0 || result.Delivered || result.MessageID != "" || result.ReplyPayload != "" {
			return errors.New("watch: next-message result contains unexpected fields")
		}
		if result.HasMessage {
			if result.Message == nil {
				return errors.New("watch: hasMessage requires a message payload")
			}
			return result.Message.Validate()
		}
		if result.Message != nil {
			return errors.New("watch: unexpected message when hasMessage is false")
		}
		return nil

	case Acknowledge:
		if result.Paired || result.CompanionInstalled || result.Reachable || result.StateRevision != 0 || result.AcceptedRevision != 0 || result.Delivered || result.ReplyPayload != "" || result.HasMessage || result.Message != nil {
			return errors.New("watch: acknowledge result contains unexpected fields")
		}
		if result.MessageID != request.MessageID {
			return errors.New("watch: acknowledged messageId must match request")
		}
		if result.PendingMessages < 0 || result.PendingMessages > MaxInboxEntries {
			return fmt.Errorf("watch: pendingMessages must be between 0 and %d", MaxInboxEntries)
		}
		return nil

	default:
		return fmt.Errorf("watch: unsupported operation %q", request.Operation)
	}
}

var (
	requestAllowedKeys = map[Operation]map[string]bool{
		Status:      {"operation": true},
		UpdateState: {"operation": true, "revision": true, "entries": true},
		SendMessage: {"operation": true, "topic": true, "payload": true, "timeoutMillis": true},
		NextMessage: {"operation": true},
		Acknowledge: {"operation": true, "messageId": true},
	}
	resultAllowedKeys = map[Operation]map[string]bool{
		Status:      {"paired": true, "companionInstalled": true, "reachable": true, "stateRevision": true, "pendingMessages": true},
		UpdateState: {"acceptedRevision": true, "delivered": true},
		SendMessage: {"messageId": true, "replyPayload": true},
		NextMessage: {"hasMessage": true, "message": true},
		Acknowledge: {"messageId": true, "pendingMessages": true},
	}
)

func decodeObjectKeys(raw string, maximum int) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || len(raw) > maximum {
		return nil, errors.New("watch: invalid JSON payload size")
	}
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return nil, errors.New("watch: JSON payload must be an object")
	}
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	var fields map[string]json.RawMessage
	if err := decoder.Decode(&fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("watch: JSON payload must be an object")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("watch: trailing JSON content")
	}
	return fields, nil
}

func checkAllowedKeys(fields map[string]json.RawMessage, allowed map[string]bool, label string) error {
	for key := range fields {
		if !allowed[key] {
			return fmt.Errorf("watch: forbidden %s field %q", label, key)
		}
	}
	return nil
}

func decodeServiceRequest(operation extension.ServiceOperation) (Request, error) {
	var request Request
	if operation.Name != Name {
		return request, errors.New("watch: unexpected extension identity")
	}
	keys, err := decodeObjectKeys(operation.Payload, MaxRequestBytes)
	if err != nil {
		return request, err
	}
	if err := extension.Decode(operation.Payload, &request); err != nil {
		return request, err
	}
	allowed, ok := requestAllowedKeys[request.Operation]
	if !ok {
		return request, fmt.Errorf("watch: unsupported operation %q", request.Operation)
	}
	if err := checkAllowedKeys(keys, allowed, string(request.Operation)+" request"); err != nil {
		return request, err
	}
	if err := request.validateFields(); err != nil {
		return request, err
	}
	if request.Operation == SendMessage && (request.TimeoutMillis < 1 || request.TimeoutMillis > MaxTimeoutMillis) {
		return request, fmt.Errorf("watch: send-message timeoutMillis must be between 1 and %d", MaxTimeoutMillis)
	}
	return request, nil
}

func validateService(operation extension.ServiceOperation) error {
	_, err := decodeServiceRequest(operation)
	return err
}

func acceptService(operation extension.ServiceOperation, raw string) error {
	request, err := decodeServiceRequest(operation)
	if err != nil {
		return err
	}
	keys, err := decodeObjectKeys(raw, extension.MaxServiceResult)
	if err != nil {
		return err
	}
	if err := checkAllowedKeys(keys, resultAllowedKeys[request.Operation], string(request.Operation)+" result"); err != nil {
		return err
	}
	result, err := DecodeResult(raw)
	if err != nil {
		return err
	}
	if request.Operation == NextMessage && !result.HasMessage {
		if _, present := keys["message"]; present {
			return errors.New("watch: next-message cannot include message when hasMessage is false")
		}
	}
	return request.acceptResult(result)
}

// Definition returns the compiled service extension definition for gofastr.watch/v1.
// Register it explicitly per app with nativeui.NewWithExtensions.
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
		Manifest:        manifest,
		Assets:          assets,
		ValidateService: validateService,
		AcceptService:   acceptService,
	}
}
