// Package sharing describes bounded user-initiated sharing and clipboard operations.
package sharing

import (
	"bytes"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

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
	// ClipboardReadFiles requests bounded documents without exposing OS paths.
	ClipboardReadFiles = "read-files"
	// ClipboardWriteFiles replaces the clipboard with bounded documents.
	ClipboardWriteFiles = "write-files"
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
	Operation string           `json:"operation,omitempty"`
	Text      string           `json:"text"`
	Image     *ClipboardImage  `json:"image,omitempty"`
	Files     []files.Document `json:"files,omitempty"`
}

// ClipboardResult carries one completed read. Empty text is a valid text result.
type ClipboardResult struct {
	Text  string           `json:"text"`
	Image *ClipboardImage  `json:"image,omitempty"`
	Files []files.Document `json:"files,omitempty"`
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
		if clipboard.Image != nil || clipboard.Files != nil {
			return errors.New("sharing: a clipboard text write cannot include an image or files")
		}
		return (ClipboardResult{Text: clipboard.Text}).Validate()
	case ClipboardRead, ClipboardReadImage, ClipboardReadFiles:
		if clipboard.Text != "" || clipboard.Image != nil || clipboard.Files != nil {
			return errors.New("sharing: a clipboard read cannot include content")
		}
		return nil
	case ClipboardWriteImage:
		if clipboard.Text != "" || clipboard.Image == nil || clipboard.Files != nil {
			return errors.New("sharing: a clipboard image write requires one image")
		}
		return clipboard.Image.Validate()
	case ClipboardWriteFiles:
		if clipboard.Text != "" || clipboard.Image != nil {
			return errors.New("sharing: a clipboard file write cannot include text or an image")
		}
		return validateClipboardFiles(clipboard.Files)
	default:
		return errors.New("sharing: unknown clipboard operation")
	}
}

// IsRead reports whether a completed operation must return clipboard content.
func (clipboard Clipboard) IsRead() bool {
	return clipboard.Operation == ClipboardRead || clipboard.Operation == ClipboardReadImage || clipboard.Operation == ClipboardReadFiles
}

// Accept checks that a completed read returned content of the requested type.
func (clipboard Clipboard) Accept(result ClipboardResult) error {
	if !clipboard.IsRead() || (clipboard.Operation == ClipboardReadImage) != (result.Image != nil) ||
		(clipboard.Operation == ClipboardReadFiles) != (result.Files != nil) {
		return errors.New("sharing: the clipboard result must match the requested content type")
	}
	return result.Validate()
}

func validateClipboardFiles(documents []files.Document) error {
	if err := (Request{Files: documents}).Validate(); err != nil {
		return err
	}
	for _, doc := range documents {
		if len(doc.Data) == 0 || !utf8.ValidString(doc.Name) || strings.TrimSpace(doc.Name) == "" ||
			strings.Contains(doc.Name, ":") || !uitext.Plain(doc.MediaType, 128) {
			return errors.New("sharing: clipboard files require plain filenames, media types and nonempty data")
		}
	}
	return nil
}

// Validate checks a single bounded text, image or file result.
func (result ClipboardResult) Validate() error {
	if result.Files != nil {
		if result.Text != "" || result.Image != nil {
			return errors.New("sharing: a clipboard file result cannot include text or an image")
		}
		return validateClipboardFiles(result.Files)
	}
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

// MarshalJSON keeps empty text explicit and omits it for binary results.
func (result ClipboardResult) MarshalJSON() ([]byte, error) {
	if result.Files != nil {
		if result.Text != "" || result.Image != nil {
			return nil, errors.New("sharing: mixed clipboard content")
		}
		return jsonv2.Marshal(struct {
			Files []files.Document `json:"files"`
		}{result.Files})
	}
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
	invalid := errors.New("sharing: a clipboard result requires exactly one content type")
	dec := jsontext.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '{' {
		return invalid
	}
	key, err := dec.ReadToken()
	if err != nil || key.Kind() != '"' {
		return invalid
	}
	field := key.String()
	if dec.PeekKind() == 'n' {
		return invalid
	}
	var value ClipboardResult
	switch field {
	case "text":
		err = jsonv2.UnmarshalDecode(dec, &value.Text)
	case "image":
		err = jsonv2.UnmarshalDecode(dec, &value.Image, jsonv2.RejectUnknownMembers(true))
	case "files":
		// Bound the number of documents while decoding, before allocating
		// a slice for an untrusted array of arbitrary length.
		if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '[' {
			return invalid
		}
		for dec.PeekKind() != ']' {
			var doc files.Document
			if len(value.Files) == MaxFiles || jsonv2.UnmarshalDecode(dec, &doc, jsonv2.RejectUnknownMembers(true)) != nil {
				return invalid
			}
			value.Files = append(value.Files, doc)
		}
		if len(value.Files) == 0 {
			return invalid
		}
		_, err = dec.ReadToken()
	default:
		return invalid
	}
	if err != nil {
		return invalid
	}
	if tok, err := dec.ReadToken(); err != nil || tok.Kind() != '}' {
		return invalid
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return invalid
	}
	*result = value
	return nil
}
