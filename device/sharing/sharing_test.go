package sharing

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"reflect"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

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
		mustErrIf(t, invalid.Validate() == nil, "accepted an invalid clipboard operation")
	}
	var result ClipboardResult
	if err := json.Unmarshal([]byte(`{"text":""}`), &result); err != nil || result.Text != "" {
		t.Fatal("empty clipboard text did not decode")
	}
	for _, wire := range []string{`{}`, `{"text":null}`, `{"text":"\ud800"}`, "{\"text\":\"\xff\"}", `{"text":"","file":""}`} {
		mustErrIf(t, json.Unmarshal([]byte(wire), &result) == nil, "accepted an invalid clipboard result")
	}
}

func TestDecodedCombinedBytesAndClipboard(t *testing.T) {
	document := files.Document{Name: "local.txt", MediaType: "text/plain", Data: make([]byte, MaxBytes/2)}
	request := Request{Text: strings.Repeat("x", MaxTextBytes), Files: []files.Document{document, document}}
	mustErr(t, request.Validate())
	request.Files = append(request.Files, files.Document{Name: "extra", MediaType: "text/plain", Data: []byte{1}})
	mustErrIf(t, request.Validate() == nil, "combined decoded byte bound bypassed")
	request.Files, request.Text = nil, ""
	mustErrIf(t, request.Validate() == nil, "empty share accepted")
	for _, text := range []string{strings.Repeat("x", MaxTextBytes+1), "bad\x00value", string([]byte{0xff})} {
		mustErrIf(t, (Clipboard{Text: text}).Validate() == nil, "unsafe clipboard accepted")
	}
	if err := (Clipboard{}).Validate(); err != nil {
		t.Fatal("explicit clear should be allowed", err)
	}
	request = Request{Files: []files.Document{document, document, document, document, document}}
	mustErrIf(t, request.Validate() == nil, "too many shared files accepted")
}

func testStreamHandle(t *testing.T, name, mediaType string, size int64) *files.Handle {
	t.Helper()
	id := t.Name() + "-" + name
	transfer := filebridge.ClaimImport(id, max(size, 1), func(string, string) error { return nil })
	t.Cleanup(func() { filebridge.Release(id) })
	mustErr(t, filebridge.BeginImport(id, t.TempDir(), name, mediaType))
	chunk := bytes.Repeat([]byte{0x5a}, filebridge.ChunkSize)
	for remaining := size; remaining > 0; {
		n := int(min(remaining, int64(len(chunk))))
		mustErr(t, filebridge.WriteImport(id, chunk[:n]))
		remaining -= int64(n)
	}
	mustErr(t, filebridge.FinishImport(id))
	handle := transfer.TakeImport()
	filebridge.Release(id)
	mustErrIf(t, handle == nil, "expected imported handle")
	t.Cleanup(func() { handle.Close() })
	return handle
}

func TestStreamFilesValidationAndWireRoundTrip(t *testing.T) {
	largeSize := int64(MaxBytes) + 512*1024
	large := testStreamHandle(t, "report.pdf", "application/pdf", largeSize)
	empty := testStreamHandle(t, "empty.bin", "application/octet-stream", 0)
	h3 := testStreamHandle(t, "notes.txt", "text/plain", 128)
	h4 := testStreamHandle(t, "data.json", "application/json", 256)
	h5 := testStreamHandle(t, "extra.txt", "text/plain", 64)
	valid := Request{
		Title:       "Quarterly export",
		Text:        "Attached files",
		StreamFiles: []StreamFile{StreamFileFromHandle(large), StreamFileFromHandle(empty), StreamFileFromHandle(h3), StreamFileFromHandle(h4)},
	}
	mustErrf(t, valid.Validate(), "valid >1 MiB streamed share rejected")
	encoded, err := json.Marshal(valid)
	mustErr(t, err)
	wireText := string(encoded)
	mustErrIf(t, !strings.Contains(wireText, `"streamFiles"`) || !strings.Contains(wireText, `"report.pdf"`) ||
		strings.Contains(wireText, "gofastr") || strings.Contains(wireText, "\\"),
		"unexpected wire JSON: %s", wireText)
	var decoded Request
	mustErr(t, json.Unmarshal(encoded, &decoded))
	mustErrIf(t, decoded.Title != valid.Title || decoded.Text != valid.Text || len(decoded.StreamFiles) != 4 ||
		decoded.StreamFiles[0].Name != "report.pdf" || decoded.StreamFiles[0].MediaType != "application/pdf" ||
		decoded.StreamFiles[0].Size != largeSize || decoded.StreamFiles[0].Handle != nil,
		"unexpected decoded wire request: %+v", decoded)
	mustErrf(t, decoded.ValidateWire(), "decoded wire metadata rejected")
	mustErrIf(t, decoded.Validate() == nil, "decoded wire request without live handles must not pass Validate()")
	mixed := Request{Files: []files.Document{{Name: "inline.txt", MediaType: "text/plain", Data: []byte("hi")}}, StreamFiles: []StreamFile{StreamFileFromHandle(h3)}}
	mustErrIf(t, mixed.Validate() == nil || mixed.ValidateWire() == nil, "mixed inline and streamed files accepted")
	tooMany := Request{
		StreamFiles: []StreamFile{StreamFileFromHandle(large), StreamFileFromHandle(empty), StreamFileFromHandle(h3), StreamFileFromHandle(h4), StreamFileFromHandle(h5)},
	}
	mustErrIf(t, tooMany.Validate() == nil || tooMany.ValidateWire() == nil, "too many streamed files accepted")
	copied := *h3
	for _, dup := range [][]StreamFile{
		{StreamFileFromHandle(h3), StreamFileFromHandle(h3)},
		{StreamFileFromHandle(h3), StreamFileFromHandle(&copied)},
	} {
		mustErrIf(t, (Request{StreamFiles: dup}).Validate() == nil, "duplicate streamed handle accepted")
	}
	revoked := testStreamHandle(t, "revoked.txt", "text/plain", 16)
	revokedSF := StreamFileFromHandle(revoked)
	mustErr(t, revoked.Close())
	for _, bad := range []StreamFile{
		{Name: "nil.txt", MediaType: "text/plain", Size: 1},
		{Name: "forged.txt", MediaType: "text/plain", Size: 1, Handle: &files.Handle{}},
		revokedSF,
	} {
		mustErrIf(t, (Request{StreamFiles: []StreamFile{bad}}).Validate() == nil, "accepted invalid handle: %+v", bad)
	}
	sf := StreamFileFromHandle(h3)
	for _, mutated := range []StreamFile{
		{Name: "other.txt", MediaType: sf.MediaType, Size: sf.Size, Handle: h3},
		{Name: sf.Name, MediaType: "application/octet-stream", Size: sf.Size, Handle: h3},
		{Name: sf.Name, MediaType: sf.MediaType, Size: sf.Size + 1, Handle: h3},
	} {
		mustErrIf(t, (Request{StreamFiles: []StreamFile{mutated}}).Validate() == nil, "accepted mismatched handle metadata: %+v", mutated)
	}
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
		mustErrIf(t, (Request{StreamFiles: []StreamFile{badMeta}}).ValidateWire() == nil, "accepted invalid stream file metadata: %+v", badMeta)
	}
	half := int64(MaxStreamBytes)/2 + 1
	overflow := Request{
		StreamFiles: []StreamFile{{Name: "a.bin", MediaType: "application/octet-stream", Size: half}, {Name: "b.bin", MediaType: "application/octet-stream", Size: half}},
	}
	mustErrIf(t, overflow.ValidateWire() == nil, "accepted combined streamed files exceeding MaxStreamBytes")
	exact := Request{
		StreamFiles: []StreamFile{
			{Name: "a.bin", MediaType: "application/octet-stream", Size: MaxStreamBytes / 2},
			{Name: "b.bin", MediaType: "application/octet-stream", Size: MaxStreamBytes - MaxStreamBytes/2},
		},
	}
	mustErrf(t, exact.ValidateWire(), "rejected exact MaxStreamBytes boundary")
}

func TestClipboardFileWireAndOperations(t *testing.T) {
	doc := files.Document{Name: "résumé.txt", MediaType: "text/plain", Data: []byte("sample")}
	docs := []files.Document{doc}
	png := testPNG(t, 1, 1)
	write := Clipboard{Operation: ClipboardWriteFiles, Files: docs}
	read := Clipboard{Operation: ClipboardReadFiles}
	mustErrIf(t, write.Validate() != nil || write.IsRead() || read.Validate() != nil || !read.IsRead(), "invalid file operation")
	wire, err := json.Marshal(write)
	var decoded Clipboard
	mustErrIf(t, err != nil || json.Unmarshal(wire, &decoded) != nil || !reflect.DeepEqual(decoded, write), "clipboard write did not round trip: %s", wire)
	result := ClipboardResult{Files: docs}
	wire, err = json.Marshal(result)
	mustErrIf(t, err != nil || bytes.Contains(wire, []byte(`"text"`)) || !bytes.Contains(wire, []byte(`"data":"c2FtcGxl"`)), "wrong file result shape: %s", wire)
	got := ClipboardResult{Text: "old"}
	mustErrIf(t, json.Unmarshal(wire, &got) != nil || read.Accept(got) != nil || !reflect.DeepEqual(got, result), "clipboard read did not round trip")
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
		mustErrLogIf(t, read.Accept(bad) == nil, "accepted mismatched document result")
	}
	for _, bad := range []string{
		`{"files":[]}`, `{"files":null}`, `{"files":[{},{},{},{},{}]}`,
		`{"files":[{"data":"!"}]}`, `{"files":[{"path":"private.txt"}]}`,
		`{"files":[{"name":"\ud800"}]}`, `{"files":[{}],"text":""}`,
		`{"image":null,"files":[{}]}`, `{"text":"","files":null}`, `{"files":[{}],"files":[{}]}`,
	} {
		mustErrLogIf(t, json.Unmarshal([]byte(bad), &got) == nil, "accepted bad file wire %s", bad)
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
		mustErrIf(t, (write.Validate() == nil) != want || (read.Accept(ClipboardResult{Files: docs}) == nil) != want, "wrong validation for %d documents, want valid=%v", len(docs), want)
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

func testPNG(t *testing.T, width, height int) ClipboardImage {
	t.Helper()
	var data bytes.Buffer
	mustErr(t, png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, width, height))))
	return ClipboardImage{MediaType: ClipboardPNGMediaType, Data: data.Bytes()}
}

func TestClipboardPNGValidation(t *testing.T) {
	valid := testPNG(t, MaxImageDimension, 1)
	mustErr(t, valid.Validate())
	padded := append(bytes.Clone(valid.Data), 0, 0, 42)
	parsed, err := ParseClipboardPNG(padded)
	mustErrIf(t, err != nil || !reflect.DeepEqual(parsed, valid), "padded native PNG did not round trip: %v", err)
	badCRC := bytes.Clone(valid.Data)
	badCRC[len(badCRC)-1] ^= 1
	if _, err := png.DecodeConfig(bytes.NewReader(badCRC)); err != nil {
		t.Fatalf("corrupt PNG fixture must pass header decoding: %v", err)
	}
	var large bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	mustErr(t, encoder.Encode(&large, image.NewNRGBA(image.Rect(0, 0, 600, 600))))
	if large.Len() <= MaxImageBytes {
		t.Fatalf("valid oversized PNG fixture is only %d bytes", large.Len())
	}
	for name, invalid := range map[string]ClipboardImage{
		"empty":      {MediaType: ClipboardPNGMediaType},
		"type":       {MediaType: "image/jpeg", Data: valid.Data},
		"oversize":   {MediaType: ClipboardPNGMediaType, Data: large.Bytes()},
		"wide":       testPNG(t, MaxImageDimension+1, 1),
		"tall":       testPNG(t, 1, MaxImageDimension+1),
		"truncated":  {MediaType: ClipboardPNGMediaType, Data: valid.Data[:len(valid.Data)-13]},
		"bad CRC":    {MediaType: ClipboardPNGMediaType, Data: badCRC},
		"padded":     {MediaType: ClipboardPNGMediaType, Data: padded},
		"wrong data": {MediaType: ClipboardPNGMediaType, Data: []byte("not an image")},
	} {
		t.Run(name, func(t *testing.T) { mustErrIf(t, invalid.Validate() == nil, "accepted invalid PNG") })
	}
}

func TestClipboardImageWireAndOperation(t *testing.T) {
	image := testPNG(t, 2, 3)
	write := Clipboard{Operation: ClipboardWriteImage, Image: &image}
	wire, err := json.Marshal(write)
	mustErr(t, err)
	var decodedWrite Clipboard
	if err := json.Unmarshal(wire, &decodedWrite); err != nil || decodedWrite.Validate() != nil || !reflect.DeepEqual(decodedWrite, write) {
		t.Fatalf("image write did not round trip: %v", err)
	}
	for _, bad := range []Clipboard{
		{Image: &image},
		{Operation: ClipboardRead, Image: &image},
		{Operation: ClipboardReadImage, Image: &image},
		{Operation: ClipboardReadImage, Text: "text"},
		{Operation: ClipboardWriteImage},
		{Operation: ClipboardWriteImage, Image: &ClipboardImage{MediaType: ClipboardPNGMediaType, Data: []byte("invalid PNG")}},
		{Operation: ClipboardWriteImage, Image: &image, Text: "text"},
	} {
		mustErrIf(t, bad.Validate() == nil, "accepted invalid image request: %+v", bad)
	}
	read := Clipboard{Operation: ClipboardReadImage}
	result := ClipboardResult{Image: &image}
	wire, err = json.Marshal(result)
	mustErrIf(t, err != nil || bytes.Contains(wire, []byte(`"text"`)), "image result has the wrong JSON shape: %s, %v", wire, err)
	decodedResult := ClipboardResult{Text: "previous result"}
	if err := json.Unmarshal(wire, &decodedResult); err != nil || read.Accept(decodedResult) != nil || !reflect.DeepEqual(decodedResult, result) {
		t.Fatalf("image result did not round trip: %v", err)
	}
	var text ClipboardResult
	if err := json.Unmarshal([]byte(`{"text":""}`), &text); err != nil || text.Validate() != nil {
		t.Fatalf("empty text did not round trip: %v", err)
	}
	mustErrIf(t, read.Accept(text) == nil || (Clipboard{Operation: ClipboardRead}).Accept(result) == nil || write.Accept(result) == nil,
		"accepted a clipboard result for the wrong operation")
	for _, wire := range []string{
		`{"text":"","image":{"mediaType":"image/png","data":"AA=="}}`,
		`{"image":{"mediaType":"image/png","data":"!"}}`,
		`{"image":{"mediaType":"image/png","data":"AA==","path":"image.png"}}`,
	} {
		mustErrIf(t, json.Unmarshal([]byte(wire), &decodedResult) == nil, "accepted an invalid clipboard result: %s", wire)
	}
}
