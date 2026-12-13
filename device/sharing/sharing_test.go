package sharing

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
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

func testStreamHandle(t *testing.T, name, mediaType string, size int64) *files.Handle {
	t.Helper()
	id := t.Name() + "-" + name
	transfer := filebridge.ClaimImport(id, max(size, 1), func(string, string) error { return nil })
	t.Cleanup(func() { filebridge.Release(id) })
	if err := filebridge.BeginImport(id, t.TempDir(), name, mediaType); err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte{0x5a}, filebridge.ChunkSize)
	for remaining := size; remaining > 0; {
		n := int(min(remaining, int64(len(chunk))))
		if err := filebridge.WriteImport(id, chunk[:n]); err != nil {
			t.Fatal(err)
		}
		remaining -= int64(n)
	}
	if err := filebridge.FinishImport(id); err != nil {
		t.Fatal(err)
	}
	handle := transfer.TakeImport()
	filebridge.Release(id)
	if handle == nil {
		t.Fatal("expected imported handle")
	}
	t.Cleanup(func() { handle.Close() })
	return handle
}

func TestStreamFilesValidationAndWireRoundTrip(t *testing.T) {
	largeSize := int64(MaxBytes) + 512*1024 // 1.5 MiB (> 1 MiB inline cap)
	large := testStreamHandle(t, "report.pdf", "application/pdf", largeSize)
	empty := testStreamHandle(t, "empty.bin", "application/octet-stream", 0)
	h3 := testStreamHandle(t, "notes.txt", "text/plain", 128)
	h4 := testStreamHandle(t, "data.json", "application/json", 256)
	h5 := testStreamHandle(t, "extra.txt", "text/plain", 64)

	valid := Request{
		Title: "Quarterly export",
		Text:  "Attached files",
		StreamFiles: []StreamFile{
			StreamFileFromHandle(large),
			StreamFileFromHandle(empty),
			StreamFileFromHandle(h3),
			StreamFileFromHandle(h4),
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid >1 MiB streamed share rejected: %v", err)
	}

	// JSON round-trip preserves wire metadata and never leaks handles or OS paths.
	encoded, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	wireText := string(encoded)
	if !strings.Contains(wireText, `"streamFiles"`) || !strings.Contains(wireText, `"report.pdf"`) ||
		strings.Contains(wireText, "gofastr") || strings.Contains(wireText, "\\") {
		t.Fatalf("unexpected wire JSON: %s", wireText)
	}
	var decoded Request
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Title != valid.Title || decoded.Text != valid.Text || len(decoded.StreamFiles) != 4 ||
		decoded.StreamFiles[0].Name != "report.pdf" || decoded.StreamFiles[0].MediaType != "application/pdf" ||
		decoded.StreamFiles[0].Size != largeSize || decoded.StreamFiles[0].Handle != nil {
		t.Fatalf("unexpected decoded wire request: %+v", decoded)
	}
	if err := decoded.ValidateWire(); err != nil {
		t.Fatalf("decoded wire metadata rejected: %v", err)
	}
	if decoded.Validate() == nil {
		t.Fatal("decoded wire request without live handles must not pass Validate()")
	}

	// Reject mixing inline Files and StreamFiles.
	mixed := Request{
		Files:       []files.Document{{Name: "inline.txt", MediaType: "text/plain", Data: []byte("hi")}},
		StreamFiles: []StreamFile{StreamFileFromHandle(h3)},
	}
	if mixed.Validate() == nil || mixed.ValidateWire() == nil {
		t.Fatal("mixed inline and streamed files accepted")
	}

	// Reject > MaxFiles streamed handles.
	tooMany := Request{
		StreamFiles: []StreamFile{
			StreamFileFromHandle(large),
			StreamFileFromHandle(empty),
			StreamFileFromHandle(h3),
			StreamFileFromHandle(h4),
			StreamFileFromHandle(h5),
		},
	}
	if tooMany.Validate() == nil || tooMany.ValidateWire() == nil {
		t.Fatal("too many streamed files accepted")
	}

	// Reject duplicate handles (same pointer or copied struct sharing the blob).
	copied := *h3
	for _, dup := range [][]StreamFile{
		{StreamFileFromHandle(h3), StreamFileFromHandle(h3)},
		{StreamFileFromHandle(h3), StreamFileFromHandle(&copied)},
	} {
		if (Request{StreamFiles: dup}).Validate() == nil {
			t.Fatal("duplicate streamed handle accepted")
		}
	}

	// Reject forged, nil, and revoked/closed handles.
	revoked := testStreamHandle(t, "revoked.txt", "text/plain", 16)
	revokedSF := StreamFileFromHandle(revoked)
	if err := revoked.Close(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []StreamFile{
		{Name: "nil.txt", MediaType: "text/plain", Size: 1},
		{Name: "forged.txt", MediaType: "text/plain", Size: 1, Handle: &files.Handle{}},
		revokedSF,
	} {
		if (Request{StreamFiles: []StreamFile{bad}}).Validate() == nil {
			t.Fatalf("accepted invalid handle: %+v", bad)
		}
	}

	// Reject metadata mismatches against handle info.
	sf := StreamFileFromHandle(h3)
	for _, mutated := range []StreamFile{
		{Name: "other.txt", MediaType: sf.MediaType, Size: sf.Size, Handle: h3},
		{Name: sf.Name, MediaType: "application/octet-stream", Size: sf.Size, Handle: h3},
		{Name: sf.Name, MediaType: sf.MediaType, Size: sf.Size + 1, Handle: h3},
	} {
		if (Request{StreamFiles: []StreamFile{mutated}}).Validate() == nil {
			t.Fatalf("accepted mismatched handle metadata: %+v", mutated)
		}
	}

	// Reject unsafe filenames, invalid media types, negative sizes, and MaxStreamBytes overflow.
	for _, badMeta := range []StreamFile{
		{Name: "", MediaType: "text/plain", Size: 1},
		{Name: "   ", MediaType: "text/plain", Size: 1},
		{Name: ".", MediaType: "text/plain", Size: 1},
		{Name: "..", MediaType: "text/plain", Size: 1},
		{Name: "../secret.txt", MediaType: "text/plain", Size: 1},
		{Name: `C:\secret.txt`, MediaType: "text/plain", Size: 1},
		{Name: "/etc/passwd", MediaType: "text/plain", Size: 1},
		{Name: "file:///tmp/a.txt", MediaType: "text/plain", Size: 1},
		{Name: "https://example.com/a.txt", MediaType: "text/plain", Size: 1},
		{Name: "bad\x00.txt", MediaType: "text/plain", Size: 1},
		{Name: strings.Repeat("a", 201), MediaType: "text/plain", Size: 1},
		{Name: "ok.txt", MediaType: "", Size: 1},
		{Name: "ok.txt", MediaType: "plain", Size: 1},
		{Name: "ok.txt", MediaType: "text/plain", Size: -1},
		{Name: "ok.txt", MediaType: "text/plain", Size: MaxStreamBytes + 1},
	} {
		if (Request{StreamFiles: []StreamFile{badMeta}}).ValidateWire() == nil {
			t.Fatalf("accepted invalid stream file metadata: %+v", badMeta)
		}
	}

	// Reject combined size exceeding MaxStreamBytes.
	half := int64(MaxStreamBytes)/2 + 1
	overflow := Request{
		StreamFiles: []StreamFile{
			{Name: "a.bin", MediaType: "application/octet-stream", Size: half},
			{Name: "b.bin", MediaType: "application/octet-stream", Size: half},
		},
	}
	if overflow.ValidateWire() == nil {
		t.Fatal("accepted combined streamed files exceeding MaxStreamBytes")
	}
	exact := Request{
		StreamFiles: []StreamFile{
			{Name: "a.bin", MediaType: "application/octet-stream", Size: MaxStreamBytes / 2},
			{Name: "b.bin", MediaType: "application/octet-stream", Size: MaxStreamBytes - MaxStreamBytes/2},
		},
	}
	if err := exact.ValidateWire(); err != nil {
		t.Fatalf("rejected exact MaxStreamBytes boundary: %v", err)
	}
}
