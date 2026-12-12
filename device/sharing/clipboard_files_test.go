package sharing

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestClipboardFileWireAndOperations(t *testing.T) {
	doc := files.Document{Name: "résumé.txt", MediaType: "text/plain", Data: []byte("sample")}
	docs := []files.Document{doc}
	png := testPNG(t, 1, 1)
	write := Clipboard{Operation: ClipboardWriteFiles, Files: docs}
	read := Clipboard{Operation: ClipboardReadFiles}
	if write.Validate() != nil || write.IsRead() || read.Validate() != nil || !read.IsRead() {
		t.Fatal("invalid file operation")
	}
	wire, err := json.Marshal(write)
	var decoded Clipboard
	if err != nil || json.Unmarshal(wire, &decoded) != nil || !reflect.DeepEqual(decoded, write) {
		t.Fatalf("clipboard write did not round trip: %s", wire)
	}
	result := ClipboardResult{Files: docs}
	wire, err = json.Marshal(result)
	if err != nil || bytes.Contains(wire, []byte(`"text"`)) || !bytes.Contains(wire, []byte(`"data":"c2FtcGxl"`)) {
		t.Fatalf("wrong file result shape: %s", wire)
	}
	got := ClipboardResult{Text: "old"}
	if json.Unmarshal(wire, &got) != nil || read.Accept(got) != nil || !reflect.DeepEqual(got, result) {
		t.Fatal("clipboard read did not round trip")
	}
	for _, bad := range []Clipboard{
		{Files: docs}, {Operation: ClipboardWrite, Files: docs}, {Operation: ClipboardRead, Files: docs},
		{Operation: ClipboardReadImage, Files: docs}, {Operation: ClipboardWriteImage, Image: &png, Files: docs},
		{Operation: ClipboardReadFiles, Files: docs}, {Operation: ClipboardReadFiles, Text: "input"},
		{Operation: ClipboardReadFiles, Image: &png}, {Operation: ClipboardWriteFiles, Text: "text", Files: docs},
		{Operation: ClipboardWriteFiles, Image: &png, Files: docs}, {Operation: "write-uri", Files: docs},
	} {
		if bad.Validate() == nil {
			t.Errorf("accepted mixed or unknown operation %q", bad.Operation)
		}
	}
	for _, other := range []Clipboard{write, {Operation: ClipboardRead}, {Operation: ClipboardReadImage}} {
		if other.Accept(result) == nil {
			t.Errorf("%q accepted documents", other.Operation)
		}
	}
	for _, bad := range []ClipboardResult{{}, {Image: &png}, {Files: docs, Text: "mixed"}, {Files: docs, Image: &png}} {
		if read.Accept(bad) == nil {
			t.Error("accepted mismatched document result")
		}
	}
	for _, bad := range []string{
		`{"files":[]}`, `{"files":null}`, `{"files":[{},{},{},{},{}]}`,
		`{"files":[{"data":"!"}]}`, `{"files":[{"path":"private.txt"}]}`,
		`{"files":[{"name":"\ud800"}]}`, `{"files":[{}],"text":""}`,
		`{"image":null,"files":[{}]}`, `{"text":"","files":null}`, `{"files":[{}],"files":[{}]}`,
	} {
		if json.Unmarshal([]byte(bad), &got) == nil {
			t.Errorf("accepted bad file wire %s", bad)
		}
	}
}

func TestClipboardFileBounds(t *testing.T) {
	doc := files.Document{Name: "file.bin", MediaType: "application/octet-stream", Data: []byte{1}}
	full := doc
	full.Data = make([]byte, MaxBytes/MaxFiles)
	check := func(want bool, docs ...files.Document) {
		t.Helper()
		write := Clipboard{Operation: ClipboardWriteFiles, Files: docs}
		read := Clipboard{Operation: ClipboardReadFiles}
		if (write.Validate() == nil) != want || (read.Accept(ClipboardResult{Files: docs}) == nil) != want {
			t.Fatalf("wrong validation for %d documents, want valid=%v", len(docs), want)
		}
	}
	check(true, full, full, full, full)
	check(false)
	check(false, []files.Document{}...)
	check(false, doc, doc, doc, doc, doc)
	for _, name := range []string{"", " ", ".", "..", "../file", `..\file`, "/file", `C:\file`, "C:file", "a:stream", "a\x00b", "\xff", strings.Repeat("x", 201)} {
		bad := doc
		bad.Name = name
		check(false, bad)
	}
	bad := doc
	bad.MediaType = "invalid"
	check(false, bad)
	bad = doc
	bad.Data = nil
	check(false, bad)
	bad.Data = make([]byte, MaxBytes+1)
	check(false, bad)
	bad.Data = bad.Data[:MaxBytes]
	check(true, bad)
	check(false, bad, doc)
}
