package nativeui

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/extension"
)

// ExtensionEvent is a payload a compiled extension's native adapter sent to
// Go without a pending request: a sensor reading, a hardware button, a
// background download finishing. Swift adapters send one with
// MobileExtensionHost.emitEvent and Android adapters with
// ExtensionHost.emitExtensionEvent.
type ExtensionEvent struct {
	// Name is the registered extension that sent the event.
	Name string
	// Payload is a JSON object of at most extension.MaxServiceResult bytes.
	Payload json.RawMessage
}

// Decode unmarshals the payload into value.
func (event ExtensionEvent) Decode(value any) error {
	return json.Unmarshal(event.Payload, value)
}

// extensionEventWire is the renderer's form: the payload travels as JSON
// text so both renderers send the adapter's object unchanged.
type extensionEventWire struct {
	Name    string `json:"name"`
	Payload string `json:"payload"`
}

// SubscribeExtension receives events the named extension's adapters emit
// while a native renderer with app events is connected. Up to 64 events are
// buffered per subscriber; when a slow reader falls behind, the oldest is
// dropped. A name that is not a valid extension name returns a closed
// channel. Cancel discards pending events and closes the channel. Cancel is
// safe to call twice.
func (events *AppEvents) SubscribeExtension(name string) (<-chan ExtensionEvent, func()) {
	events.mu.Lock()
	defer events.mu.Unlock()
	if !extension.ValidName(name) {
		ch := make(chan ExtensionEvent)
		close(ch)
		return ch, func() {}
	}
	if events.extensions == nil {
		events.extensions = make(map[string]*eventQueue[ExtensionEvent])
	}
	queue := events.extensions[name]
	if queue == nil {
		queue = &eventQueue[ExtensionEvent]{}
		events.extensions[name] = queue
	}
	ch := queue.subscribe(events.closed)
	return ch, func() {
		events.mu.Lock()
		defer events.mu.Unlock()
		queue.cancel(ch)
		if len(queue.subscribers) == 0 && events.extensions[name] == queue {
			delete(events.extensions, name)
		}
	}
}

// validExtensionEventPayload reports whether text is a JSON object of at
// most extension.MaxServiceResult bytes.
func validExtensionEventPayload(text string) bool {
	if len(text) > extension.MaxServiceResult || !utf8.ValidString(text) || !json.Valid([]byte(text)) {
		return false
	}
	trimmed := bytes.TrimLeft([]byte(text), " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// offerExtension delivers an event to the name's subscribers. The caller
// holds events.mu.
func (events *AppEvents) offerExtension(event ExtensionEvent) {
	if queue := events.extensions[event.Name]; queue != nil {
		queue.offer(event)
	}
}

func (events *AppEvents) closeExtensions() {
	for name, queue := range events.extensions {
		queue.close()
		delete(events.extensions, name)
	}
}
