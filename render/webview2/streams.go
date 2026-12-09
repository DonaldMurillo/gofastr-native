package webview2

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"
)

// WebView2 reads a WebResourceRequested response's body to the end before
// the page sees any of it, so an endless Server-Sent Events answer served
// that way never delivers an event. The host instead runs eventsource.js
// in every document: an EventSource for the app's origin asks the host,
// over web messages, to open the stream with Open, and the host posts the
// body back in chunks.

//go:embed eventsource.js
var eventSourceJS string

// documentScript is the script the host adds to every document.
func documentScript() string {
	return strings.Replace(eventSourceJS, "__ORIGIN__", strconv.Quote(Origin), 1)
}

// streamMessage is one eventsource.js message, either way.
type streamMessage struct {
	Stream string `json:"stream"` // open, close, data, end
	SID    string `json:"sid"`
	URL    string `json:"url,omitempty"`
	// LastEventID is the last event ID a reconnecting EventSource saw.
	LastEventID string `json:"lastEventId,omitempty"`
	Status      int    `json:"status,omitempty"`
	Type        string `json:"type,omitempty"`
	Data        string `json:"data,omitempty"` // base64
	Error       string `json:"error,omitempty"`
}

// parseStreamMessage reads a page message meant for the stream code: an
// open or close with a stream ID. Anything else is not one and goes to the
// app's Bridge.
func parseStreamMessage(s string) (streamMessage, bool) {
	if !strings.Contains(s, `"stream"`) {
		return streamMessage{}, false
	}
	var m streamMessage
	if json.Unmarshal([]byte(s), &m) != nil || m.SID == "" {
		return streamMessage{}, false
	}
	return m, m.Stream == "open" || m.Stream == "close"
}

// streamOpened is the host's answer to an open: the status and the
// Content-Type, which eventsource.js checks as a browser does.
func streamOpened(sid string, status int, headerLines string) string {
	return encodeStream(streamMessage{Stream: "open", SID: sid, Status: status, Type: headerValue(headerLines, "Content-Type")})
}

func streamData(sid string, chunk []byte) string {
	return encodeStream(streamMessage{Stream: "data", SID: sid, Data: base64.StdEncoding.EncodeToString(chunk)})
}

func streamEnded(sid string, err error) string {
	m := streamMessage{Stream: "end", SID: sid}
	if err != nil {
		m.Error = err.Error()
	}
	return encodeStream(m)
}

func encodeStream(m streamMessage) string {
	b, _ := json.Marshal(m)
	return string(b)
}

// headerValue returns the first value of the named header in "Name:
// value\n" lines.
func headerValue(headerLines, name string) string {
	for line := range strings.SplitSeq(headerLines, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// streamChunk is the most a data message carries before base64.
const streamChunk = 32 << 10

// streamHeaders are the request headers for opening a stream: Accept, and
// Last-Event-ID when the page reconnects after an event with an ID. An ID
// with a line break or NUL is dropped, as it cannot be a header value.
func streamHeaders(lastEventID string) string {
	headers := "Accept: text/event-stream\n"
	if lastEventID != "" && !strings.ContainsAny(lastEventID, "\r\n\x00") {
		headers += "Last-Event-ID: " + lastEventID + "\n"
	}
	return headers
}
