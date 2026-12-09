package webview2

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		uri  string
		want navigation
	}{
		{Origin, navAllow},
		{Origin + "/notes/1?x=2", navAllow},
		{"about:blank", navAllow},
		{"data:text/html,hi", navAllow},
		{"blob:" + Origin + "/abc", navAllow},
		{"https://example.com/page", navExternal},
		{"http://example.com", navExternal},
		{"HTTPS://Example.com", navExternal},
		{"mailto:someone@example.com", navExternal},
		{"https://app.gofastr.invalid.example.com/", navExternal},
		{"file:///C:/Windows/win.ini", navBlock},
		{"ms-settings:display", navBlock},
		{"javascript:alert(1)", navBlock},
		{"https:///nohost", navBlock},
		{"%zz", navBlock},
	} {
		if got := classify(tc.uri); got != tc.want {
			t.Errorf("classify(%q) = %v, want %v", tc.uri, got, tc.want)
		}
	}
}

func TestShortcut(t *testing.T) {
	for _, tc := range []struct {
		name             string
		vk               uint32
		ctrl, alt, shift bool
		want             key
	}{
		{"F11", vkF11, false, false, false, keyFullScreen},
		{"Ctrl+R", vkR, true, false, false, keyReload},
		{"F5", vkF5, false, false, false, keyReload},
		{"Alt+Left", vkLeft, false, true, false, keyBack},
		{"Alt+Right", vkRight, false, true, false, keyForward},
		{"Browser Back", vkBrowserBack, false, false, false, keyBack},
		{"Browser Forward", vkBrowserFwd, false, false, false, keyForward},
		{"R", vkR, false, false, false, keyNone},
		{"Ctrl+Shift+R", vkR, true, false, true, keyNone},
		{"Left", vkLeft, false, false, false, keyNone},
		{"Ctrl+Alt+Left", vkLeft, true, true, false, keyNone},
	} {
		if got := shortcut(tc.vk, tc.ctrl, tc.alt, tc.shift); got != tc.want {
			t.Errorf("%s: shortcut = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestWantsStream(t *testing.T) {
	if !wantsStream("Accept: text/event-stream\n") || !wantsStream("x: y\naccept: text/html, text/event-stream\n") {
		t.Error("an event-stream Accept was not recognized")
	}
	if wantsStream("Accept: text/html\n") || wantsStream("X-Accept: text/event-stream\n") || wantsStream("") {
		t.Error("a request that does not accept an event stream was routed as one")
	}
}

func TestWebViewHeaders(t *testing.T) {
	got := webViewHeaders("Content-Type: text/html\n\n: empty name\nX-Bad: a\rb\nSet-Cookie: a=1\n")
	want := "Content-Type: text/html\r\nX-Bad: ab\r\nSet-Cookie: a=1"
	if got != want {
		t.Errorf("webViewHeaders = %q, want %q", got, want)
	}
}

func TestPlacementRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := loadPlacement(dir); ok {
		t.Fatal("a placement loaded before one was saved")
	}
	p := placement{X: -20, Y: 40, W: 1200, H: 800, Maximized: true}
	if err := savePlacement(dir, p); err != nil {
		t.Fatal(err)
	}
	got, ok := loadPlacement(dir)
	if !ok || got != p {
		t.Fatalf("loadPlacement = %+v, %v; want %+v", got, ok, p)
	}
	if err := savePlacement(dir, placement{W: 50, H: 50}); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadPlacement(dir); ok {
		t.Error("a window too small to use was restored")
	}
}

func TestSettingsDevTools(t *testing.T) {
	if s := settingsFor(false); s.DevTools {
		t.Error("a build without DevTools turns the developer tools on")
	}
	if s := settingsFor(true); !s.DevTools {
		t.Error("a development build has no developer tools")
	}
	for _, dev := range []bool{false, true} {
		if s := settingsFor(dev); s.HostObjects || s.StatusBar {
			t.Errorf("settingsFor(%v) = %+v: host objects and the status bar stay off", dev, s)
		}
	}
}

func TestMissingRuntime(t *testing.T) {
	msg := missingRuntime("Notes")
	for _, want := range []string{"Notes needs the Microsoft Edge WebView2 Runtime", runtimeDownload, "open Notes again"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missingRuntime does not say %q:\n%s", want, msg)
		}
	}
}

func TestValidate(t *testing.T) {
	full := App{Name: "N", ID: "dev.example.n",
		Start:  func(string, string) error { return nil },
		Stop:   func() error { return nil },
		Handle: func(string, string, string, []byte) (Response, error) { return Response{}, nil },
		Open:   func(string, string, string, []byte) (Stream, error) { return Stream{}, nil },
		Bridge: func(string) string { return "" }}
	if err := full.Validate(); err != nil {
		t.Fatalf("Validate(full) = %v", err)
	}
	for name, a := range map[string]App{
		"no name": func() App { a := full; a.Name = ""; return a }(),
		"no ID":   func() App { a := full; a.ID = ""; return a }(),
		"no Open": func() App { a := full; a.Open = nil; return a }(),
	} {
		if a.Validate() == nil {
			t.Errorf("%s: Validate passed", name)
		}
	}
}

func TestShownReply(t *testing.T) {
	var ok, bad map[string]any
	_ = json.Unmarshal([]byte(shownReply("r1", nil)), &ok)
	if ok["id"] != "r1" || ok["navigate"] != true {
		t.Errorf("shownReply(ok) = %v", ok)
	}
	_ = json.Unmarshal([]byte(shownReply("r2", errors.New("boom"))), &bad)
	if bad["id"] != "r2" || !strings.Contains(bad["error"].(string), "boom") {
		t.Errorf("shownReply(err) = %v", bad)
	}
}

func TestStreamMessages(t *testing.T) {
	m, ok := parseStreamMessage(`{"stream":"open","sid":"a","url":"` + Origin + `/events"}`)
	if !ok || m.SID != "a" || m.URL != Origin+"/events" {
		t.Fatalf("open = %+v, %v", m, ok)
	}
	if _, ok := parseStreamMessage(`{"stream":"close","sid":"a"}`); !ok {
		t.Error("close was not a stream message")
	}
	for _, s := range []string{
		`{"id":"r1","method":"POST","url":"` + Origin + `/x"}`, // a bridge request
		`{"stream":"open"}`,               // no ID
		`{"stream":"data","sid":"a"}`,     // the host's own kind
		`{"stream":"open","sid":"a"`,      // not JSON
		`{"id":"r1","body":"\"stream\""}`, // the word in a value
	} {
		if _, ok := parseStreamMessage(s); ok {
			t.Errorf("%s was taken as a stream message", s)
		}
	}

	var opened streamMessage
	_ = json.Unmarshal([]byte(streamOpened("a", 200, "Cache-Control: no-cache\ncontent-type: text/event-stream\n")), &opened)
	if opened.Stream != "open" || opened.Status != 200 || opened.Type != "text/event-stream" {
		t.Errorf("streamOpened = %+v", opened)
	}
	var data streamMessage
	_ = json.Unmarshal([]byte(streamData("a", []byte("data: 1\n\n"))), &data)
	if b, _ := base64.StdEncoding.DecodeString(data.Data); data.Stream != "data" || string(b) != "data: 1\n\n" {
		t.Errorf("streamData = %+v", data)
	}
	var ended streamMessage
	_ = json.Unmarshal([]byte(streamEnded("a", errors.New("gone"))), &ended)
	if ended.Stream != "end" || ended.Error != "gone" {
		t.Errorf("streamEnded = %+v", ended)
	}
}

func TestDocumentScript(t *testing.T) {
	s := documentScript()
	if strings.Contains(s, "__ORIGIN__") || !strings.Contains(s, `location.origin !== "`+Origin+`"`) {
		t.Error("the EventSource script does not check the app's origin")
	}
	for _, want := range []string{"window.EventSource =", "chrome.webview", "new Native(url, init)"} {
		if !strings.Contains(s, want) {
			t.Errorf("the EventSource script has no %q", want)
		}
	}
}

func TestStreamReconnectHeaders(t *testing.T) {
	m, ok := parseStreamMessage(`{"stream":"open","sid":"b","url":"` + Origin + `/events","lastEventId":"41"}`)
	if !ok || m.LastEventID != "41" {
		t.Fatalf("open = %+v, %v", m, ok)
	}
	if got := streamHeaders(m.LastEventID); got != "Accept: text/event-stream\nLast-Event-ID: 41\n" {
		t.Errorf("streamHeaders(41) = %q", got)
	}
	for _, id := range []string{"", "a\nX-Evil: 1", "a\rb", "a\x00"} {
		if got := streamHeaders(id); got != "Accept: text/event-stream\n" {
			t.Errorf("streamHeaders(%q) = %q", id, got)
		}
	}
}
