// Package sharing describes bounded user-initiated sharing and clipboard operations.
package sharing

import (
	jsonv2 "encoding/json/v2"
	"errors"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

const (
	MaxFiles     = 4
	MaxTextBytes = 64 << 10
	MaxBytes     = files.MaxBytes

	// ClipboardWrite is the operation advertised for an explicit clipboard write.
	ClipboardWrite = "write"
	// ClipboardRead is the operation advertised for an explicit clipboard text read.
	ClipboardRead = "read"
	// ShareText is the operation advertised for sharing text with an optional title.
	ShareText = "text"
)

// Request contains transfer values, never arbitrary OS paths or remote URLs.
type Request struct {
	Title string           `json:"title,omitempty"`
	Text  string           `json:"text,omitempty"`
	Files []files.Document `json:"files,omitempty"`
}

// Clipboard must be admitted by an explicit user action. An omitted operation
// is a legacy write. A read leaves Text empty.
type Clipboard struct {
	Operation string `json:"operation,omitempty"`
	Text      string `json:"text"`
}

// ClipboardResult carries text from a completed read. Empty text is a valid result.
type ClipboardResult struct {
	Text string `json:"text"`
}

// Validate checks text and combined decoded document bytes.
func (request Request) Validate() error {
	if !uitext.Plain(request.Title, 200) || !uitext.NoNUL(request.Text, MaxTextBytes) || len(request.Files) > MaxFiles || request.Text == "" && len(request.Files) == 0 {
		return errors.New("sharing: invalid title, text or file count")
	}
	total := 0
	for _, document := range request.Files {
		if err := document.Validate(); err != nil {
			return err
		}
		total += len(document.Data)
	}
	if total > MaxBytes {
		return errors.New("sharing: combined documents must be 1 MiB or smaller")
	}
	return nil
}

// Validate checks the operation and bounds its text. An empty write clears the clipboard.
func (clipboard Clipboard) Validate() error {
	switch clipboard.Operation {
	case "", ClipboardWrite:
		return (ClipboardResult{Text: clipboard.Text}).Validate()
	case ClipboardRead:
		if clipboard.Text != "" {
			return errors.New("sharing: a clipboard read cannot include text")
		}
		return nil
	default:
		return errors.New("sharing: unknown clipboard operation")
	}
}

// Validate requires valid UTF-8 without NUL bytes and at most 64 KiB.
func (result ClipboardResult) Validate() error {
	if !uitext.NoNUL(result.Text, MaxTextBytes) {
		return errors.New("sharing: clipboard text must be valid UTF-8 without NUL bytes and at most 64 KiB")
	}
	return nil
}

// UnmarshalJSON requires a text field and rejects malformed Unicode before
// the legacy JSON decoder can replace it with U+FFFD.
func (result *ClipboardResult) UnmarshalJSON(data []byte) error {
	var wire struct {
		Text *string `json:"text"`
	}
	if err := jsonv2.Unmarshal(data, &wire, jsonv2.RejectUnknownMembers(true)); err != nil || wire.Text == nil {
		return errors.New("sharing: a clipboard result requires UTF-8 text")
	}
	result.Text = *wire.Text
	return nil
}
