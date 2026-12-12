package files

import (
	"strings"
	"testing"
)

func TestFolderPickValidate(t *testing.T) {
	valid := FolderPick{
		Title:         "Choose folder",
		Extensions:    []string{".txt", ".md"},
		MaxFiles:      8,
		MaxBytes:      1 << 20,
		MaxTotalBytes: 4 << 20,
	}
	for _, tc := range []struct {
		name string
		pick FolderPick
		ok   bool
	}{
		{"valid flat", valid, true},
		{"valid recursive", FolderPick{Title: "Choose folder", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1, Recursive: true}, true},
		{"valid max bounds", FolderPick{Title: strings.Repeat("a", 200), MaxFiles: MaxFolderFiles, MaxBytes: MaxFolderFileBytes, MaxTotalBytes: MaxFolderTotalBytes}, true},
		{"empty title", FolderPick{Title: "", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"whitespace title", FolderPick{Title: "   ", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"control char in title", FolderPick{Title: "Choose\nfolder", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"invalid utf8 title", FolderPick{Title: "Choose \xff", MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"title too long", FolderPick{Title: strings.Repeat("a", 201), MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"zero maxFiles", FolderPick{Title: "Choose", MaxFiles: 0, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"negative maxFiles", FolderPick{Title: "Choose", MaxFiles: -1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"maxFiles above limit", FolderPick{Title: "Choose", MaxFiles: MaxFolderFiles + 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"zero maxBytes", FolderPick{Title: "Choose", MaxFiles: 1, MaxBytes: 0, MaxTotalBytes: 1}, false},
		{"negative maxBytes", FolderPick{Title: "Choose", MaxFiles: 1, MaxBytes: -1, MaxTotalBytes: 1}, false},
		{"maxBytes above limit", FolderPick{Title: "Choose", MaxFiles: 1, MaxBytes: MaxFolderFileBytes + 1, MaxTotalBytes: MaxFolderFileBytes + 1}, false},
		{"maxTotalBytes below maxBytes", FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 10, MaxTotalBytes: 9}, false},
		{"maxTotalBytes above limit", FolderPick{Title: "Choose", MaxFiles: 2, MaxBytes: 10, MaxTotalBytes: MaxFolderTotalBytes + 1}, false},
		{"uppercase extension", FolderPick{Title: "Choose", Extensions: []string{".TXT"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"missing dot extension", FolderPick{Title: "Choose", Extensions: []string{"txt"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"too many extensions", FolderPick{Title: "Choose", Extensions: []string{".a", ".b", ".c", ".d", ".e", ".f", ".g", ".h", ".i", ".j", ".k", ".l", ".m", ".n", ".o", ".p", ".q"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
		{"extension with slash", FolderPick{Title: "Choose", Extensions: []string{".a/b"}, MaxFiles: 1, MaxBytes: 1, MaxTotalBytes: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.pick.Validate(); (err == nil) != tc.ok {
				t.Errorf("%+v: Validate() = %v, want ok=%t", tc.pick, err, tc.ok)
			}
		})
	}
}

func TestFolderPickAccept(t *testing.T) {
	flat := FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32}
	for _, tc := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"notes.txt", "text/plain", true},
		{"NOTES.TXT", "text/plain; charset=utf-8", true},
		{"notes.md", "text/plain", false},
		{"sub/notes.txt", "text/plain", false},
		{"../notes.txt", "text/plain", false},
		{"..", "text/plain", false},
		{".", "text/plain", false},
		{"C:notes.txt", "text/plain", false},
		{"notes\n.txt", "text/plain", false},
		{"notes\xff.txt", "text/plain", false},
		{strings.Repeat("a", 197) + ".txt", "text/plain", false},
		{"notes.txt", "invalid", false},
		{"notes.txt", "", false},
	} {
		t.Run("flat/"+tc.name, func(t *testing.T) {
			if err := flat.Accept(tc.name, tc.mediaType); (err == nil) != tc.ok {
				t.Errorf("flat.Accept(%q, %q) = %v, want ok=%t", tc.name, tc.mediaType, err, tc.ok)
			}
		})
	}

	recursive := FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true}
	for _, tc := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"notes.txt", "text/plain", true},
		{"a/notes.TXT", "text/plain", true},
		{"a/b/c/d/notes.txt", "text/plain", true},
		{"a/b/c/d/e/notes.txt", "text/plain", false}, // depth 5 > MaxFolderDepth (4)
		{"/a/notes.txt", "text/plain", false},
		{"a/notes.txt/", "text/plain", false},
		{"a//notes.txt", "text/plain", false},
		{"a/../notes.txt", "text/plain", false},
		{"../notes.txt", "text/plain", false},
		{"./notes.txt", "text/plain", false},
		{"a/./notes.txt", "text/plain", false},
		{"a\\notes.txt", "text/plain", false},
		{"C:/a/notes.txt", "text/plain", false},
		{"a/notes.txt:stream", "text/plain", false},
		{"a/notes.bin", "text/plain", false},
		{"a/notes\x00.txt", "text/plain", false},
		{strings.Repeat("a", 197) + ".txt", "text/plain", false},
		{"a/notes.txt", "bad", false},
	} {
		t.Run("recursive/"+tc.name, func(t *testing.T) {
			if err := recursive.Accept(tc.name, tc.mediaType); (err == nil) != tc.ok {
				t.Errorf("recursive.Accept(%q, %q) = %v, want ok=%t", tc.name, tc.mediaType, err, tc.ok)
			}
		})
	}

	unfiltered := FolderPick{Title: "Import", MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true}
	if err := unfiltered.Accept("sub/data.bin", "application/octet-stream"); err != nil {
		t.Errorf("unfiltered recursive accept failed: %v", err)
	}
}
