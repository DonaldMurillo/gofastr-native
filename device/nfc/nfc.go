// Package nfc defines a bounded foreground NFC NDEF tag reading contract.
package nfc

import (
	"errors"
	"mime"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	// ReadNDEF is the separately discoverable read-only NDEF operation under nfc/v1.
	ReadNDEF = "read-ndef"

	DefaultTimeoutMillis  = 10000
	MaxTimeoutMillis      = 30000
	DefaultMaxRecords     = 16
	MaxRecordsLimit       = 16
	DefaultMaxRecordBytes = 4096
	MaxRecordBytesLimit   = 4096
	MaxTotalPayloadBytes  = 16 << 10 // 16 KiB combined cap across all records
	MaxTypeBytes          = 256
	MaxLanguageBytes      = 63
)

// RecordKind classifies a decoded NDEF record.
type RecordKind string

const (
	RecordText     RecordKind = "text"
	RecordURI      RecordKind = "uri"
	RecordMIME     RecordKind = "mime"
	RecordExternal RecordKind = "external"
	RecordUnknown  RecordKind = "unknown"
)

var (
	tagID        = regexp.MustCompile(`^nfc-[0-9a-f]{32}$`)
	languageCode = regexp.MustCompile(`^[A-Za-z0-9-]{1,63}$`)
)

// Request starts one explicit foreground NFC NDEF read.
// Zero TimeoutMillis, MaxRecords, or MaxRecordBytes selects the package default.
type Request struct {
	Operation      string `json:"operation"`
	TimeoutMillis  int    `json:"timeoutMillis,omitempty"`
	MaxRecords     int    `json:"maxRecords,omitempty"`
	MaxRecordBytes int    `json:"maxRecordBytes,omitempty"`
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

// Record is one bounded decoded NDEF record.
type Record struct {
	Kind     RecordKind `json:"kind"`
	Text     string     `json:"text,omitempty"`
	Language string     `json:"language,omitempty"`
	URI      string     `json:"uri,omitempty"`
	MIMEType string     `json:"mimeType,omitempty"`
	External string     `json:"external,omitempty"`
	Payload  []byte     `json:"payload,omitempty"`
}

// Result holds the opaque per-process tag token and bounded decoded NDEF records.
// TagID is opaque and local to the current app process; raw hardware UIDs are never accepted.
type Result struct {
	TagID   string   `json:"tagId,omitempty"`
	Records []Record `json:"records"`
}

// Validate checks the request operation and explicit bounds.
func (r Request) Validate() error {
	if r.Operation != ReadNDEF {
		return errors.New("nfc: unknown operation")
	}
	if r.TimeoutMillis < 0 || r.TimeoutMillis > MaxTimeoutMillis {
		return errors.New("nfc: timeoutMillis must be between 0 and 30000")
	}
	if r.MaxRecords < 0 || r.MaxRecords > MaxRecordsLimit {
		return errors.New("nfc: maxRecords must be between 0 and 16")
	}
	if r.MaxRecordBytes < 0 || r.MaxRecordBytes > MaxRecordBytesLimit {
		return errors.New("nfc: maxRecordBytes must be between 0 and 4096")
	}
	return nil
}

// Validate checks a result against the package maximum bounds and field rules.
func (res Result) Validate() error {
	return validateResult(res, MaxRecordsLimit, MaxRecordBytesLimit)
}

// Accept checks a completed result against the request's bounds and record rules.
func (r Request) Accept(result Result) error {
	if err := r.Validate(); err != nil {
		return err
	}
	return validateResult(result, r.EffectiveMaxRecords(), r.EffectiveMaxRecordBytes())
}

func validateResult(result Result, maxRecords, maxRecordBytes int) error {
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
