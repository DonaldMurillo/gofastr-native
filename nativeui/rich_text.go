package nativeui

import (
	"errors"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// RichText is read-only screen content. It takes the place of Screen.Text,
// List, Form or FilePreview. A screen may contain up to 64 spans and 8 KiB of
// text. Span text is literal UTF-8, with LF for line breaks.
type RichText []TextSpan

// TextSpan is a run of literal text with optional bold emphasis.
type TextSpan struct {
	Text string `json:"text"`
	Bold bool   `json:"bold,omitempty"`
}

// PlainText returns the spans' text in order, without adding any separators.
func (rich RichText) PlainText() string {
	var text strings.Builder
	for _, span := range rich {
		text.WriteString(span.Text)
	}
	return text.String()
}

func (rich RichText) validate() error {
	if len(rich) == 0 || len(rich) > 64 {
		return errors.New("nativeui: rich text requires 1 to 64 spans")
	}
	remaining := 8 << 10
	for _, span := range rich {
		if span.Text == "" || !uitext.Multiline(span.Text, remaining) || strings.ContainsRune(span.Text, '\t') {
			return errors.New("nativeui: rich text spans require nonempty UTF-8 text with LF line breaks and at most 8 KiB in total")
		}
		remaining -= len(span.Text)
	}
	if strings.TrimSpace(rich.PlainText()) == "" {
		return errors.New("nativeui: rich text requires nonblank text")
	}
	return nil
}
