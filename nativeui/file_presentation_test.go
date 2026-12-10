package nativeui

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
)

func TestFilePresentationMetadata(t *testing.T) {
	for _, example := range []struct {
		mediaType string
		size      int
		detail    string
		icon      Icon
	}{
		{"text/markdown", 85, "Markdown · 85 B", IconFile},
		{"application/pdf", 4096, "PDF document · 4 KB", IconFile},
		{"image/jpeg", 1 << 20, "Photo · 1.0 MB", IconPhoto},
		{"audio/mp4", 56082, "Audio · 55 KB", IconAudio},
	} {
		attachment := Attachment{ID: "fixture", Name: "Fixture", MediaType: example.mediaType, Size: example.size, Destination: "/files/fixture"}
		encoded, err := json.Marshal(attachment)
		if err != nil {
			t.Fatal(err)
		}
		var metadata map[string]any
		if err := json.Unmarshal(encoded, &metadata); err != nil {
			t.Fatal(err)
		}
		if metadata["detail"] != example.detail || metadata["icon"] != string(example.icon) {
			t.Fatalf("metadata: %s", encoded)
		}
	}
}

func TestFilePreviewBounds(t *testing.T) {
	file := Attachment{ID: "fixture", Name: "Thoughts.md", MediaType: "text/markdown", Size: 16384, Destination: "/files/fixture"}
	if err := validateFilePreview(FilePreview{File: file, Text: strings.Repeat("a", 16384)}); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{strings.Repeat("a", 16385), "invalid\xff", "null\x00text"} {
		if err := validateFilePreview(FilePreview{File: file, Text: text}); err == nil {
			t.Fatalf("accepted invalid preview of %d bytes", len(text))
		}
	}
}

func TestPDFPreviewMatchesDocument(t *testing.T) {
	pdf := files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
	file := Attachment{ID: "sample", Name: pdf.Name, MediaType: pdf.MediaType, Size: len(pdf.Data), Destination: "/files/sample"}
	if err := validateFilePreview(FilePreview{File: file, PDF: &pdf}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*FilePreview)
	}{
		{"different name", func(p *FilePreview) { p.PDF.Name = "elsewhere.pdf" }},
		{"different MIME type", func(p *FilePreview) { p.File.MediaType = "text/plain" }},
		{"non-PDF MIME type", func(p *FilePreview) {
			p.File.MediaType, p.PDF.MediaType = "image/png", "image/png"
		}},
		{"different length", func(p *FilePreview) { p.File.Size++ }},
		{"oversized", func(p *FilePreview) {
			p.PDF.Data = make([]byte, files.MaxBytes+1)
			p.File.Size = len(p.PDF.Data)
		}},
		{"empty", func(p *FilePreview) {
			p.PDF.Data, p.File.Size = nil, 0
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			document := pdf
			preview := FilePreview{File: file, PDF: &document}
			test.change(&preview)
			if err := validateFilePreview(preview); err == nil || err.Error() != "nativeui: invalid PDF preview document" {
				t.Fatalf("got %v, want invalid PDF document", err)
			}
		})
	}
	decoder := json.NewDecoder(strings.NewReader(`{"pdf":{"path":"sample.pdf","url":"https://example.invalid/sample.pdf"}}`))
	decoder.DisallowUnknownFields()
	if decoder.Decode(new(FilePreview)) == nil {
		t.Error("accepted a path or URL as a PDF source")
	}
}
