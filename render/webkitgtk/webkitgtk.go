// Package webkitgtk is the Linux web host: one GTK 4 window holding a
// WebKitGTK web view that shows a WebView app package's pages, the Linux
// counterpart of the macOS WKWebView host and the Windows WebView2 host.
//
// It is written in Go over purego, with no cgo: the host opens GTK 4 and
// WebKitGTK 6.0 (libwebkitgtk-6.0.so.4) with dlopen when the app starts,
// so the executable links them dynamically and builds with CGO_ENABLED=0
// on any operating system. WebKitGTK is not shipped with the app; when it
// is missing, the host says which package to install.
//
// The app is served at Origin, a custom URI scheme registered with the web
// context and marked secure and CORS-enabled, so the page is a secure
// context and fetch works. Every request for it goes to the app package's
// Handle with its method, headers and body. A request that accepts
// text/event-stream goes to Open, and its body reaches the page as it
// arrives: the response's stream is a pipe the host writes into. The
// page's bridge.js talks to Bridge over
// window.webkit.messageHandlers.gofastr, the same channel as on iOS and
// macOS, and gets its reply through WebKit's script message reply.
//
// A generated main package (gofastr-native build --platform linux
// --renderer webview) calls Main.
package webkitgtk

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Scheme is the URI scheme the app is served on, and Origin the
// scheme://host the web view loads it under: the same origin as the iOS
// and macOS hosts. WebKitGTK cannot answer http or https requests from the
// app (it has no request interception like WebView2's), so the host
// registers its own scheme and marks it secure.
const (
	Scheme = "gofastr"
	Origin = Scheme + "://app"
)

// App is the app package's WebView API, as the phone hosts call it.
type App struct {
	// Name is the window's title until the page sets one.
	Name string
	// ID names the data directory, $XDG_DATA_HOME/<ID>, and the
	// GApplication ID when it is a valid one.
	ID string
	// DevTools turns on WebKit's developer extras: Inspect Element in the
	// context menu and the Web Inspector. A generated main sets it for
	// development builds only.
	DevTools bool

	Start  func(dataDir, origin string) error
	Stop   func() error
	Handle func(method, url, headers string, body []byte) (Response, error)
	Open   func(method, url, headers string, body []byte) (Stream, error)
	Bridge func(msg string) string
}

// Response is a buffered answer. Headers are "Name: value\n" lines.
type Response struct {
	Status  int
	Headers string
	Body    []byte
}

// Stream is a streamed answer: Server-Sent Events and other bodies that
// arrive over time.
type Stream struct {
	Status  int
	Headers string
	// Read returns up to max bytes, blocking until some arrive, and an
	// error (io.EOF or another) at the end.
	Read func(max int) ([]byte, error)
	// Close ends the stream.
	Close func() error
}

// Validate reports a missing name, ID or function.
func (a App) Validate() error {
	switch {
	case a.Name == "":
		return errors.New("webkitgtk: App.Name is empty")
	case a.ID == "":
		return errors.New("webkitgtk: App.ID is empty")
	case a.Start == nil || a.Stop == nil || a.Handle == nil || a.Open == nil || a.Bridge == nil:
		return errors.New("webkitgtk: App needs Start, Stop, Handle, Open and Bridge")
	}
	return nil
}

// ours reports whether uri is on the app's origin.
func ours(uri string) bool {
	return uri == Origin || strings.HasPrefix(uri, Origin+"/")
}

// navigation is what the window does with a navigation.
type navigation int

const (
	// navAllow keeps the navigation in the window: the app's own pages
	// and the browser's internal documents.
	navAllow navigation = iota
	// navExternal opens the address in the default browser or mail app.
	navExternal
	// navBlock refuses it.
	navBlock
)

// classify decides where uri opens. Only http, https and mailto addresses
// reach another app; a file, shell or custom-scheme address does not.
func classify(uri string) navigation {
	if ours(uri) {
		return navAllow
	}
	u, err := url.Parse(uri)
	if err != nil {
		return navBlock
	}
	switch strings.ToLower(u.Scheme) {
	case "about", "data", "blob":
		return navAllow
	case "http", "https":
		if u.Host == "" {
			return navBlock
		}
		return navExternal
	case "mailto":
		return navExternal
	}
	return navBlock
}

// wantsStream reports whether a request asks for a streamed answer: the
// iOS and macOS hosts route the same requests to Open.
func wantsStream(headerLines string) bool {
	for line := range strings.SplitSeq(headerLines, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), "Accept") && strings.Contains(value, "text/event-stream") {
			return true
		}
	}
	return false
}

// headerPairs turns "Name: value\n" lines into the name and value pairs
// the host gives WebKit, dropping lines without a name, names that are
// not HTTP tokens, and any carriage return, line feed or NUL inside a
// value.
func headerPairs(lines string) [][2]string {
	var out [][2]string
	for line := range strings.SplitSeq(lines, "\n") {
		line = strings.TrimSuffix(line, "\r")
		name, value, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || !token(name) {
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

// token reports whether s is an HTTP header name.
func token(s string) bool {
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

// redirectTarget is where a redirect answer for uri sends the page: its
// Location resolved against uri. ok is false when the answer is not a
// redirect. A WebKitGTK scheme request cannot hand WebKit a redirect, so
// the host answers a document's redirect with redirectPage.
func redirectTarget(uri string, status int, headerLines string) (target string, ok bool) {
	switch status {
	case 301, 302, 303, 307, 308:
	default:
		return "", false
	}
	location := headerValue(headerLines, "Location")
	if location == "" {
		return "", false
	}
	base, err := url.Parse(uri)
	if err != nil {
		return "", false
	}
	ref, err := url.Parse(location)
	if err != nil {
		return "", false
	}
	return base.ResolveReference(ref).String(), true
}

// redirectPage is the answer to a document request the app redirected: a
// page that replaces itself with target, so the history keeps only the
// target, as after a followed redirect. Without scripts, its link leads
// there.
func redirectPage(target string) Response {
	// json.Marshal escapes <, > and &, so the string cannot end the script.
	quoted, _ := json.Marshal(target)
	body := "<!doctype html><meta charset=\"utf-8\"><title>Redirecting</title>" +
		"<script>location.replace(" + string(quoted) + ")</script>" +
		"<a href=\"" + html.EscapeString(target) + "\">Continue</a>"
	return Response{Status: 200, Headers: "Content-Type: text/html; charset=utf-8\nCache-Control: no-store\n", Body: []byte(body)}
}

// action is a window action, run by a shortcut or a header bar button.
type action int

const (
	actionNone action = iota
	actionReload
	actionBack
	actionForward
	actionFullScreen
	actionClose
)

// shortcuts are the window's keyboard shortcuts as GTK shortcut triggers:
// Ctrl+R and F5 reload, Alt+Left and Alt+Right go back and forward (as do
// the Back and Forward keys), F11 toggles full screen, and Ctrl+W and
// Ctrl+Q close the window, as in other GNOME apps. The window sees them
// before the page does.
var shortcuts = []struct {
	trigger string
	action  action
}{
	{"<Control>r", actionReload},
	{"F5", actionReload},
	{"<Alt>Left", actionBack},
	{"Back", actionBack},
	{"<Alt>Right", actionForward},
	{"Forward", actionForward},
	{"F11", actionFullScreen},
	{"<Control>w", actionClose},
	{"<Control>q", actionClose},
}

// webKitLibrary is WebKitGTK 6.0's soname: the GTK 4 API.
const webKitLibrary = "libwebkitgtk-6.0.so.4"

// missingWebKit is the message shown when WebKitGTK 6.0 cannot be loaded.
func missingWebKit(name string) string {
	return name + " needs WebKitGTK 6.0 (" + webKitLibrary + "), which is not installed on this computer.\n\n" +
		"Install it from your distribution: libwebkitgtk-6.0-4 on Debian and Ubuntu, webkitgtk6.0 on Fedora, " +
		"webkitgtk-6.0 on Arch Linux. Then open " + name + " again."
}

// errNoWebKit reports that WebKitGTK 6.0 could not be loaded.
var errNoWebKit = errors.New("WebKitGTK 6.0 is not installed")

// placement is the window's last size and whether it was maximized. A
// GTK 4 window cannot choose its position (Wayland does not allow it), so
// the window manager places it.
type placement struct {
	W, H      int
	Maximized bool
}

// placementFile is where the placement is kept, beside the app's data.
func placementFile(dataDir string) string { return filepath.Join(dataDir, "window.json") }

// loadPlacement reads a saved placement; ok is false when there is none
// or it is too small to be a window someone left open.
func loadPlacement(dataDir string) (p placement, ok bool) {
	b, err := os.ReadFile(placementFile(dataDir))
	if err != nil || json.Unmarshal(b, &p) != nil || p.W < 200 || p.H < 150 {
		return placement{}, false
	}
	return p, true
}

// savePlacement writes p.
func savePlacement(dataDir string, p placement) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return os.WriteFile(placementFile(dataDir), b, 0o600)
}

// webKitDirs are WebKit's website data and cache directories: cookies,
// local storage, IndexedDB and the HTTP cache, beside the app's own data.
func webKitDirs(dataDir string) (data, cache string) {
	return filepath.Join(dataDir, "WebKit", "data"), filepath.Join(dataDir, "WebKit", "cache")
}

// rgba is a GdkRGBA: four floats.
type rgba struct{ r, g, b, a float32 }

// background is the web view's color before the page paints: the Adwaita
// window background for the style, so no white flashes in dark mode.
func background(dark bool) rgba {
	if dark {
		return rgba{0x24 / 255.0, 0x24 / 255.0, 0x24 / 255.0, 1}
	}
	return rgba{0xfa / 255.0, 0xfa / 255.0, 0xfa / 255.0, 1}
}

// prefersDark reads the desktop's org.freedesktop.appearance color-scheme
// setting: 1 asks for dark, 2 for light, and 0 states no preference.
func prefersDark(colorScheme uint32) bool { return colorScheme == 1 }

// bridgeAnswer is the part of a Bridge reply the host reads: a native
// form's answer is shown as the page's next document.
type bridgeAnswer struct {
	ID       string      `json:"id,omitempty"`
	Status   int         `json:"status,omitempty"`
	Headers  [][2]string `json:"headers,omitempty"`
	Body     string      `json:"body,omitempty"`
	URL      string      `json:"url,omitempty"`
	Navigate bool        `json:"navigate,omitempty"`
	Error    string      `json:"error,omitempty"`
}

// shownReply is what the page hears after its form's answer is shown.
func shownReply(err error) string {
	if err != nil {
		b, _ := json.Marshal(map[string]any{"error": fmt.Sprintf("could not show the answer: %v", err)})
		return string(b)
	}
	return `{"navigate":true}`
}

// headerLines turns a reply's header pairs into "Name: value\n" lines.
func headerLines(pairs [][2]string) string {
	var b strings.Builder
	for _, kv := range pairs {
		b.WriteString(kv[0])
		b.WriteString(": ")
		b.WriteString(kv[1])
		b.WriteByte('\n')
	}
	return b.String()
}

// maxRequestBody caps a request body the host reads for Handle.
const maxRequestBody = 64 << 20

// streamChunk is the most the host reads from a stream at once.
const streamChunk = 32 << 10
