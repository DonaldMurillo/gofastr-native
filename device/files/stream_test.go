package files

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestStreamPickValidate(t *testing.T) {
	for _, test := range []struct {
		pick StreamPick
		ok   bool
	}{
		{StreamPick{Title: "Import", MaxBytes: 1}, true},
		{StreamPick{Title: "Import", Extensions: []string{".bin"}, MaxBytes: 64 << 30}, true},
		{StreamPick{Title: "Import"}, false},
		{StreamPick{Title: "Import", MaxBytes: -1}, false},
		{StreamPick{MaxBytes: 1}, false},
		{StreamPick{Title: "Import", Extensions: []string{"bin"}, MaxBytes: 1}, false},
	} {
		if err := test.pick.Validate(); (err == nil) != test.ok {
			t.Errorf("%+v: %v", test.pick, err)
		}
	}
}

func TestStreamPickAcceptsOnlyPlainMetadata(t *testing.T) {
	pick := StreamPick{Title: "Import", Extensions: []string{".txt"}, MaxBytes: 1}
	for _, test := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"notes.TXT", "text/plain", true},
		{"notes.txt", "text/plain; charset=utf-8", true},
		{"notes.bin", "text/plain", false},
		{"../notes.txt", "text/plain", false},
		{"dir/notes.txt", "text/plain", false},
		{"notes\n.txt", "text/plain", false},
		{"..", "text/plain", false},
		{strings.Repeat("a", 201) + ".txt", "text/plain", false},
		{"notes.txt", "plain", false},
		{"notes.txt", "", false},
	} {
		if err := pick.Accept(test.name, test.mediaType); (err == nil) != test.ok {
			t.Errorf("Accept(%q, %q): %v", test.name, test.mediaType, err)
		}
	}
	if err := (StreamPick{Title: "Import", MaxBytes: 1}).Accept("any.bin", "application/octet-stream"); err != nil {
		t.Errorf("no extension filter: %v", err)
	}
}

func TestStreamExportValidate(t *testing.T) {
	open := func(context.Context) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("")), nil }
	for _, test := range []struct {
		export StreamExport
		ok     bool
	}{
		{StreamExport{Name: "out.bin", MediaType: "application/octet-stream", Open: open}, true},
		{StreamExport{Name: "out.bin", MediaType: "application/octet-stream"}, false},
		{StreamExport{Name: "../out.bin", MediaType: "application/octet-stream", Open: open}, false},
		{StreamExport{Name: "out.bin", MediaType: "bad", Open: open}, false},
	} {
		if err := test.export.Validate(); (err == nil) != test.ok {
			t.Errorf("%s %q: %v", test.export.Name, test.export.MediaType, err)
		}
	}
}
