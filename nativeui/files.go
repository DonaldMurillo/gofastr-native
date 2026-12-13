package nativeui

import (
	"context"
	"errors"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/photos"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

// FileStreamOperation is the files/v1 operation for single-file streams.
const FileStreamOperation = "stream"

// FileMultiImportOperation is the files/v1 operation for importing multiple files.
const FileMultiImportOperation = "multi-import"

// FileDocumentScanOperation is the files/v1 operation for camera scans to PDF.
const FileDocumentScanOperation = "scan-document"

// FileDropOperation is the files/v1 operation for dropping one file onto a pane.
const FileDropOperation = "drop"

// FileBookmarkOperation is the files/v1 operation for persistent document bookmarks.
const FileBookmarkOperation = "bookmarks"

// FileFolderImportOperation is the files/v1 operation for importing bounded files from a folder.
const FileFolderImportOperation = "folder-import"

// FileRequest asks a compiled renderer to run one file operation.
type FileRequest struct {
	ID             string                   `json:"id"`
	Pick           *files.Pick              `json:"pick,omitempty"`
	Photo          *photos.Request          `json:"photo,omitempty"`
	MediaPick      *photos.MediaPickRequest `json:"mediaPick,omitempty"`
	Extension      *extension.FileOperation `json:"extension,omitempty"`
	Export         *files.Document          `json:"export,omitempty"`
	StreamPick     *files.StreamPick        `json:"streamPick,omitempty"`
	MultiPick      *files.MultiPick         `json:"multiPick,omitempty"`
	FolderPick     *files.FolderPick        `json:"folderPick,omitempty"`
	DocumentScan   *files.DocumentScan      `json:"documentScan,omitempty"`
	StreamExport   *files.StreamExport      `json:"streamExport,omitempty"`
	PickBookmark   *files.PickBookmark      `json:"pickBookmark,omitempty"`
	ReopenBookmark *files.ReopenBookmark    `json:"reopenBookmark,omitempty"`
	ForgetBookmark *files.ForgetBookmark    `json:"forgetBookmark,omitempty"`
	ListBookmarks  *files.ListBookmarks     `json:"listBookmarks,omitempty"`
	Commit         bool                     `json:"commit,omitempty"`
}

// FileResult reports an observed picker/export outcome, never an OS path.
type FileResult struct {
	Status EffectStatus    `json:"status"`
	File   *files.Document `json:"file,omitempty"`
	// Bookmark holds opaque document metadata returned by PickBookmark or ReopenBookmark.
	Bookmark *files.Bookmark `json:"bookmark,omitempty"`
	// Bookmarks holds stored opaque document bookmarks returned by ListBookmarks.
	Bookmarks []files.Bookmark `json:"bookmarks,omitempty"`
	// GrantStatus reports the observed persisted grant state for a bookmark operation.
	GrantStatus files.BookmarkStatus `json:"grantStatus,omitempty"`
	// Media holds a completed MediaPick in picker selection order, with each
	// item's private streamed Handle attached in Go before continuation dispatch.
	// After successful settlement the app owns each handle and must close it.
	// The runtime revokes the set on failure or owner loss before settlement.
	Media *photos.MediaPickResult `json:"media,omitempty"`
	// Handle is populated in Go after a successful stream import or document scan. A
	// continuation that returns success owns it and must call Close.
	Handle *files.Handle `json:"-"`
	// Handles holds a completed MultiPick in picker result order, or a
	// completed FolderPick sorted by relative POSIX name. After successful
	// settlement the app owns each handle and must close it.
	// The runtime revokes the set on failure or owner loss before settlement.
	Handles []*files.Handle `json:"-"`
}

// FileRespond handles a completed file/photo pick. Cancellation never invokes it.
type FileRespond func(context.Context, Request, FileResult) (Result, error)

func validateFiles(request FileRequest, continuations map[string]FileRespond, extensions *extension.Registry) error {
	operations := 0
	for _, present := range []bool{
		request.Pick != nil, request.Photo != nil, request.MediaPick != nil, request.Export != nil, request.Extension != nil,
		request.StreamPick != nil, request.MultiPick != nil, request.FolderPick != nil, request.DocumentScan != nil, request.StreamExport != nil,
		request.PickBookmark != nil, request.ReopenBookmark != nil, request.ForgetBookmark != nil, request.ListBookmarks != nil,
	} {
		if present {
			operations++
		}
	}
	if request.ID == "" || len(request.ID) > 128 || operations != 1 {
		return errors.New("nativeui: exactly one file operation is required")
	}
	if request.acquires() {
		if continuations[request.ID] == nil {
			return errors.New("nativeui: file continuation is not registered")
		}
		if request.Photo != nil {
			return request.Photo.Validate()
		}
		if request.MediaPick != nil {
			if request.Commit {
				return errors.New("nativeui: media pick cannot commit editor state")
			}
			return request.MediaPick.Validate()
		}
		if request.Extension != nil {
			_, err := extensions.Validate(*request.Extension)
			return err
		}
		if request.StreamPick != nil {
			return request.StreamPick.Validate()
		}
		if request.MultiPick != nil {
			return request.MultiPick.Validate()
		}
		if request.PickBookmark != nil {
			return request.PickBookmark.Validate()
		}
		if request.ReopenBookmark != nil {
			return request.ReopenBookmark.Validate()
		}
		if request.ForgetBookmark != nil {
			return request.ForgetBookmark.Validate()
		}
		if request.ListBookmarks != nil {
			return request.ListBookmarks.Validate()
		}
		if request.FolderPick != nil {
			return request.FolderPick.Validate()
		}
		if request.DocumentScan != nil {
			return request.DocumentScan.Validate()
		}
		return request.Pick.Validate()
	}
	if request.StreamExport != nil {
		return request.StreamExport.Validate()
	}
	return request.Export.Validate()
}

func (request FileRequest) isBookmark() bool {
	return request.PickBookmark != nil || request.ReopenBookmark != nil || request.ForgetBookmark != nil || request.ListBookmarks != nil
}

func (request FileRequest) acquires() bool {
	return request.Pick != nil || request.Photo != nil || request.Extension != nil || request.singleStreamImport() || request.multiStreamImport() || request.isBookmark()
}

func (request FileRequest) singleStreamImport() bool {
	return request.StreamPick != nil || request.DocumentScan != nil
}

func (request FileRequest) multiStreamImport() bool {
	return request.MultiPick != nil || request.FolderPick != nil || request.MediaPick != nil
}

func (request FileRequest) capability() Capability {
	if request.Photo != nil {
		if request.Photo.Source == photos.Camera {
			return CapabilityCamera
		}
		return CapabilityPhotos
	}
	if request.MediaPick != nil {
		return CapabilityPhotos
	}
	return CapabilityFiles
}
