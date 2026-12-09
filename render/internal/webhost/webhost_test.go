package webhost

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestClassify(t *testing.T) {
	const origin = "gofastr://app"
	for _, tc := range []struct {
		uri  string
		want Navigation
	}{
		{origin, Allow},
		{origin + "/notes/1?x=2#top", Allow},
		{"about:blank", Allow},
		{"data:text/html,hi", Allow},
		{"blob:" + origin + "/abc", Allow},
		{"https://example.com/page", External},
		{"HTTPS://Example.com", External},
		{"mailto:someone@example.com", External},
		{"gofastr://app.example.com/", Block},
		{"gofastr://other/", Block},
		{"file:///etc/passwd", Block},
		{"javascript:alert(1)", Block},
		{"https:///nohost", Block},
		{"%zz", Block},
	} {
		if got := Classify(origin, tc.uri); got != tc.want {
			t.Errorf("Classify(%q) = %v, want %v", tc.uri, got, tc.want)
		}
	}
}

func TestDocumentKey(t *testing.T) {
	for uri, want := range map[string]string{
		"gofastr://app/submit#result":   "gofastr://app/submit",
		"gofastr://app/submit?a=1#x#y":  "gofastr://app/submit?a=1",
		"gofastr://app/submit":          "gofastr://app/submit",
		"https://app.gofastr.invalid/#": "https://app.gofastr.invalid/",
	} {
		if got := DocumentKey(uri); got != want {
			t.Errorf("DocumentKey(%q) = %q, want %q", uri, got, want)
		}
	}
	// A form answer kept for a URL with a fragment is found by the
	// request that loads it, which has none.
	answers := map[string]BridgeAnswer{DocumentKey("gofastr://app/submit#result"): {Status: 200}}
	if _, ok := answers[DocumentKey("gofastr://app/submit")]; !ok {
		t.Error("the answer was not found by the request without the fragment")
	}
}

func TestWantsStream(t *testing.T) {
	if !WantsStream("Accept: text/event-stream\n") || !WantsStream("x: y\naccept: text/html, text/event-stream\n") {
		t.Error("an event-stream Accept was not recognized")
	}
	if WantsStream("Accept: text/html\n") || WantsStream("X-Accept: text/event-stream\n") || WantsStream("") {
		t.Error("a request that does not accept an event stream was routed as one")
	}
}

func TestHeaderPairs(t *testing.T) {
	got := HeaderPairs("Content-Type: text/html\n\n: empty name\nX-Bad: a\rb\x00c\nBad Name: x\nSet-Cookie: a=1\r\nNo-Colon\n")
	want := [][2]string{{"Content-Type", "text/html"}, {"X-Bad", "abc"}, {"Set-Cookie", "a=1"}}
	if len(got) != len(want) {
		t.Fatalf("HeaderPairs = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("pair %d = %q, want %q", i, got[i], want[i])
		}
	}
	if v := HeaderValue("content-type: text/css\nContent-Type: other\n", "Content-Type"); v != "text/css" {
		t.Errorf("HeaderValue = %q", v)
	}
	if got := HeaderLines([][2]string{{"Content-Type", "text/html"}, {"X", "1"}}); got != "Content-Type: text/html\nX: 1\n" {
		t.Errorf("HeaderLines = %q", got)
	}
}

func TestShownReply(t *testing.T) {
	var ok, okID, bad map[string]any
	if err := json.Unmarshal([]byte(ShownReply("", nil)), &ok); err != nil || ok["navigate"] != true || ok["id"] != nil {
		t.Errorf("ShownReply(\"\", nil) = %v, %v", ok, err)
	}
	_ = json.Unmarshal([]byte(ShownReply("r1", nil)), &okID)
	if okID["id"] != "r1" || okID["navigate"] != true {
		t.Errorf("ShownReply(r1, nil) = %v", okID)
	}
	_ = json.Unmarshal([]byte(ShownReply("r2", errors.New("boom"))), &bad)
	if msg, _ := bad["error"].(string); bad["id"] != "r2" || !strings.Contains(msg, "boom") || bad["navigate"] != nil {
		t.Errorf("ShownReply(r2, err) = %v", bad)
	}
}

func TestEventSourceScript(t *testing.T) {
	s := EventSourceScript("https://app.gofastr.invalid")
	if strings.Contains(s, "__ORIGIN__") || !strings.Contains(s, `"https://app.gofastr.invalid"`) {
		t.Error("the origin was not put in the script")
	}
}
