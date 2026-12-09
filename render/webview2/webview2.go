// Package webview2 is the Windows web host: one window holding a
// Microsoft Edge WebView2 control that shows a WebView app package's pages,
// the Windows counterpart of the macOS WKWebView host.
//
// It is written in Go over golang.org/x/sys/windows, with no cgo and no
// WebView2Loader.dll: the host finds the installed WebView2 Runtime in the
// registry and calls its client DLL, then talks to WebView2 through its COM
// interfaces. The runtime is not shipped with the app; when it is missing,
// the host says how to install it.
//
// The app is served at Origin. A WebResourceRequested filter sends every
// request for it to the app package's Handle, so the page is a secure
// context and the host never resolves on the network. WebView2 does not
// stream an intercepted response, so EventSource streams go to Open over
// web messages instead (see streams.go). The page's bridge.js talks to
// Bridge over chrome.webview.postMessage and WebMessageReceived.
//
// A generated main package (gofastr-native build --platform windows
// --renderer webview) calls Main.
package webview2

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/render/internal/webhost"
)

// Origin is the scheme://host the web view loads the app under. The
// .invalid top-level domain never resolves (RFC 2606), and https makes
// the page a secure context.
const Origin = "https://app.gofastr.invalid"

// App is the app package's WebView API, as the phone hosts call it.
type App struct {
	// Name is the window's title until the page sets one.
	Name string
	// ID names the data directory, %LOCALAPPDATA%\<ID>.
	ID string
	// DevTools turns on the developer tools and the Inspect menu item. A
	// generated main sets it for development builds only.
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
		return errors.New("webview2: App.Name is empty")
	case a.ID == "":
		return errors.New("webview2: App.ID is empty")
	case a.Start == nil || a.Stop == nil || a.Handle == nil || a.Open == nil || a.Bridge == nil:
		return errors.New("webview2: App needs Start, Stop, Handle, Open and Bridge")
	}
	return nil
}

// ours reports whether uri is on the app's origin.
func ours(uri string) bool { return webhost.Ours(Origin, uri) }

// classify decides where uri opens: the app's pages and the browser's
// internal documents stay in the window, http, https and mailto addresses
// open in their default app, and the rest are blocked.
func classify(uri string) webhost.Navigation { return webhost.Classify(Origin, uri) }

// webViewHeaders turns "Name: value\n" lines into the CRLF-separated block
// CreateWebResourceResponse takes, as webhost.HeaderPairs cleans them.
func webViewHeaders(lines string) string {
	var out []string
	for _, kv := range webhost.HeaderPairs(lines) {
		out = append(out, kv[0]+": "+kv[1])
	}
	return strings.Join(out, "\r\n")
}

// reasonPhrase is the status line's reason for code.
func reasonPhrase(code int) string {
	if text := statusText[code]; text != "" {
		return text
	}
	return "Status"
}

var statusText = map[int]string{
	200: "OK", 201: "Created", 202: "Accepted", 204: "No Content", 206: "Partial Content",
	301: "Moved Permanently", 302: "Found", 303: "See Other", 304: "Not Modified", 307: "Temporary Redirect", 308: "Permanent Redirect",
	400: "Bad Request", 401: "Unauthorized", 403: "Forbidden", 404: "Not Found", 405: "Method Not Allowed",
	409: "Conflict", 413: "Content Too Large", 415: "Unsupported Media Type", 422: "Unprocessable Content", 429: "Too Many Requests",
	500: "Internal Server Error", 502: "Bad Gateway", 503: "Service Unavailable", 504: "Gateway Timeout",
}

// key is a window shortcut.
type key int

const (
	keyNone key = iota
	keyReload
	keyBack
	keyForward
	keyFullScreen
)

// Virtual-key codes the shortcuts use.
const (
	vkF5          = 0x74
	vkF11         = 0x7A
	vkLeft        = 0x25
	vkRight       = 0x27
	vkR           = 0x52
	vkBrowserBack = 0xA6
	vkBrowserFwd  = 0xA7
)

// shortcut maps a key press to the window's shortcut: Ctrl+R and F5
// reload, Alt+Left and Alt+Right go back and forward (as do the Browser
// Back and Forward keys), and F11 toggles full screen.
func shortcut(vk uint32, ctrl, alt, shift bool) key {
	switch {
	case vk == vkF11 && !ctrl && !alt:
		return keyFullScreen
	case vk == vkR && ctrl && !alt && !shift, vk == vkF5 && !ctrl && !alt:
		return keyReload
	case vk == vkLeft && alt && !ctrl, vk == vkBrowserBack:
		return keyBack
	case vk == vkRight && alt && !ctrl, vk == vkBrowserFwd:
		return keyForward
	}
	return keyNone
}

// missingRuntime is the message shown when no WebView2 Runtime is
// installed.
func missingRuntime(name string) string {
	return name + " needs the Microsoft Edge WebView2 Runtime, which is not installed on this computer.\n\n" +
		"Install the Evergreen WebView2 Runtime from Microsoft (" + runtimeDownload + "), then open " + name + " again.\n\n" +
		"Open the download page now?"
}

// runtimeDownload is Microsoft's WebView2 Runtime download page.
const runtimeDownload = "https://developer.microsoft.com/microsoft-edge/webview2/"

// placement is the window's last normal position and size, in screen
// pixels, and whether it was maximized.
type placement struct {
	X, Y, W, H int
	Maximized  bool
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

// userDataDir is WebView2's user data folder: the browser profile,
// cookies and caches, beside the app's own data.
func userDataDir(dataDir string) string { return filepath.Join(dataDir, "WebView2") }

// webSettings are the ICoreWebView2Settings values the host sets.
type webSettings struct {
	DevTools     bool // developer tools, F12 and Inspect
	StatusBar    bool // the link preview in the bottom corner
	HostObjects  bool // AddHostObjectToScript objects
	ContextMenus bool // the default context menu (cut, copy, paste)
}

// settingsFor is the settings for a build: developer tools only in a
// development build.
func settingsFor(devTools bool) webSettings {
	return webSettings{DevTools: devTools, ContextMenus: true}
}
