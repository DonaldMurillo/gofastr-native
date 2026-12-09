// Package webhost holds what the desktop web hosts share: where a link
// opens, the request and answer headers they pass between the web view and
// the app package, the bridge's form answers, and the EventSource
// replacement for a web view that cannot stream an answer. It builds on
// every operating system, so its tests run anywhere.
package webhost

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Ours reports whether uri is on origin, a scheme://host with no path.
func Ours(origin, uri string) bool {
	return uri == origin || strings.HasPrefix(uri, origin+"/")
}

// DocumentKey is uri without its fragment. A web view's request for a page
// never carries the fragment, so what a host keeps for a page load it is
// about to start, such as a form's answer, is keyed by this.
func DocumentKey(uri string) string {
	key, _, _ := strings.Cut(uri, "#")
	return key
}

// Navigation is what a window does with a navigation.
type Navigation int

const (
	// Allow keeps the navigation in the window: the app's own pages and
	// the browser's internal documents.
	Allow Navigation = iota
	// External opens the address in the default browser or mail app.
	External
	// Block refuses it.
	Block
)

// Classify decides where uri opens for an app served on origin. Only
// http, https and mailto addresses reach another app; a file, shell or
// custom-scheme address does not.
func Classify(origin, uri string) Navigation {
	if Ours(origin, uri) {
		return Allow
	}
	u, err := url.Parse(uri)
	if err != nil {
		return Block
	}
	switch strings.ToLower(u.Scheme) {
	case "about", "data", "blob":
		return Allow
	case "http", "https":
		if u.Host == "" {
			return Block
		}
		return External
	case "mailto":
		return External
	}
	return Block
}

// WantsStream reports whether a request, given as "Name: value\n" header
// lines, asks for a streamed answer. The iOS and macOS hosts route the
// same requests to Open.
func WantsStream(headerLines string) bool {
	for line := range strings.SplitSeq(headerLines, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), "Accept") && strings.Contains(value, "text/event-stream") {
			return true
		}
	}
	return false
}

// HeaderPairs turns an app's "Name: value\n" lines into name and value
// pairs a web view can take, dropping lines without a name, names that
// are not HTTP tokens, and any carriage return, line feed or NUL inside a
// value.
func HeaderPairs(lines string) [][2]string {
	var out [][2]string
	for line := range strings.SplitSeq(lines, "\n") {
		line = strings.TrimSuffix(line, "\r")
		name, value, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || !Token(name) {
			continue
		}
		value = strings.Map(func(r rune) rune {
			if r == '\r' || r == '\n' || r == 0 {
				return -1
			}
			return r
		}, strings.TrimSpace(value))
		out = append(out, [2]string{name, value})
	}
	return out
}

// Token reports whether s is an HTTP header name.
func Token(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`"(),/:;<=>?@[\]{}`, c) >= 0 {
			return false
		}
	}
	return true
}

// HeaderValue returns the first value of the named header in "Name:
// value\n" lines.
func HeaderValue(headerLines, name string) string {
	for line := range strings.SplitSeq(headerLines, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// HeaderLines turns header pairs into "Name: value\n" lines.
func HeaderLines(pairs [][2]string) string {
	var b strings.Builder
	for _, kv := range pairs {
		b.WriteString(kv[0])
		b.WriteString(": ")
		b.WriteString(kv[1])
		b.WriteByte('\n')
	}
	return b.String()
}

// BridgeAnswer is the part of a Bridge reply a host reads: a native
// form's answer is shown as the page's next document.
type BridgeAnswer struct {
	ID       string      `json:"id,omitempty"`
	Status   int         `json:"status,omitempty"`
	Headers  [][2]string `json:"headers,omitempty"`
	Body     string      `json:"body,omitempty"`
	URL      string      `json:"url,omitempty"`
	Navigate bool        `json:"navigate,omitempty"`
	Error    string      `json:"error,omitempty"`
}

// ShownReply is what the page hears after its form's answer is shown, or
// could not be. id is the message's ID when the channel needs one to match
// the reply, and empty when the reply is the message's own.
func ShownReply(id string, err error) string {
	reply := map[string]any{"navigate": true}
	if err != nil {
		reply = map[string]any{"error": fmt.Sprintf("could not show the answer: %v", err)}
	}
	if id != "" {
		reply["id"] = id
	}
	b, _ := json.Marshal(reply)
	return string(b)
}

//go:embed eventsource.js
var eventSourceJS string

// EventSourceScript is a document script that replaces EventSource for
// origin with one that opens its streams over the host's web messages, for
// a web view that reads an intercepted answer to the end before the page
// sees it. Other origins keep the browser's EventSource.
func EventSourceScript(origin string) string {
	return strings.Replace(eventSourceJS, "__ORIGIN__", strconv.Quote(origin), 1)
}
