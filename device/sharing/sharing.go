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
	// ClipboardReadImage is the operation advertised for an explicit PNG read.
	ClipboardReadImage = "read-image"
	// ClipboardWriteImage is the operation advertised for an explicit PNG write.
	ClipboardWriteImage = "write-image"
	// ShareText is the operation advertised for sharing text with an optional title.
	ShareText = "text"
	// ShareFiles is the operation advertised for sharing bounded documents.
	ShareFiles = "files"
)

// Request contains transfer values, never arbitrary OS paths or remote URLs.
type Request struct {
	Title string           `json:"title,omitempty"`
	Text  string           `json:"text,omitempty"`
	Files []files.Document `json:"files,omitempty"`
}

// Clipboard must be admitted by an explicit user action. An omitted operation
// is a legacy text write. Reads carry no content.
type Clipboard struct {
	Operation string          `json:"operation,omitempty"`
	Text      string          `json:"text"`
	Image     *ClipboardImage `json:"image,omitempty"`
}

// ClipboardResult carries one completed read. Empty text is a valid text result.
type ClipboardResult struct {
	Text  string          `json:"text"`
	Image *ClipboardImage `json:"image,omitempty"`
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

// Validate checks the operation and its content. An empty text write clears the clipboard.
func (clipboard Clipboard) Validate() error {
	switch clipboard.Operation {
	case "", ClipboardWrite:
		if clipboard.Image != nil {
			return errors.New("sharing: a clipboard text write cannot include an image")
		}
		return (ClipboardResult{Text: clipboard.Text}).Validate()
	case ClipboardRead, ClipboardReadImage:
		if clipboard.Text != "" || clipboard.Image != nil {
			return errors.New("sharing: a clipboard read cannot include content")
		}
		return nil
	case ClipboardWriteImage:
		if clipboard.Text != "" || clipboard.Image == nil {
			return errors.New("sharing: a clipboard image write requires one image")
		}
		return clipboard.Image.Validate()
	default:
		return errors.New("sharing: unknown clipboard operation")
	}
}

// IsRead reports whether a completed operation must return clipboard content.
func (clipboard Clipboard) IsRead() bool {
	return clipboard.Operation == ClipboardRead || clipboard.Operation == ClipboardReadImage
}

// Accept checks that a completed read returned content of the requested type.
func (clipboard Clipboard) Accept(result ClipboardResult) error {
	if !clipboard.IsRead() || (clipboard.Operation == ClipboardReadImage) != (result.Image != nil) {
		return errors.New("sharing: the clipboard result must match the requested content type")
	}
	return result.Validate()
}

// Validate checks the image or requires valid UTF-8 text without NUL bytes
// and with at most 64 KiB.
func (result ClipboardResult) Validate() error {
	if result.Image != nil {
		if result.Text != "" {
			return errors.New("sharing: a clipboard result cannot contain both text and an image")
		}
		return result.Image.Validate()
	}
	if !uitext.NoNUL(result.Text, MaxTextBytes) {
		return errors.New("sharing: clipboard text must be valid UTF-8 without NUL bytes and at most 64 KiB")
	}
	return nil
}

// MarshalJSON keeps empty text explicit and writes only the image for image results.
func (result ClipboardResult) MarshalJSON() ([]byte, error) {
	if result.Image != nil {
		return jsonv2.Marshal(struct {
			Image *ClipboardImage `json:"image"`
		}{result.Image})
	}
	return jsonv2.Marshal(struct {
		Text string `json:"text"`
	}{result.Text})
}

// UnmarshalJSON requires one content field and rejects malformed Unicode before
// the legacy JSON decoder can replace it with U+FFFD.
func (result *ClipboardResult) UnmarshalJSON(data []byte) error {
	var wire struct {
		Text  *string         `json:"text"`
		Image *ClipboardImage `json:"image"`
	}
	if err := jsonv2.Unmarshal(data, &wire, jsonv2.RejectUnknownMembers(true)); err != nil || (wire.Text == nil) == (wire.Image == nil) {
		return errors.New("sharing: a clipboard result requires either UTF-8 text or one image")
	}
	*result = ClipboardResult{Image: wire.Image}
	if wire.Text != nil {
		result.Text = *wire.Text
	}
	return nil
}
