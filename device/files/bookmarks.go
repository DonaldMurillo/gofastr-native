package files

import (
	"errors"
	"regexp"
)

// MaxBookmarks caps the number of persistent document bookmarks a host stores.
const MaxBookmarks = 32

var bookmarkIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// BookmarkStatus reports whether a persistent document grant is still usable.
type BookmarkStatus string

const (
	// BookmarkActive reports an intact persisted read grant.
	BookmarkActive BookmarkStatus = "active"
	// BookmarkRevoked reports that the OS or user revoked the persisted grant.
	BookmarkRevoked BookmarkStatus = "revoked"
	// BookmarkExpired reports that the bookmark or its backing document is no longer available.
	BookmarkExpired BookmarkStatus = "expired"
)

// ValidateBookmarkID checks an opaque bookmark identifier. Raw URIs and paths are rejected.
func ValidateBookmarkID(id string) error {
	if !bookmarkIDPattern.MatchString(id) {
		return errors.New("files: invalid bookmark identifier")
	}
	return nil
}

// ValidateBookmarkStatus checks an optional bookmark grant status value.
func ValidateBookmarkStatus(status BookmarkStatus) error {
	switch status {
	case "", BookmarkActive, BookmarkRevoked, BookmarkExpired:
		return nil
	default:
		return errors.New("files: invalid bookmark grant status")
	}
}

// Bookmark describes one opaque persistent document bookmark, never an OS path or content URI.
type Bookmark struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	MediaType string         `json:"mediaType"`
	Size      int64          `json:"size"`
	Status    BookmarkStatus `json:"status,omitempty"`
}

// Validate checks opaque identifier, leaf filename, media type, size and status bounds.
func (bookmark Bookmark) Validate() error {
	if err := ValidateBookmarkID(bookmark.ID); err != nil {
		return err
	}
	if err := validateMetadata(bookmark.Name, bookmark.MediaType); err != nil {
		return err
	}
	if bookmark.Size < 0 {
		return errors.New("files: invalid bookmark size")
	}
	return ValidateBookmarkStatus(bookmark.Status)
}

// PickBookmark asks the renderer to pick one document and retain a persistent read grant.
// Extensions include their leading dot. MaxBytes bounds the document size.
type PickBookmark struct {
	Title      string   `json:"title"`
	Extensions []string `json:"extensions,omitempty"`
	MaxBytes   int64    `json:"maxBytes"`
}

// Validate checks picker title, extension filters and positive byte limit.
func (pick PickBookmark) Validate() error {
	if pick.MaxBytes < 1 {
		return errors.New("files: a bookmark byte limit is required")
	}
	return validatePicker(pick.Title, pick.Extensions)
}

// Accept verifies returned bookmark metadata against the request limits and extension policy.
func (pick PickBookmark) Accept(bookmark Bookmark) error {
	if err := bookmark.Validate(); err != nil {
		return err
	}
	if bookmark.Size > pick.MaxBytes {
		return errors.New("files: the bookmarked file is too large")
	}
	if bookmark.Status != "" && bookmark.Status != BookmarkActive {
		return errors.New("files: a picked bookmark must have an active grant")
	}
	return acceptExtension(pick.Extensions, bookmark.Name)
}

// ReopenBookmark streams a fresh bounded snapshot from a previously persisted bookmark.
type ReopenBookmark struct {
	BookmarkID string `json:"bookmarkId"`
	MaxBytes   int64  `json:"maxBytes"`
}

// Validate checks the opaque bookmark identifier and positive snapshot byte limit.
func (reopen ReopenBookmark) Validate() error {
	if err := ValidateBookmarkID(reopen.BookmarkID); err != nil {
		return err
	}
	if reopen.MaxBytes < 1 {
		return errors.New("files: a reopen byte limit is required")
	}
	return nil
}

// Accept verifies streamed file metadata before the host writes bytes into the snapshot.
func (reopen ReopenBookmark) Accept(name, mediaType string) error {
	return validateMetadata(name, mediaType)
}

// ForgetBookmark releases a persisted grant and removes the bookmark from host storage.
type ForgetBookmark struct {
	BookmarkID string `json:"bookmarkId"`
}

// Validate checks the opaque bookmark identifier.
func (forget ForgetBookmark) Validate() error {
	return ValidateBookmarkID(forget.BookmarkID)
}

// ListBookmarks lists stored opaque bookmarks with live persisted-grant status.
type ListBookmarks struct{}

// Validate checks bounded list-bookmarks options.
func (ListBookmarks) Validate() error {
	return nil
}
