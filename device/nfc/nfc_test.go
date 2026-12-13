package nfc

import (
	"bytes"
	"encoding/json"
	"mime"
	"strings"
	"testing"
)

func TestRequestValidationAndDefaults(t *testing.T) {
	defaults := Request{Operation: ReadNDEF}
	if err := defaults.Validate(); err != nil {
		t.Fatal(err)
	}
	if defaults.EffectiveTimeoutMillis() != DefaultTimeoutMillis ||
		defaults.EffectiveMaxRecords() != DefaultMaxRecords ||
		defaults.EffectiveMaxRecordBytes() != DefaultMaxRecordBytes {
		t.Fatalf("unexpected defaults: timeout=%d records=%d bytes=%d",
			defaults.EffectiveTimeoutMillis(), defaults.EffectiveMaxRecords(), defaults.EffectiveMaxRecordBytes())
	}

	atMax := Request{
		Operation:      ReadNDEF,
		TimeoutMillis:  MaxTimeoutMillis,
		MaxRecords:     MaxRecordsLimit,
		MaxRecordBytes: MaxRecordBytesLimit,
	}
	if err := atMax.Validate(); err != nil {
		t.Fatal(err)
	}
	if atMax.EffectiveTimeoutMillis() != MaxTimeoutMillis ||
		atMax.EffectiveMaxRecords() != MaxRecordsLimit ||
		atMax.EffectiveMaxRecordBytes() != MaxRecordBytesLimit {
		t.Fatalf("explicit bounds were not preserved")
	}

	for _, tc := range []struct {
		name   string
		change func(*Request)
	}{
		{"empty operation", func(r *Request) { r.Operation = "" }},
		{"unknown operation", func(r *Request) { r.Operation = "lock-ndef" }},
		{"write operation with read limits", func(r *Request) { r.Operation = WriteNDEF }},
		{"read operation with records", func(r *Request) { r.Records = []Record{{Kind: RecordText, Text: "hi"}} }},
		{"negative timeout", func(r *Request) { r.TimeoutMillis = -1 }},
		{"excess timeout", func(r *Request) { r.TimeoutMillis = MaxTimeoutMillis + 1 }},
		{"negative maxRecords", func(r *Request) { r.MaxRecords = -1 }},
		{"excess maxRecords", func(r *Request) { r.MaxRecords = MaxRecordsLimit + 1 }},
		{"negative maxRecordBytes", func(r *Request) { r.MaxRecordBytes = -1 }},
		{"excess maxRecordBytes", func(r *Request) { r.MaxRecordBytes = MaxRecordBytesLimit + 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := atMax
			tc.change(&req)
			if err := req.Validate(); err == nil {
				t.Fatalf("accepted invalid NFC request %+v", req)
			}
		})
	}
}

func TestAcceptValidRecords(t *testing.T) {
	req := Request{Operation: ReadNDEF, TimeoutMillis: 5000, MaxRecords: 5, MaxRecordBytes: 512}
	validTag := "nfc-0123456789abcdef0123456789abcdef"

	for _, tc := range []struct {
		name   string
		result Result
	}{
		{
			name:   "empty NDEF records without tag ID",
			result: Result{Records: []Record{}},
		},
		{
			name: "all five record kinds with opaque tag ID",
			result: Result{
				TagID: validTag,
				Records: []Record{
					{Kind: RecordText, Language: "en-US", Text: "Hello\nNFC!"},
					{Kind: RecordURI, URI: "https://example.com/tag/42"},
					{Kind: RecordMIME, MIMEType: "application/json; charset=utf-8", Payload: []byte(`{"ok":true}`)},
					{Kind: RecordExternal, External: "example.com:badge", Payload: []byte{1, 2, 3}},
					{Kind: RecordUnknown, Payload: []byte{0xde, 0xad}},
				},
			},
		},
		{
			name: "empty text without language and empty binary payloads",
			result: Result{
				Records: []Record{
					{Kind: RecordText, Text: ""},
					{Kind: RecordMIME, MIMEType: "application/octet-stream"},
					{Kind: RecordExternal, External: "example.com:empty"},
					{Kind: RecordUnknown},
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.result.Validate(); err != nil {
				t.Fatalf("Result.Validate failed: %v", err)
			}
			if err := req.Accept(tc.result); err != nil {
				t.Fatalf("Request.Accept failed: %v", err)
			}
		})
	}
}

func TestAcceptRejectsInvalidOrOversizedResults(t *testing.T) {
	req := Request{Operation: ReadNDEF, TimeoutMillis: 5000, MaxRecords: 2, MaxRecordBytes: 32}
	validTag := "nfc-0123456789abcdef0123456789abcdef"
	validText := Record{Kind: RecordText, Language: "en", Text: "ok"}

	for _, tc := range []struct {
		name   string
		result Result
	}{
		{"nil records slice", Result{TagID: validTag}},
		{"raw hardware UID", Result{TagID: "04:A1:B2:C3:D4:E5:F6", Records: []Record{validText}}},
		{"uppercase tag token", Result{TagID: "nfc-0123456789ABCDEF0123456789abcdef", Records: []Record{validText}}},
		{"wrong prefix token", Result{TagID: "ble-0123456789abcdef0123456789abcdef", Records: []Record{validText}}},
		{"too many records", Result{Records: []Record{validText, validText, validText}}},
		{"unknown kind", Result{Records: []Record{{Kind: "smart-poster"}}}},
		{"text invalid UTF-8", Result{Records: []Record{{Kind: RecordText, Text: string([]byte{0xff, 0xfe})}}}},
		{"text with NUL byte", Result{Records: []Record{{Kind: RecordText, Text: "a\x00b"}}}},
		{"text exceeds request maxRecordBytes", Result{Records: []Record{{Kind: RecordText, Text: strings.Repeat("a", 33)}}}},
		{"text invalid language", Result{Records: []Record{{Kind: RecordText, Language: "en US!", Text: "hi"}}}},
		{"text extra URI field", Result{Records: []Record{{Kind: RecordText, Text: "hi", URI: "https://example.com"}}}},
		{"text extra payload", Result{Records: []Record{{Kind: RecordText, Text: "hi", Payload: []byte{1}}}}},
		{"URI empty", Result{Records: []Record{{Kind: RecordURI}}}},
		{"URI with control char", Result{Records: []Record{{Kind: RecordURI, URI: "https://example.com/\n"}}}},
		{"URI exceeds maxRecordBytes", Result{Records: []Record{{Kind: RecordURI, URI: "https://example.com/" + strings.Repeat("x", 20)}}}},
		{"URI extra text field", Result{Records: []Record{{Kind: RecordURI, URI: "https://example.com", Text: "x"}}}},
		{"MIME missing type", Result{Records: []Record{{Kind: RecordMIME, Payload: []byte("a")}}}},
		{"MIME malformed type", Result{Records: []Record{{Kind: RecordMIME, MIMEType: "not a mime type"}}}},
		{"MIME type exceeds MaxTypeBytes", Result{Records: []Record{{Kind: RecordMIME, MIMEType: "application/x-" + strings.Repeat("a", 250), Payload: []byte{1}}}}},
		{"MIME payload exceeds maxRecordBytes", Result{Records: []Record{{Kind: RecordMIME, MIMEType: "text/plain", Payload: bytes.Repeat([]byte("a"), 33)}}}},
		{"MIME extra external field", Result{Records: []Record{{Kind: RecordMIME, MIMEType: "text/plain", External: "a:b"}}}},
		{"external missing type", Result{Records: []Record{{Kind: RecordExternal, Payload: []byte{1}}}}},
		{"external control char", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:\x07"}}}},
		{"external exceeds type limit", Result{Records: []Record{{Kind: RecordExternal, External: strings.Repeat("a", MaxTypeBytes+1)}}}},
		{"external payload exceeds limit", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", Payload: bytes.Repeat([]byte{1}, 33)}}}},
		{"external extra text field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", Text: "x"}}}},
		{"external extra language field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", Language: "en"}}}},
		{"external extra URI field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", URI: "https://example.com"}}}},
		{"external extra mimeType field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", MIMEType: "text/plain"}}}},
		{"unknown payload exceeds limit", Result{Records: []Record{{Kind: RecordUnknown, Payload: bytes.Repeat([]byte{1}, 33)}}}},
		{"unknown extra mimeType", Result{Records: []Record{{Kind: RecordUnknown, MIMEType: "text/plain"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := req.Accept(tc.result); err == nil {
				t.Fatalf("accepted invalid result %+v", tc.result)
			}
		})
	}

	// Confirm the oversized MIME type is still valid syntax for mime.ParseMediaType
	// so the MaxTypeBytes check is what rejects it, and verify Result.Validate also
	// rejects it and every forbidden external cross-field.
	longMIME := "application/x-" + strings.Repeat("a", 250)
	if len(longMIME) <= MaxTypeBytes {
		t.Fatalf("test fixture MIME type length = %d, want > %d", len(longMIME), MaxTypeBytes)
	}
	if _, _, err := mime.ParseMediaType(longMIME); err != nil {
		t.Fatalf("test fixture MIME type must parse with mime.ParseMediaType: %v", err)
	}
	for _, tc := range []struct {
		name   string
		result Result
	}{
		{"MIME type exceeds MaxTypeBytes", Result{Records: []Record{{Kind: RecordMIME, MIMEType: longMIME, Payload: []byte{1}}}}},
		{"external extra text field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", Text: "x"}}}},
		{"external extra language field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", Language: "en"}}}},
		{"external extra URI field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", URI: "https://example.com"}}}},
		{"external extra mimeType field", Result{Records: []Record{{Kind: RecordExternal, External: "example.com:x", MIMEType: "text/plain"}}}},
	} {
		t.Run("Validate/"+tc.name, func(t *testing.T) {
			if err := tc.result.Validate(); err == nil {
				t.Fatalf("Result.Validate accepted invalid result %+v", tc.result)
			}
		})
	}
}

func TestCombinedPayloadCap(t *testing.T) {
	req := Request{Operation: ReadNDEF} // defaults: 16 records, 4096 bytes each, 16 KiB combined
	fourKiB := bytes.Repeat([]byte("a"), MaxRecordBytesLimit)

	// 4 * 4096 == 16384 == MaxTotalPayloadBytes -> accepted.
	atLimit := Result{Records: []Record{
		{Kind: RecordUnknown, Payload: fourKiB},
		{Kind: RecordUnknown, Payload: fourKiB},
		{Kind: RecordUnknown, Payload: fourKiB},
		{Kind: RecordUnknown, Payload: fourKiB},
	}}
	if err := req.Accept(atLimit); err != nil {
		t.Fatalf("rejected result exactly at 16 KiB combined cap: %v", err)
	}

	// Adding 1 more byte exceeds 16 KiB combined cap -> rejected.
	overLimit := Result{Records: append(atLimit.Records, Record{Kind: RecordText, Text: "x"})}
	if err := req.Accept(overLimit); err == nil {
		t.Fatal("accepted result exceeding 16 KiB combined cap")
	}
	if err := overLimit.Validate(); err == nil {
		t.Fatal("Result.Validate accepted result exceeding 16 KiB combined cap")
	}
}

func TestWriteRequestValidationAndDefaults(t *testing.T) {
	defaults := Request{
		Operation: WriteNDEF,
		Records: []Record{
			{Kind: RecordText, Language: "en-US", Text: "Hello\nNFC!"},
			{Kind: RecordURI, URI: "https://example.com/tag/42"},
			{Kind: RecordMIME, MIMEType: "application/json; charset=utf-8", Payload: []byte(`{"ok":true}`)},
			{Kind: RecordExternal, External: "example.com:badge", Payload: []byte{1, 2, 3}},
		},
	}
	if err := defaults.Validate(); err != nil {
		t.Fatalf("valid write request rejected: %v", err)
	}
	if defaults.EffectiveTimeoutMillis() != DefaultTimeoutMillis {
		t.Fatalf("default write timeout = %d, want %d", defaults.EffectiveTimeoutMillis(), DefaultTimeoutMillis)
	}

	// Empty text without language and empty binary payloads on MIME/External are valid.
	minimal := Request{
		Operation:     WriteNDEF,
		TimeoutMillis: MaxTimeoutMillis,
		Records: []Record{
			{Kind: RecordText, Text: ""},
			{Kind: RecordMIME, MIMEType: "application/octet-stream"},
			{Kind: RecordExternal, External: "example.com:empty"},
		},
	}
	if err := minimal.Validate(); err != nil {
		t.Fatalf("minimal valid write request rejected: %v", err)
	}
	if minimal.EffectiveTimeoutMillis() != MaxTimeoutMillis {
		t.Fatalf("explicit write timeout = %d, want %d", minimal.EffectiveTimeoutMillis(), MaxTimeoutMillis)
	}

	validText := Record{Kind: RecordText, Language: "en", Text: "ok"}
	tooMany := make([]Record, MaxRecordsLimit+1)
	for i := range tooMany {
		tooMany[i] = validText
	}

	for _, tc := range []struct {
		name string
		req  Request
	}{
		{"no records", Request{Operation: WriteNDEF}},
		{"empty records slice", Request{Operation: WriteNDEF, Records: []Record{}}},
		{"too many records", Request{Operation: WriteNDEF, Records: tooMany}},
		{"negative timeout", Request{Operation: WriteNDEF, TimeoutMillis: -1, Records: []Record{validText}}},
		{"excess timeout", Request{Operation: WriteNDEF, TimeoutMillis: MaxTimeoutMillis + 1, Records: []Record{validText}}},
		{"maxRecords set on write", Request{Operation: WriteNDEF, MaxRecords: 4, Records: []Record{validText}}},
		{"maxRecordBytes set on write", Request{Operation: WriteNDEF, MaxRecordBytes: 128, Records: []Record{validText}}},
		{"unknown record kind", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordUnknown, Payload: []byte{1}}}}},
		{"empty record kind", Request{Operation: WriteNDEF, Records: []Record{{}}}},
		{"unsupported record kind", Request{Operation: WriteNDEF, Records: []Record{{Kind: "smart-poster"}}}},
		{"text invalid UTF-8", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Text: string([]byte{0xff, 0xfe})}}}},
		{"text with NUL byte", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Text: "a\x00b"}}}},
		{"text exceeds 4096 bytes", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Text: strings.Repeat("a", MaxRecordBytesLimit+1)}}}},
		{"text leading hyphen language", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Language: "-en", Text: "hi"}}}},
		{"text trailing hyphen language", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Language: "en-", Text: "hi"}}}},
		{"text double hyphen language", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Language: "en--US", Text: "hi"}}}},
		{"text language over 63 bytes", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Language: strings.Repeat("a", 64), Text: "hi"}}}},
		{"text invalid language char", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Language: "en US!", Text: "hi"}}}},
		{"text extra URI", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Text: "hi", URI: "https://example.com"}}}},
		{"text extra payload", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordText, Text: "hi", Payload: []byte{1}}}}},
		{"URI empty", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordURI}}}},
		{"URI control char", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordURI, URI: "https://example.com/\n"}}}},
		{"URI space", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordURI, URI: "https://example.com/a b"}}}},
		{"URI exceeds 4096 bytes", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordURI, URI: "https://example.com/" + strings.Repeat("x", MaxRecordBytesLimit)}}}},
		{"URI extra text", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordURI, URI: "https://example.com", Text: "x"}}}},
		{"MIME missing type", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordMIME, Payload: []byte{1}}}}},
		{"MIME malformed type", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordMIME, MIMEType: "not-a-mime"}}}},
		{"MIME non-ASCII type", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordMIME, MIMEType: "text/plain; x=é"}}}},
		{"MIME type exceeds 255 bytes", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordMIME, MIMEType: "application/x-" + strings.Repeat("a", 242)}}}},
		{"MIME payload exceeds 4096 bytes", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordMIME, MIMEType: "application/octet-stream", Payload: bytes.Repeat([]byte{1}, MaxRecordBytesLimit+1)}}}},
		{"MIME extra external", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordMIME, MIMEType: "text/plain", External: "example.com:x"}}}},
		{"external missing type", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, Payload: []byte{1}}}}},
		{"external missing colon", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "example.com"}}}},
		{"external empty domain", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: ":badge"}}}},
		{"external empty type", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "example.com:"}}}},
		{"external double dot domain", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "a..b:badge"}}}},
		{"external space in type", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "example.com:my badge"}}}},
		{"external non-ASCII type", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "example.com:café"}}}},
		{"external exceeds 255 bytes", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "example.com:" + strings.Repeat("a", 244)}}}},
		{"external payload exceeds 4096 bytes", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "example.com:x", Payload: bytes.Repeat([]byte{1}, MaxRecordBytesLimit+1)}}}},
		{"external extra mimeType", Request{Operation: WriteNDEF, Records: []Record{{Kind: RecordExternal, External: "example.com:x", MIMEType: "text/plain"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.req.Validate(); err == nil {
				t.Fatalf("accepted invalid write request %+v", tc.req)
			}
		})
	}
}

func TestWriteCombinedPayloadCap(t *testing.T) {
	fourKiB := bytes.Repeat([]byte("a"), MaxRecordBytesLimit)
	atLimit := Request{
		Operation: WriteNDEF,
		Records: []Record{
			{Kind: RecordMIME, MIMEType: "application/octet-stream", Payload: fourKiB},
			{Kind: RecordMIME, MIMEType: "application/octet-stream", Payload: fourKiB},
			{Kind: RecordMIME, MIMEType: "application/octet-stream", Payload: fourKiB},
			{Kind: RecordMIME, MIMEType: "application/octet-stream", Payload: fourKiB},
		},
	}
	if err := atLimit.Validate(); err != nil {
		t.Fatalf("rejected write request exactly at 16 KiB combined cap: %v", err)
	}
	overLimit := Request{
		Operation: WriteNDEF,
		Records:   append(append([]Record(nil), atLimit.Records...), Record{Kind: RecordText, Text: "x"}),
	}
	if err := overLimit.Validate(); err == nil {
		t.Fatal("accepted write request exceeding 16 KiB combined cap")
	}
}

func TestWriteAcceptValidAndInvalidResults(t *testing.T) {
	validTag := "nfc-0123456789abcdef0123456789abcdef"
	writeReq := Request{
		Operation: WriteNDEF,
		Records: []Record{
			{Kind: RecordText, Language: "en", Text: "Hello"},
			{Kind: RecordURI, URI: "https://example.com"},
		},
	}
	readReq := Request{Operation: ReadNDEF}

	for _, tc := range []struct {
		name   string
		result Result
	}{
		{"existing NDEF tag with tagId", Result{TagID: validTag, RecordCount: 2, BytesWritten: 42}},
		{"formatted tag without tagId", Result{RecordCount: 2, BytesWritten: 42, Formatted: true}},
		{"at max encoded bytes", Result{TagID: validTag, RecordCount: 2, BytesWritten: MaxEncodedMessageBytes}},
	} {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			if err := tc.result.Validate(); err != nil {
				t.Fatalf("Result.Validate failed: %v", err)
			}
			if err := writeReq.Accept(tc.result); err != nil {
				t.Fatalf("Request.Accept failed: %v", err)
			}
			if err := readReq.Accept(tc.result); err == nil {
				t.Fatalf("read request accepted write result %+v", tc.result)
			}
		})
	}

	for _, tc := range []struct {
		name   string
		result Result
	}{
		{"empty result", Result{}},
		{"only tagId", Result{TagID: validTag}},
		{"only formatted", Result{Formatted: true}},
		{"raw hardware UID", Result{TagID: "04:A1:B2:C3", RecordCount: 2, BytesWritten: 42}},
		{"zero recordCount", Result{TagID: validTag, RecordCount: 0, BytesWritten: 42}},
		{"negative recordCount", Result{TagID: validTag, RecordCount: -1, BytesWritten: 42}},
		{"mismatched recordCount", Result{TagID: validTag, RecordCount: 1, BytesWritten: 42}},
		{"excess recordCount", Result{TagID: validTag, RecordCount: MaxRecordsLimit + 1, BytesWritten: 42}},
		{"zero bytesWritten", Result{TagID: validTag, RecordCount: 2, BytesWritten: 0}},
		{"negative bytesWritten", Result{TagID: validTag, RecordCount: 2, BytesWritten: -5}},
		{"excess bytesWritten", Result{TagID: validTag, RecordCount: 2, BytesWritten: MaxEncodedMessageBytes + 1}},
		{"carries read records", Result{TagID: validTag, Records: []Record{}, RecordCount: 2, BytesWritten: 42}},
		{"read-only result", Result{TagID: validTag, Records: []Record{{Kind: RecordText, Text: "hi"}}}},
	} {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			if err := writeReq.Accept(tc.result); err == nil {
				t.Fatalf("write request accepted invalid result %+v", tc.result)
			}
		})
	}
}

func TestResultJSONRoundTripAndStrictDecode(t *testing.T) {
	validTag := "nfc-0123456789abcdef0123456789abcdef"

	// Read result with empty non-nil slice preserves "records": [] across JSON round-trip.
	emptyRead := Result{TagID: validTag, Records: []Record{}}
	raw, err := json.Marshal(emptyRead)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"records":[]`) {
		t.Fatalf("empty read result omitted records array: %s", raw)
	}
	var decodedRead Result
	if err := json.Unmarshal(raw, &decodedRead); err != nil {
		t.Fatalf("unmarshal empty read result: %v", err)
	}
	if decodedRead.Records == nil || len(decodedRead.Records) != 0 || decodedRead.TagID != validTag {
		t.Fatalf("round-tripped empty read result = %+v", decodedRead)
	}

	// Write result omits "records" and preserves fields.
	writeRes := Result{TagID: validTag, RecordCount: 2, BytesWritten: 64, Formatted: true}
	raw, err = json.Marshal(writeRes)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"records"`) {
		t.Fatalf("write result unexpectedly included records key: %s", raw)
	}
	var decodedWrite Result
	if err := json.Unmarshal(raw, &decodedWrite); err != nil {
		t.Fatalf("unmarshal write result: %v", err)
	}
	if decodedWrite.Records != nil || decodedWrite.TagID != validTag ||
		decodedWrite.RecordCount != 2 || decodedWrite.BytesWritten != 64 || !decodedWrite.Formatted {
		t.Fatalf("round-tripped write result = %+v", decodedWrite)
	}

	// Strict UnmarshalJSON rejects unknown fields, null records, and invalid UTF-8.
	for _, tc := range []struct {
		name string
		json string
	}{
		{"unknown top-level field", `{"tagId":"nfc-0123456789abcdef0123456789abcdef","recordCount":1,"bytesWritten":10,"locked":true}`},
		{"unknown record field", `{"records":[{"kind":"text","text":"hi","extra":1}]}`},
		{"null records", `{"records":null}`},
		{"null records with write fields", `{"records":null,"recordCount":1,"bytesWritten":10}`},
		{"invalid UTF-8 in JSON", "{\"records\":[{\"kind\":\"text\",\"text\":\"\xff\xfe\"}]}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out Result
			if err := json.Unmarshal([]byte(tc.json), &out); err == nil {
				t.Fatalf("Unmarshal accepted invalid JSON %s -> %+v", tc.json, out)
			}
		})
	}
}
