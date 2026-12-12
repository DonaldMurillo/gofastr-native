package files

import (
	"strings"
	"testing"
)

func TestBookmarkIDValidation(t *testing.T) {
	for _, tc := range []struct {
		id string
		ok bool
	}{
		{"bm-0123456789abcdef0123456789abcdef", true},
		{"a", true},
		{"doc_1.2-3", true},
		{strings.Repeat("a", 64), true},
		{"", false},
		{strings.Repeat("a", 65), false},
		{"-leading-dash", false},
		{".leading-dot", false},
		{"_leading-underscore", false},
		{"UPPERCASE", false},
		{"content://com.android.providers.downloads.documents/document/1", false},
		{"/data/user/0/app/files/secret.pdf", false},
		{`C:\Windows\Temp\file.txt`, false},
		{"bm-123/456", false},
		{"bm-123\n456", false},
		{"bm-123 456", false},
	} {
		if err := ValidateBookmarkID(tc.id); (err == nil) != tc.ok {
			t.Errorf("ValidateBookmarkID(%q) = %v, want ok=%t", tc.id, err, tc.ok)
		}
	}
}

func TestBookmarkValidate(t *testing.T) {
	valid := Bookmark{
		ID:        "bm-0123456789abcdef0123456789abcdef",
		Name:      "report.pdf",
		MediaType: "application/pdf",
		Size:      4096,
		Status:    BookmarkActive,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid bookmark rejected: %v", err)
	}
	for name, mutate := range map[string]func(*Bookmark){
		"empty status allowed": func(b *Bookmark) { b.Status = "" },
		"revoked status":       func(b *Bookmark) { b.Status = BookmarkRevoked },
		"expired status":       func(b *Bookmark) { b.Status = BookmarkExpired },
		"zero size":            func(b *Bookmark) { b.Size = 0 },
	} {
		b := valid
		mutate(&b)
		if err := b.Validate(); err != nil {
			t.Errorf("%s rejected: %v", name, err)
		}
	}
	for name, mutate := range map[string]func(*Bookmark){
		"raw uri id":      func(b *Bookmark) { b.ID = "content://provider/doc/1" },
		"empty name":      func(b *Bookmark) { b.Name = "" },
		"path traversal":  func(b *Bookmark) { b.Name = "../secret.pdf" },
		"slash in name":   func(b *Bookmark) { b.Name = "dir/report.pdf" },
		"backslash name":  func(b *Bookmark) { b.Name = `dir\report.pdf` },
		"control in name": func(b *Bookmark) { b.Name = "report\x00.pdf" },
		"bad media type":  func(b *Bookmark) { b.MediaType = "invalid" },
		"negative size":   func(b *Bookmark) { b.Size = -1 },
		"unknown status":  func(b *Bookmark) { b.Status = "pending" },
	} {
		b := valid
		mutate(&b)
		if err := b.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestPickBookmarkValidateAndAccept(t *testing.T) {
	pick := PickBookmark{Title: "Pin document", Extensions: []string{".pdf", ".txt"}, MaxBytes: 1024}
	if err := pick.Validate(); err != nil {
		t.Fatalf("valid PickBookmark rejected: %v", err)
	}
	for name, bad := range map[string]PickBookmark{
		"missing title":       {MaxBytes: 1024},
		"zero max bytes":      {Title: "Pin"},
		"negative max bytes":  {Title: "Pin", MaxBytes: -5},
		"extension no dot":    {Title: "Pin", Extensions: []string{"pdf"}, MaxBytes: 1024},
		"too many extensions": {Title: "Pin", Extensions: make([]string, 17), MaxBytes: 1024},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	good := Bookmark{ID: "bm-0123456789abcdef0123456789abcdef", Name: "notes.PDF", MediaType: "application/pdf", Size: 1024, Status: BookmarkActive}
	if err := pick.Accept(good); err != nil {
		t.Fatalf("valid bookmark rejected: %v", err)
	}
	if err := pick.Accept(Bookmark{ID: good.ID, Name: "notes.txt", MediaType: "text/plain", Size: 0}); err != nil {
		t.Fatalf("empty-status bookmark rejected: %v", err)
	}
	for name, bad := range map[string]Bookmark{
		"wrong extension": {ID: good.ID, Name: "notes.bin", MediaType: "application/octet-stream", Size: 10, Status: BookmarkActive},
		"oversized":       {ID: good.ID, Name: "notes.pdf", MediaType: "application/pdf", Size: 1025, Status: BookmarkActive},
		"revoked status":  {ID: good.ID, Name: "notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkRevoked},
		"expired status":  {ID: good.ID, Name: "notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkExpired},
		"bad name":        {ID: good.ID, Name: "../notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkActive},
		"bad id":          {ID: "content://doc/1", Name: "notes.pdf", MediaType: "application/pdf", Size: 10, Status: BookmarkActive},
	} {
		if err := pick.Accept(bad); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestReopenForgetAndListBookmarksValidate(t *testing.T) {
	reopen := ReopenBookmark{BookmarkID: "bm-0123456789abcdef0123456789abcdef", MaxBytes: 2048}
	if err := reopen.Validate(); err != nil {
		t.Fatalf("valid ReopenBookmark rejected: %v", err)
	}
	if err := reopen.Accept("report.pdf", "application/pdf"); err != nil {
		t.Fatalf("valid reopen metadata rejected: %v", err)
	}
	if err := reopen.Accept("../report.pdf", "application/pdf"); err == nil {
		t.Fatal("reopen accepted unsafe path")
	}
	if err := reopen.Accept("report.pdf", "not-a-mime"); err == nil {
		t.Fatal("reopen accepted invalid media type")
	}
	for name, bad := range map[string]ReopenBookmark{
		"empty id":      {MaxBytes: 10},
		"uri id":        {BookmarkID: "content://a/b", MaxBytes: 10},
		"zero limit":    {BookmarkID: reopen.BookmarkID},
		"negative size": {BookmarkID: reopen.BookmarkID, MaxBytes: -1},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if err := (ForgetBookmark{BookmarkID: reopen.BookmarkID}).Validate(); err != nil {
		t.Fatalf("valid ForgetBookmark rejected: %v", err)
	}
	if err := (ForgetBookmark{BookmarkID: "content://a/b"}).Validate(); err == nil {
		t.Fatal("ForgetBookmark accepted raw URI")
	}
	if err := (ListBookmarks{}).Validate(); err != nil {
		t.Fatalf("ListBookmarks rejected: %v", err)
	}
	if MaxBookmarks != 32 {
		t.Fatalf("MaxBookmarks = %d, want 32", MaxBookmarks)
	}
}
