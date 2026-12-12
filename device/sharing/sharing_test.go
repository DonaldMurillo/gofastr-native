package sharing

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestClipboardWireFormat(t *testing.T) {
	for _, test := range []struct {
		wire, operation, text string
	}{
		{`{"text":""}`, "", ""},
		{`{"text":"copy"}`, "", "copy"},
		{`{"operation":"write","text":""}`, ClipboardWrite, ""},
		{`{"operation":"read"}`, ClipboardRead, ""},
	} {
		var request Clipboard
		if err := json.Unmarshal([]byte(test.wire), &request); err != nil || request.Validate() != nil ||
			!reflect.DeepEqual(request, Clipboard{Operation: test.operation, Text: test.text}) {
			t.Fatalf("invalid clipboard request for %s: %+v, %v", test.wire, request, err)
		}
	}
	if wire, err := json.Marshal(Clipboard{}); err != nil || string(wire) != `{"text":""}` {
		t.Fatalf("legacy clear changed on the wire: %s, %v", wire, err)
	}
	for _, invalid := range []Clipboard{{Operation: "image"}, {Operation: ClipboardRead, Text: "write payload"}} {
		if invalid.Validate() == nil {
			t.Fatal("accepted an invalid clipboard operation")
		}
	}
	var result ClipboardResult
	if err := json.Unmarshal([]byte(`{"text":""}`), &result); err != nil || result.Text != "" {
		t.Fatal("empty clipboard text did not decode")
	}
	for _, wire := range []string{`{}`, `{"text":null}`, `{"text":"\ud800"}`, "{\"text\":\"\xff\"}", `{"text":"","file":""}`} {
		if json.Unmarshal([]byte(wire), &result) == nil {
			t.Fatal("accepted an invalid clipboard result")
		}
	}
}

func TestDecodedCombinedBytesAndClipboard(t *testing.T) {
	document := files.Document{Name: "local.txt", MediaType: "text/plain", Data: make([]byte, MaxBytes/2)}
	request := Request{Text: strings.Repeat("x", MaxTextBytes), Files: []files.Document{document, document}}
	if err := request.Validate(); err != nil {
		t.Fatal(err)
	}
	request.Files = append(request.Files, files.Document{Name: "extra", MediaType: "text/plain", Data: []byte{1}})
	if request.Validate() == nil {
		t.Fatal("combined decoded byte bound bypassed")
	}
	request.Files, request.Text = nil, ""
	if request.Validate() == nil {
		t.Fatal("empty share accepted")
	}
	for _, text := range []string{strings.Repeat("x", MaxTextBytes+1), "bad\x00value", string([]byte{0xff})} {
		if (Clipboard{Text: text}).Validate() == nil {
			t.Fatal("unsafe clipboard accepted")
		}
	}
	if err := (Clipboard{}).Validate(); err != nil {
		t.Fatal("explicit clear should be allowed", err)
	}
	request = Request{Files: []files.Document{document, document, document, document, document}}
	if request.Validate() == nil {
		t.Fatal("too many shared files accepted")
	}
}
