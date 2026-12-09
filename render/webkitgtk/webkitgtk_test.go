package webkitgtk

import (
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/render/internal/webhost"
)

func TestOrigin(t *testing.T) {
	if Origin != "gofastr://app" {
		t.Errorf("Origin = %q; the iOS and macOS hosts serve gofastr://app", Origin)
	}
}

func TestClassify(t *testing.T) {
	for _, tc := range []struct {
		uri  string
		want webhost.Navigation
	}{
		{Origin, webhost.Allow},
		{Origin + "/", webhost.Allow},
		{Origin + "/notes/1?x=2", webhost.Allow},
		{"about:blank", webhost.Allow},
		{"data:text/html,hi", webhost.Allow},
		{"blob:" + Origin + "/abc", webhost.Allow},
		{"https://example.com/page", webhost.External},
		{"http://example.com", webhost.External},
		{"HTTPS://Example.com", webhost.External},
		{"mailto:someone@example.com", webhost.External},
		{"gofastr://app.example.com/", webhost.Block},
		{"gofastr://other/", webhost.Block},
		{"file:///etc/passwd", webhost.Block},
		{"ghelp:gnome-help", webhost.Block},
		{"javascript:alert(1)", webhost.Block},
		{"https:///nohost", webhost.Block},
		{"%zz", webhost.Block},
	} {
		if got := classify(tc.uri); got != tc.want {
			t.Errorf("classify(%q) = %v, want %v", tc.uri, got, tc.want)
		}
	}
}

func TestShortcuts(t *testing.T) {
	want := map[string]action{
		"<Control>r": actionReload,
		"F5":         actionReload,
		"<Alt>Left":  actionBack,
		"<Alt>Right": actionForward,
		"Back":       actionBack,
		"Forward":    actionForward,
		"F11":        actionFullScreen,
		"<Control>w": actionClose,
		"<Control>q": actionClose,
	}
	got := map[string]action{}
	for _, s := range shortcuts {
		if _, dup := got[s.trigger]; dup {
			t.Errorf("%s is bound twice", s.trigger)
		}
		got[s.trigger] = s.action
	}
	for trigger, a := range want {
		if got[trigger] != a {
			t.Errorf("%s runs %v, want %v", trigger, got[trigger], a)
		}
	}
	if len(got) != len(want) {
		t.Errorf("shortcuts = %v, want %v", got, want)
	}
}

func TestRedirectTarget(t *testing.T) {
	for _, tc := range []struct {
		status  int
		headers string
		want    string
		ok      bool
	}{
		{302, "Location: /landed?x=1\n", Origin + "/landed?x=1", true},
		{303, "location: done\n", Origin + "/notes/done", true},
		{301, "Location: " + Origin + "/b\n", Origin + "/b", true},
		{307, "Location: https://example.com/\n", "https://example.com/", true},
		{308, "Location: //example.com/x\n", "gofastr://example.com/x", true},
		{200, "Location: /x\n", "", false},
		{304, "Location: /x\n", "", false},
		{302, "Content-Type: text/plain\n", "", false},
	} {
		got, ok := redirectTarget(Origin+"/notes/1", tc.status, tc.headers)
		if got != tc.want || ok != tc.ok {
			t.Errorf("redirectTarget(%d, %q) = %q, %v; want %q, %v", tc.status, tc.headers, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRedirectPage(t *testing.T) {
	r := redirectPage(Origin + "/landed?a=1&b=</script><script>alert(1)</script>")
	body := string(r.Body)
	if r.Status != 200 || webhost.HeaderValue(r.Headers, "Content-Type") != "text/html; charset=utf-8" || webhost.HeaderValue(r.Headers, "Cache-Control") != "no-store" {
		t.Errorf("redirectPage answer = %d %q", r.Status, r.Headers)
	}
	if !strings.Contains(body, `location.replace("gofastr://app/landed?a=1\u0026b=\u003c/script\u003e`) {
		t.Errorf("the target is not an escaped script string:\n%s", body)
	}
	if strings.Count(body, "</script>") != 1 {
		t.Errorf("the target ends the script early:\n%s", body)
	}
	if !strings.Contains(body, `href="gofastr://app/landed?a=1&amp;b=&lt;/script&gt;`) {
		t.Errorf("the fallback link is not escaped:\n%s", body)
	}
}

func TestPlacementRoundTrip(t *testing.T) {
	dir := t.TempDir()
	if _, ok := loadPlacement(dir); ok {
		t.Fatal("a placement loaded before one was saved")
	}
	p := placement{W: 1200, H: 800, Maximized: true}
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

func TestWebKitDirs(t *testing.T) {
	data, cache := webKitDirs("/home/you/.local/share/dev.gofastr.notes")
	if !strings.HasPrefix(data, "/home/you/.local/share/dev.gofastr.notes/") || !strings.HasPrefix(cache, "/home/you/.local/share/dev.gofastr.notes/") || data == cache {
		t.Errorf("webKitDirs = %q, %q: both belong apart under the app's data", data, cache)
	}
}

func TestStyle(t *testing.T) {
	if !prefersDark(1) || prefersDark(0) || prefersDark(2) {
		t.Error("only color-scheme 1 asks for dark")
	}
	if dark, light := background(true), background(false); dark.a != 1 || light.a != 1 || dark.r >= light.r {
		t.Errorf("background(dark) = %v, background(light) = %v", dark, light)
	}
}

func TestMissingWebKit(t *testing.T) {
	msg := missingWebKit("Notes")
	for _, want := range []string{"Notes needs WebKitGTK 6.0", webKitLibrary, "libwebkitgtk-6.0-4", "webkitgtk6.0", "webkitgtk-6.0", "open Notes again"} {
		if !strings.Contains(msg, want) {
			t.Errorf("missingWebKit does not say %q:\n%s", want, msg)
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
		"no name":   func() App { a := full; a.Name = ""; return a }(),
		"no ID":     func() App { a := full; a.ID = ""; return a }(),
		"no Open":   func() App { a := full; a.Open = nil; return a }(),
		"no Bridge": func() App { a := full; a.Bridge = nil; return a }(),
	} {
		if a.Validate() == nil {
			t.Errorf("%s: Validate passed", name)
		}
	}
}
