package nfc

import (
	"bytes"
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
		{"write operation", func(r *Request) { r.Operation = "write-ndef" }},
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
