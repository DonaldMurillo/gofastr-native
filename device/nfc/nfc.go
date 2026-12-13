// Package nfc defines a bounded foreground NFC NDEF tag reading and writing contract.
package nfc

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"mime"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	// ReadNDEF is the separately discoverable read-only NDEF operation under nfc/v1.
	ReadNDEF = "read-ndef"
	// WriteNDEF is the separately discoverable NDEF tag write operation under nfc/v1.
	WriteNDEF = "write-ndef"

	DefaultTimeoutMillis  = 10000
	MaxTimeoutMillis      = 30000
	DefaultMaxRecords     = 16
	MaxRecordsLimit       = 16
	DefaultMaxRecordBytes = 4096
	MaxRecordBytesLimit   = 4096
	MaxTotalPayloadBytes  = 16 << 10 // 16 KiB combined cap across all records
	MaxTypeBytes          = 256
	// MaxWriteTypeBytes is the NDEF wire TYPE_LENGTH single-octet ceiling for writes.
	MaxWriteTypeBytes = 255
	MaxLanguageBytes  = 63
	// MaxEncodedMessageBytes bounds the serialized NDEF message bytes written to a tag.
	MaxEncodedMessageBytes = 24 << 10
)

// RecordKind classifies an NDEF record.
type RecordKind string

const (
	RecordText     RecordKind = "text"
	RecordURI      RecordKind = "uri"
	RecordMIME     RecordKind = "mime"
	RecordExternal RecordKind = "external"
	RecordUnknown  RecordKind = "unknown"
)

var (
	tagID             = regexp.MustCompile(`^nfc-[0-9a-f]{32}$`)
	languageCode      = regexp.MustCompile(`^[A-Za-z0-9-]{1,63}$`)
	writeLanguageCode = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	mimeTypePattern   = regexp.MustCompile(`^[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+(?:;[^\r\n\x00-\x1f]*)?$`)
	externalDomain    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?$`)
)

// Request starts one explicit foreground NFC NDEF read or write.
// For ReadNDEF, zero TimeoutMillis, MaxRecords, or MaxRecordBytes selects the package default.
// For WriteNDEF, zero TimeoutMillis selects DefaultTimeoutMillis and Records holds 1 to
// MaxRecordsLimit NDEF records to write without locking or making the tag read-only.
type Request struct {
	Operation      string   `json:"operation"`
	TimeoutMillis  int      `json:"timeoutMillis,omitempty"`
	MaxRecords     int      `json:"maxRecords,omitempty"`
	MaxRecordBytes int      `json:"maxRecordBytes,omitempty"`
	Records        []Record `json:"records,omitempty"`
}

// EffectiveTimeoutMillis returns TimeoutMillis or DefaultTimeoutMillis when zero.
func (r Request) EffectiveTimeoutMillis() int {
	if r.TimeoutMillis == 0 {
		return DefaultTimeoutMillis
	}
	return r.TimeoutMillis
}

// EffectiveMaxRecords returns MaxRecords or DefaultMaxRecords when zero.
func (r Request) EffectiveMaxRecords() int {
	if r.MaxRecords == 0 {
		return DefaultMaxRecords
	}
	return r.MaxRecords
}

// EffectiveMaxRecordBytes returns MaxRecordBytes or DefaultMaxRecordBytes when zero.
func (r Request) EffectiveMaxRecordBytes() int {
	if r.MaxRecordBytes == 0 {
		return DefaultMaxRecordBytes
	}
	return r.MaxRecordBytes
}

// Record is one bounded NDEF record.
type Record struct {
	Kind     RecordKind `json:"kind"`
	Text     string     `json:"text,omitempty"`
	Language string     `json:"language,omitempty"`
	URI      string     `json:"uri,omitempty"`
	MIMEType string     `json:"mimeType,omitempty"`
	External string     `json:"external,omitempty"`
	Payload  []byte     `json:"payload,omitempty"`
}

// Result holds the opaque per-process tag token and either decoded NDEF records
// (for ReadNDEF) or write confirmation metadata (for WriteNDEF).
// TagID is opaque and local to the current app process; raw hardware UIDs are never accepted.
type Result struct {
	TagID        string   `json:"tagId,omitempty"`
	Records      []Record `json:"records,omitempty"`
	RecordCount  int      `json:"recordCount,omitempty"`
	BytesWritten int      `json:"bytesWritten,omitempty"`
	Formatted    bool     `json:"formatted,omitempty"`
}

// MarshalJSON omits nil Records while preserving explicit empty record slices
// (an empty NDEF message from ReadNDEF) across JSON round-trips.
func (res Result) MarshalJSON() ([]byte, error) {
	var wire struct {
		TagID        string    `json:"tagId,omitempty"`
		Records      *[]Record `json:"records,omitempty"`
		RecordCount  int       `json:"recordCount,omitempty"`
		BytesWritten int       `json:"bytesWritten,omitempty"`
		Formatted    bool      `json:"formatted,omitempty"`
	}
	wire.TagID = res.TagID
	if res.Records != nil {
		wire.Records = &res.Records
	}
	wire.RecordCount = res.RecordCount
	wire.BytesWritten = res.BytesWritten
	wire.Formatted = res.Formatted
	return json.Marshal(wire)
}

// UnmarshalJSON rejects unknown fields, null record lists, and malformed UTF-8.
func (res *Result) UnmarshalJSON(data []byte) error {
	var wire struct {
		TagID        string         `json:"tagId,omitempty"`
		Records      jsontext.Value `json:"records,omitempty"`
		RecordCount  int            `json:"recordCount,omitempty"`
		BytesWritten int            `json:"bytesWritten,omitempty"`
		Formatted    bool           `json:"formatted,omitempty"`
	}
	if err := jsonv2.Unmarshal(data, &wire, jsonv2.RejectUnknownMembers(true)); err != nil {
		return errors.New("nfc: invalid result JSON")
	}
	var records []Record
	if len(wire.Records) > 0 {
		if err := jsonv2.Unmarshal(wire.Records, &records, jsonv2.RejectUnknownMembers(true)); err != nil {
			return errors.New("nfc: invalid NDEF records JSON")
		}
		if records == nil {
			return errors.New("nfc: null NDEF records list")
		}
	}
	*res = Result{
		TagID:        wire.TagID,
		Records:      records,
		RecordCount:  wire.RecordCount,
		BytesWritten: wire.BytesWritten,
		Formatted:    wire.Formatted,
	}
	return nil
}

// Validate checks the request operation, arguments, and explicit bounds.
func (r Request) Validate() error {
	if r.TimeoutMillis < 0 || r.TimeoutMillis > MaxTimeoutMillis {
		return errors.New("nfc: timeoutMillis must be between 0 and 30000")
	}
	switch r.Operation {
	case ReadNDEF:
		if len(r.Records) != 0 {
			return errors.New("nfc: read-ndef cannot carry records")
		}
		if r.MaxRecords < 0 || r.MaxRecords > MaxRecordsLimit {
			return errors.New("nfc: maxRecords must be between 0 and 16")
		}
		if r.MaxRecordBytes < 0 || r.MaxRecordBytes > MaxRecordBytesLimit {
			return errors.New("nfc: maxRecordBytes must be between 0 and 4096")
		}
		return nil

	case WriteNDEF:
		if r.MaxRecords != 0 || r.MaxRecordBytes != 0 {
			return errors.New("nfc: write-ndef cannot set read limits")
		}
		if len(r.Records) == 0 || len(r.Records) > MaxRecordsLimit {
			return errors.New("nfc: write-ndef requires between 1 and 16 records")
		}
		totalBytes := 0
		for _, record := range r.Records {
			size, err := validateWriteRecord(record)
			if err != nil {
				return err
			}
			totalBytes += size
			if totalBytes > MaxTotalPayloadBytes {
				return errors.New("nfc: combined NDEF payload exceeds 16 KiB limit")
			}
		}
		return nil

	default:
		return errors.New("nfc: unknown operation")
	}
}

// Validate checks a result against the package maximum bounds and field rules.
func (res Result) Validate() error {
	if res.TagID != "" && !tagID.MatchString(res.TagID) {
		return errors.New("nfc: tagId must be an opaque process-scoped token")
	}
	hasRead := res.Records != nil
	hasWrite := res.RecordCount != 0 || res.BytesWritten != 0 || res.Formatted
	if hasRead && hasWrite {
		return errors.New("nfc: result cannot mix read and write fields")
	}
	if !hasRead && !hasWrite {
		return errors.New("nfc: missing NDEF result content")
	}
	if hasRead {
		return validateReadResult(res, MaxRecordsLimit, MaxRecordBytesLimit)
	}
	return validateWriteResult(res)
}

// Accept checks a completed result against the request's operation, bounds, and record rules.
func (r Request) Accept(result Result) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if result.TagID != "" && !tagID.MatchString(result.TagID) {
		return errors.New("nfc: tagId must be an opaque process-scoped token")
	}
	switch r.Operation {
	case ReadNDEF:
		if result.RecordCount != 0 || result.BytesWritten != 0 || result.Formatted {
			return errors.New("nfc: read-ndef result cannot include write metadata")
		}
		return validateReadResult(result, r.EffectiveMaxRecords(), r.EffectiveMaxRecordBytes())

	case WriteNDEF:
		if result.Records != nil {
			return errors.New("nfc: write-ndef result cannot include records")
		}
		if err := validateWriteResult(result); err != nil {
			return err
		}
		if result.RecordCount != len(r.Records) {
			return errors.New("nfc: written record count does not match request")
		}
		return nil

	default:
		return errors.New("nfc: unknown operation")
	}
}

func validateWriteResult(result Result) error {
	if result.RecordCount < 1 || result.RecordCount > MaxRecordsLimit {
		return errors.New("nfc: recordCount must be between 1 and 16")
	}
	if result.BytesWritten < 1 || result.BytesWritten > MaxEncodedMessageBytes {
		return errors.New("nfc: bytesWritten must be positive and within the encoded NDEF limit")
	}
	return nil
}

func validateReadResult(result Result, maxRecords, maxRecordBytes int) error {
	if result.TagID != "" && !tagID.MatchString(result.TagID) {
		return errors.New("nfc: tagId must be an opaque process-scoped token")
	}
	if result.Records == nil || len(result.Records) > maxRecords {
		return errors.New("nfc: missing or oversized NDEF record list")
	}
	totalBytes := 0
	for _, record := range result.Records {
		size, err := validateRecord(record, maxRecordBytes)
		if err != nil {
			return err
		}
		totalBytes += size
		if totalBytes > MaxTotalPayloadBytes {
			return errors.New("nfc: combined NDEF payload exceeds 16 KiB limit")
		}
	}
	return nil
}

func validateWriteRecord(record Record) (int, error) {
	switch record.Kind {
	case RecordText:
		if record.URI != "" || record.MIMEType != "" || record.External != "" || len(record.Payload) != 0 {
			return 0, errors.New("nfc: text record carries unexpected fields")
		}
		if record.Language != "" && (!writeLanguageCode.MatchString(record.Language) || strings.Contains(record.Language, "--")) {
			return 0, errors.New("nfc: invalid text record language code")
		}
		if !uitext.NoNUL(record.Text, MaxRecordBytesLimit) {
			return 0, errors.New("nfc: invalid or oversized text record")
		}
		return len(record.Text), nil

	case RecordURI:
		if record.Text != "" || record.Language != "" || record.MIMEType != "" || record.External != "" || len(record.Payload) != 0 {
			return 0, errors.New("nfc: URI record carries unexpected fields")
		}
		if record.URI == "" || !uitext.Plain(record.URI, MaxRecordBytesLimit) || strings.ContainsRune(record.URI, ' ') {
			return 0, errors.New("nfc: invalid or oversized URI record")
		}
		return len(record.URI), nil

	case RecordMIME:
		if record.Text != "" || record.Language != "" || record.URI != "" || record.External != "" {
			return 0, errors.New("nfc: MIME record carries unexpected fields")
		}
		if record.MIMEType == "" || len(record.MIMEType) > MaxWriteTypeBytes || !isPrintableASCII(record.MIMEType) {
			return 0, errors.New("nfc: invalid MIME type")
		}
		if !mimeTypePattern.MatchString(record.MIMEType) {
			return 0, errors.New("nfc: malformed MIME type")
		}
		mediaType, _, err := mime.ParseMediaType(record.MIMEType)
		if err != nil || !strings.Contains(mediaType, "/") {
			return 0, errors.New("nfc: malformed MIME type")
		}
		if len(record.Payload) > MaxRecordBytesLimit {
			return 0, errors.New("nfc: MIME record payload exceeds limit")
		}
		return len(record.Payload), nil

	case RecordExternal:
		if record.Text != "" || record.Language != "" || record.URI != "" || record.MIMEType != "" {
			return 0, errors.New("nfc: external record carries unexpected fields")
		}
		if record.External == "" || len(record.External) > MaxWriteTypeBytes || !uitext.Plain(record.External, MaxWriteTypeBytes) {
			return 0, errors.New("nfc: invalid external record type")
		}
		domain, typ, ok := strings.Cut(record.External, ":")
		if !ok || !externalDomain.MatchString(domain) || strings.Contains(domain, "..") || !isNonSpacePrintableASCII(typ) {
			return 0, errors.New("nfc: external record type must be domain:type")
		}
		if len(record.Payload) > MaxRecordBytesLimit {
			return 0, errors.New("nfc: external record payload exceeds limit")
		}
		return len(record.Payload), nil

	default:
		return 0, errors.New("nfc: unsupported NDEF record kind for writing")
	}
}

func isPrintableASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func isNonSpacePrintableASCII(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x21 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func validateRecord(record Record, maxRecordBytes int) (int, error) {
	switch record.Kind {
	case RecordText:
		if record.URI != "" || record.MIMEType != "" || record.External != "" || len(record.Payload) != 0 {
			return 0, errors.New("nfc: text record carries unexpected fields")
		}
		if record.Language != "" && !languageCode.MatchString(record.Language) {
			return 0, errors.New("nfc: invalid text record language code")
		}
		if !uitext.NoNUL(record.Text, maxRecordBytes) {
			return 0, errors.New("nfc: invalid or oversized text record")
		}
		return len(record.Text), nil

	case RecordURI:
		if record.Text != "" || record.Language != "" || record.MIMEType != "" || record.External != "" || len(record.Payload) != 0 {
			return 0, errors.New("nfc: URI record carries unexpected fields")
		}
		if record.URI == "" || !uitext.Plain(record.URI, maxRecordBytes) {
			return 0, errors.New("nfc: invalid or oversized URI record")
		}
		return len(record.URI), nil

	case RecordMIME:
		if record.Text != "" || record.Language != "" || record.URI != "" || record.External != "" {
			return 0, errors.New("nfc: MIME record carries unexpected fields")
		}
		if record.MIMEType == "" || !uitext.Plain(record.MIMEType, MaxTypeBytes) {
			return 0, errors.New("nfc: invalid MIME type")
		}
		mediaType, _, err := mime.ParseMediaType(record.MIMEType)
		if err != nil || !strings.Contains(mediaType, "/") {
			return 0, errors.New("nfc: malformed MIME type")
		}
		if len(record.Payload) > maxRecordBytes {
			return 0, errors.New("nfc: MIME record payload exceeds limit")
		}
		return len(record.Payload), nil

	case RecordExternal:
		if record.Text != "" || record.Language != "" || record.URI != "" || record.MIMEType != "" {
			return 0, errors.New("nfc: external record carries unexpected fields")
		}
		if record.External == "" || !uitext.Plain(record.External, MaxTypeBytes) {
			return 0, errors.New("nfc: invalid external record type")
		}
		if len(record.Payload) > maxRecordBytes {
			return 0, errors.New("nfc: external record payload exceeds limit")
		}
		return len(record.Payload), nil

	case RecordUnknown:
		if record.Text != "" || record.Language != "" || record.URI != "" || record.MIMEType != "" || record.External != "" {
			return 0, errors.New("nfc: unknown record carries unexpected fields")
		}
		if len(record.Payload) > maxRecordBytes {
			return 0, errors.New("nfc: unknown record payload exceeds limit")
		}
		return len(record.Payload), nil

	default:
		return 0, errors.New("nfc: unknown record kind")
	}
}
