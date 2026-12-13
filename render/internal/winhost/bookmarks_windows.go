//go:build windows

package winhost

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/internal/privatefile"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

const (
	bookmarkStoreFileName = "document_bookmarks.json"
	maxBookmarkStoreBytes = 256 << 10
)

var (
	bookmarkStoreMu    sync.Mutex
	bookmarkCreateFile = windows.CreateFile

	errCorruptBookmarkStore = errors.New("bookmarks: corrupt store")
	errReparsePoint         = errors.New("bookmarks: reparse point refused")
	errNotRegularFile       = errors.New("bookmarks: non-regular file refused")
)

type bookmarkStoreFile struct {
	Version   int              `json:"version,omitempty"`
	Bookmarks []storedBookmark `json:"bookmarks"`
}

type storedBookmark struct {
	ID            string `json:"id"`
	Path          string `json:"path"`
	Name          string `json:"name"`
	MediaType     string `json:"mediaType"`
	Size          int64  `json:"size"`
	VolumeSerial  uint32 `json:"volumeSerial"`
	FileIndexHigh uint32 `json:"fileIndexHigh"`
	FileIndexLow  uint32 `json:"fileIndexLow"`
	HasIdentity   bool   `json:"hasIdentity"`
}

// BookmarksAvailable reports whether this OS implements persistent document bookmarks.
func BookmarksAvailable() bool { return true }

// CanAddBookmark checks whether dataDir's bookmark store is healthy and has capacity
// for another bookmark before presenting the native file picker.
func CanAddBookmark(dataDir string) bool {
	if dataDir == "" {
		return false
	}
	bookmarkStoreMu.Lock()
	defer bookmarkStoreMu.Unlock()
	entries, err := loadBookmarkEntriesLocked(dataDir)
	if err != nil {
		return false
	}
	return len(entries) < files.MaxBookmarks
}

// CreateBookmark validates selectedPath without following reparse points, records
// its canonical path and Windows file identity in app-private storage, and returns
// an opaque bookmark result with no OS paths on the wire.
func CreateBookmark(ctx context.Context, dataDir, selectedPath string, pick files.PickBookmark) nativeui.FileResult {
	if ctx.Err() != nil {
		return nativeui.FileResult{Status: nativeui.EffectCancelled}
	}
	if dataDir == "" || selectedPath == "" || pick.Validate() != nil {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	extPath, err := normalizePickerPath(selectedPath)
	if err != nil {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	name := filepath.Base(extPath[4:])
	if !utf8.ValidString(name) || strings.ContainsRune(name, ':') {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	h, info, finalPath, err := openRegularFileNoFollow(extPath, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	if err != nil {
		if isAccessDenied(err) {
			return nativeui.FileResult{Status: nativeui.EffectDenied, GrantStatus: files.BookmarkRevoked}
		}
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	_ = windows.CloseHandle(h)

	size := fileInfoSize(info)
	if size < 0 || size > pick.MaxBytes {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	mediaType := bookmarkMediaType(name)
	id, err := newBookmarkID()
	if err != nil {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	bookmark := files.Bookmark{
		ID:        id,
		Name:      name,
		MediaType: mediaType,
		Size:      size,
		Status:    files.BookmarkActive,
	}
	if pick.Accept(bookmark) != nil {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}

	bookmarkStoreMu.Lock()
	defer bookmarkStoreMu.Unlock()
	if ctx.Err() != nil {
		return nativeui.FileResult{Status: nativeui.EffectCancelled}
	}
	entries, err := loadBookmarkEntriesLocked(dataDir)
	if err != nil || len(entries) >= files.MaxBookmarks {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	for hasBookmarkID(entries, id) {
		id, err = newBookmarkID()
		if err != nil {
			return nativeui.FileResult{Status: nativeui.EffectFailed}
		}
	}
	bookmark.ID = id
	entries = append(entries, storedBookmark{
		ID:            id,
		Path:          finalPath,
		Name:          bookmark.Name,
		MediaType:     bookmark.MediaType,
		Size:          bookmark.Size,
		VolumeSerial:  info.VolumeSerialNumber,
		FileIndexHigh: info.FileIndexHigh,
		FileIndexLow:  info.FileIndexLow,
		HasIdentity:   true,
	})
	if err := saveBookmarkEntriesLocked(ctx, dataDir, entries); err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return nativeui.FileResult{Status: nativeui.EffectCancelled}
		}
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	return nativeui.FileResult{
		Status:      nativeui.EffectCompleted,
		GrantStatus: files.BookmarkActive,
		Bookmark:    &bookmark,
	}
}

// ListBookmarks returns stored opaque bookmarks with live grant status verified
// without reading file contents.
func ListBookmarks(ctx context.Context, dataDir string) nativeui.FileResult {
	if ctx.Err() != nil {
		return nativeui.FileResult{Status: nativeui.EffectCancelled}
	}
	if dataDir == "" {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	bookmarkStoreMu.Lock()
	entries, err := loadBookmarkEntriesLocked(dataDir)
	bookmarkStoreMu.Unlock()
	if err != nil {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	out := make([]files.Bookmark, 0, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nativeui.FileResult{Status: nativeui.EffectCancelled}
		}
		status, size := probeBookmarkStatus(entry)
		out = append(out, files.Bookmark{
			ID:        entry.ID,
			Name:      entry.Name,
			MediaType: entry.MediaType,
			Size:      size,
			Status:    status,
		})
	}
	return nativeui.FileResult{
		Status:    nativeui.EffectCompleted,
		Bookmarks: out,
	}
}

// ReopenBookmark verifies the stored bookmark and backing file identity without
// following reparse points, then streams a bounded snapshot through filebridge.
// On failure, it aborts any staged snapshot without cancelling the transfer
// context so callers can distinguish cancellation from denied/expired outcomes.
func ReopenBookmark(ctx context.Context, id, dataDir, scratchDir string, reopen files.ReopenBookmark) nativeui.FileResult {
	if ctx.Err() != nil || filebridge.Check(id) != nil {
		filebridge.AbortImport(id)
		return nativeui.FileResult{Status: nativeui.EffectCancelled}
	}
	if dataDir == "" || scratchDir == "" || reopen.Validate() != nil {
		filebridge.AbortImport(id)
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}

	bookmarkStoreMu.Lock()
	entries, err := loadBookmarkEntriesLocked(dataDir)
	bookmarkStoreMu.Unlock()
	if err != nil {
		filebridge.AbortImport(id)
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	idx := slices.IndexFunc(entries, func(e storedBookmark) bool { return e.ID == reopen.BookmarkID })
	if idx < 0 {
		filebridge.AbortImport(id)
		return nativeui.FileResult{Status: nativeui.EffectFailed, GrantStatus: files.BookmarkExpired}
	}
	entry := entries[idx]

	// Exclude concurrent writers and renames during copy while allowing concurrent readers.
	h, info, finalPath, err := openRegularFileNoFollow(entry.Path, windows.GENERIC_READ, windows.FILE_SHARE_READ)
	if err != nil {
		filebridge.AbortImport(id)
		if isAccessDenied(err) {
			removeBookmarkQuietly(dataDir, entry.ID)
			return nativeui.FileResult{Status: nativeui.EffectDenied, GrantStatus: files.BookmarkRevoked}
		}
		if isExpiredReason(err) {
			removeBookmarkQuietly(dataDir, entry.ID)
			return nativeui.FileResult{Status: nativeui.EffectFailed, GrantStatus: files.BookmarkExpired}
		}
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	if !matchesBookmarkIdentity(entry, info, finalPath) {
		_ = windows.CloseHandle(h)
		removeBookmarkQuietly(dataDir, entry.ID)
		filebridge.AbortImport(id)
		return nativeui.FileResult{Status: nativeui.EffectFailed, GrantStatus: files.BookmarkExpired}
	}

	size := fileInfoSize(info)
	if size < 0 || size > reopen.MaxBytes || reopen.Accept(entry.Name, entry.MediaType) != nil {
		_ = windows.CloseHandle(h)
		filebridge.AbortImport(id)
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}

	// Pass only the validated leaf name to os.NewFile; never carry the raw path.
	input := os.NewFile(uintptr(h), entry.Name)
	closed := false
	defer func() {
		if !closed {
			_ = input.Close()
		}
	}()

	if ctx.Err() != nil || filebridge.Check(id) != nil {
		filebridge.AbortImport(id)
		return nativeui.FileResult{Status: nativeui.EffectCancelled}
	}
	if err := filebridge.BeginImport(id, scratchDir, entry.Name, entry.MediaType); err != nil {
		filebridge.AbortImport(id)
		if ctx.Err() != nil || filebridge.Check(id) != nil {
			return nativeui.FileResult{Status: nativeui.EffectCancelled}
		}
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}

	buf := make([]byte, filebridge.ChunkSize)
	var total int64
	for {
		if ctx.Err() != nil || filebridge.Check(id) != nil {
			filebridge.AbortImport(id)
			return nativeui.FileResult{Status: nativeui.EffectCancelled}
		}
		n, readErr := input.Read(buf)
		if n > 0 {
			if int64(n) > reopen.MaxBytes-total || int64(n) > size-total {
				filebridge.AbortImport(id)
				return nativeui.FileResult{Status: nativeui.EffectFailed}
			}
			if err := filebridge.WriteImport(id, buf[:n]); err != nil {
				filebridge.AbortImport(id)
				if ctx.Err() != nil || filebridge.Check(id) != nil {
					return nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				return nativeui.FileResult{Status: nativeui.EffectFailed}
			}
			total += int64(n)
		}
		if readErr == io.EOF {
			if total != size {
				filebridge.AbortImport(id)
				return nativeui.FileResult{Status: nativeui.EffectFailed}
			}
			closed = true
			if err := input.Close(); err != nil {
				filebridge.AbortImport(id)
				return nativeui.FileResult{Status: nativeui.EffectFailed}
			}
			if ctx.Err() != nil || filebridge.Check(id) != nil {
				filebridge.AbortImport(id)
				return nativeui.FileResult{Status: nativeui.EffectCancelled}
			}
			if err := filebridge.FinishImport(id); err != nil {
				filebridge.AbortImport(id)
				if ctx.Err() != nil || filebridge.Check(id) != nil {
					return nativeui.FileResult{Status: nativeui.EffectCancelled}
				}
				return nativeui.FileResult{Status: nativeui.EffectFailed}
			}
			break
		}
		if readErr != nil {
			filebridge.AbortImport(id)
			if ctx.Err() != nil || filebridge.Check(id) != nil {
				return nativeui.FileResult{Status: nativeui.EffectCancelled}
			}
			return nativeui.FileResult{Status: nativeui.EffectFailed}
		}
	}

	if total != entry.Size {
		updateBookmarkSizeQuietly(dataDir, entry.ID, total)
	}
	bookmark := files.Bookmark{
		ID:        entry.ID,
		Name:      entry.Name,
		MediaType: entry.MediaType,
		Size:      total,
		Status:    files.BookmarkActive,
	}
	return nativeui.FileResult{
		Status:      nativeui.EffectCompleted,
		GrantStatus: files.BookmarkActive,
		Bookmark:    &bookmark,
	}
}

// ForgetBookmark removes a stored bookmark atomically and reports revoked status.
func ForgetBookmark(ctx context.Context, dataDir string, forget files.ForgetBookmark) nativeui.FileResult {
	if ctx.Err() != nil {
		return nativeui.FileResult{Status: nativeui.EffectCancelled}
	}
	if dataDir == "" || forget.Validate() != nil {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	bookmarkStoreMu.Lock()
	defer bookmarkStoreMu.Unlock()
	entries, err := loadBookmarkEntriesLocked(dataDir)
	if err != nil {
		return nativeui.FileResult{Status: nativeui.EffectFailed}
	}
	idx := slices.IndexFunc(entries, func(e storedBookmark) bool { return e.ID == forget.BookmarkID })
	if idx >= 0 {
		entries = slices.Delete(entries, idx, idx+1)
		if err := saveBookmarkEntriesLocked(ctx, dataDir, entries); err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return nativeui.FileResult{Status: nativeui.EffectCancelled}
			}
			return nativeui.FileResult{Status: nativeui.EffectFailed}
		}
	}
	return nativeui.FileResult{
		Status:      nativeui.EffectCompleted,
		GrantStatus: files.BookmarkRevoked,
	}
}

func probeBookmarkStatus(entry storedBookmark) (files.BookmarkStatus, int64) {
	h, info, finalPath, err := openRegularFileNoFollow(
		entry.Path,
		windows.FILE_READ_DATA|windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
	)
	if err != nil {
		if isAccessDenied(err) {
			return files.BookmarkRevoked, entry.Size
		}
		return files.BookmarkExpired, entry.Size
	}
	_ = windows.CloseHandle(h)
	if !matchesBookmarkIdentity(entry, info, finalPath) {
		return files.BookmarkExpired, entry.Size
	}
	size := fileInfoSize(info)
	if size < 0 {
		size = entry.Size
	}
	return files.BookmarkActive, size
}

func matchesBookmarkIdentity(entry storedBookmark, info windows.ByHandleFileInformation, finalPath string) bool {
	if !entry.HasIdentity {
		return false
	}
	if info.VolumeSerialNumber != entry.VolumeSerial ||
		info.FileIndexHigh != entry.FileIndexHigh ||
		info.FileIndexLow != entry.FileIndexLow {
		return false
	}
	return strings.EqualFold(finalPath, entry.Path)
}

func removeBookmarkQuietly(dataDir, id string) {
	bookmarkStoreMu.Lock()
	defer bookmarkStoreMu.Unlock()
	entries, err := loadBookmarkEntriesLocked(dataDir)
	if err != nil {
		return
	}
	idx := slices.IndexFunc(entries, func(e storedBookmark) bool { return e.ID == id })
	if idx < 0 {
		return
	}
	entries = slices.Delete(entries, idx, idx+1)
	_ = saveBookmarkEntriesLocked(context.Background(), dataDir, entries)
}

func updateBookmarkSizeQuietly(dataDir, id string, size int64) {
	if size < 0 {
		return
	}
	bookmarkStoreMu.Lock()
	defer bookmarkStoreMu.Unlock()
	entries, err := loadBookmarkEntriesLocked(dataDir)
	if err != nil {
		return
	}
	idx := slices.IndexFunc(entries, func(e storedBookmark) bool { return e.ID == id })
	if idx < 0 || entries[idx].Size == size {
		return
	}
	entries[idx].Size = size
	_ = saveBookmarkEntriesLocked(context.Background(), dataDir, entries)
}

func loadBookmarkEntriesLocked(dataDir string) ([]storedBookmark, error) {
	storePath := filepath.Join(dataDir, bookmarkStoreFileName)
	h, _, _, err := openRegularFileNoFollow(storePath, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
	if err != nil {
		if isMissingPath(err) {
			return nil, nil
		}
		return nil, errCorruptBookmarkStore
	}
	f := os.NewFile(uintptr(h), bookmarkStoreFileName)
	raw, readErr := io.ReadAll(io.LimitReader(f, maxBookmarkStoreBytes+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(raw) == 0 || len(raw) > maxBookmarkStoreBytes {
		return nil, errCorruptBookmarkStore
	}
	var doc bookmarkStoreFile
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, errCorruptBookmarkStore
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errCorruptBookmarkStore
	}
	if doc.Version != 0 && doc.Version != 1 {
		return nil, errCorruptBookmarkStore
	}
	if doc.Bookmarks == nil || len(doc.Bookmarks) > files.MaxBookmarks {
		return nil, errCorruptBookmarkStore
	}
	seen := make(map[string]bool, len(doc.Bookmarks))
	entries := make([]storedBookmark, 0, len(doc.Bookmarks))
	for _, entry := range doc.Bookmarks {
		if err := validateStoredBookmark(entry); err != nil || seen[entry.ID] {
			return nil, errCorruptBookmarkStore
		}
		seen[entry.ID] = true
		entries = append(entries, entry)
	}
	return entries, nil
}

func validateStoredBookmark(entry storedBookmark) error {
	if !entry.HasIdentity || !isCanonicalLocalExtendedPath(entry.Path) || !utf8.ValidString(entry.Name) || strings.ContainsRune(entry.Name, ':') {
		return errCorruptBookmarkStore
	}
	b := files.Bookmark{
		ID:        entry.ID,
		Name:      entry.Name,
		MediaType: entry.MediaType,
		Size:      entry.Size,
	}
	return b.Validate()
}

func saveBookmarkEntriesLocked(ctx context.Context, dataDir string, entries []storedBookmark) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(entries) > files.MaxBookmarks {
		return errors.New("bookmarks: store capacity exceeded")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	storePath := filepath.Join(dataDir, bookmarkStoreFileName)
	// Refuse to replace a reparse point or directory placed at the store path.
	if h, _, _, err := openRegularFileNoFollow(storePath, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE); err == nil {
		_ = windows.CloseHandle(h)
	} else if !isMissingPath(err) {
		return errCorruptBookmarkStore
	}
	list := entries
	if list == nil {
		list = []storedBookmark{}
	}
	encoded, err := json.Marshal(bookmarkStoreFile{Version: 1, Bookmarks: list})
	if err != nil {
		return err
	}
	if len(encoded) > maxBookmarkStoreBytes {
		return errors.New("bookmarks: store exceeds byte limit")
	}
	return privatefile.WriteFile(ctx, dataDir, ".document-bookmarks-*.tmp", storePath, encoded)
}

func openRegularFileNoFollow(path string, access, share uint32) (windows.Handle, windows.ByHandleFileInformation, string, error) {
	extPath, err := toExtendedPath(path)
	if err != nil {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", err
	}
	name16, err := windows.UTF16PtrFromString(extPath)
	if err != nil {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", err
	}
	h, err := bookmarkCreateFile(
		name16,
		access,
		share,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_SEQUENTIAL_SCAN,
		0,
	)
	if err != nil {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", err
	}
	ok := false
	defer func() {
		if !ok {
			_ = windows.CloseHandle(h)
		}
	}()
	fileType, err := windows.GetFileType(h)
	if err != nil || fileType != windows.FILE_TYPE_DISK {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", errNotRegularFile
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", errReparsePoint
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", errNotRegularFile
	}
	finalPath, err := finalPathByHandle(h)
	if err != nil {
		return windows.InvalidHandle, windows.ByHandleFileInformation{}, "", err
	}
	ok = true
	return h, info, finalPath, nil
}

func toExtendedPath(path string) (string, error) {
	if strings.HasPrefix(path, `\\?\`) {
		if !isCanonicalLocalExtendedPath(path) {
			return "", errNotRegularFile
		}
		return path, nil
	}
	return normalizePickerPath(path)
}

func normalizePickerPath(path string) (string, error) {
	if path == "" || !utf8.ValidString(path) {
		return "", errNotRegularFile
	}
	for _, r := range path {
		if r < 0x20 || r == 0x7f {
			return "", errNotRegularFile
		}
	}
	// Reject extended, device, NT, UNC, and root-relative inputs (\\?\, \\.\, \??\, \\server\share, //...).
	if strings.HasPrefix(path, `\`) || strings.HasPrefix(path, `/`) {
		return "", errNotRegularFile
	}
	// Permit only a single drive colon at index 1 followed by a path separator;
	// reject drive-relative paths ("C:file.txt") and NTFS Alternate Data Streams.
	rest := path
	if len(path) >= 2 && isASCIILetter(path[0]) && path[1] == ':' {
		if len(path) < 3 || (path[2] != '\\' && path[2] != '/') {
			return "", errNotRegularFile
		}
		if strings.ContainsRune(path[2:], ':') {
			return "", errNotRegularFile
		}
		rest = path[3:]
	} else if strings.ContainsRune(path, ':') {
		return "", errNotRegularFile
	}
	// Reject components with trailing dots or spaces before filepath.Abs (GetFullPathName
	// silently strips trailing dots/spaces on Windows).
	for _, seg := range strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' }) {
		if seg == "." || seg == ".." {
			continue
		}
		last := seg[len(seg)-1]
		if last == '.' || last == ' ' {
			return "", errNotRegularFile
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if len(abs) < 4 || !isASCIILetter(abs[0]) || abs[1] != ':' || abs[2] != '\\' {
		return "", errNotRegularFile
	}
	if abs[0] >= 'a' && abs[0] <= 'z' {
		abs = string(abs[0]-('a'-'A')) + abs[1:]
	}
	ext := `\\?\` + abs
	if !isCanonicalLocalExtendedPath(ext) {
		return "", errNotRegularFile
	}
	return ext, nil
}

// isCanonicalLocalExtendedPath accepts only canonical local DOS-drive extended
// paths of the form `\\?\<DriveLetter>:\<seg>(\<seg>)*` matching the output of
// GetFinalPathNameByHandle(..., FILE_NAME_NORMALIZED|VOLUME_NAME_DOS) for local
// volumes. It rejects NT/device/UNC/volume namespaces, relative dot segments,
// forward slashes, alternate data streams, control/illegal characters, trailing
// dots or spaces in components, and reserved DOS device names.
func isCanonicalLocalExtendedPath(p string) bool {
	if len(p) < 8 || len(p) > 32767 || !utf8.ValidString(p) {
		return false
	}
	if !strings.HasPrefix(p, `\\?\`) {
		return false
	}
	if !isASCIILetter(p[4]) || p[5] != ':' || p[6] != '\\' {
		return false
	}
	rest := p[7:]
	if rest == "" || strings.ContainsAny(rest, `/:`) {
		return false
	}
	for _, seg := range strings.Split(rest, `\`) {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
		last := seg[len(seg)-1]
		if last == '.' || last == ' ' {
			return false
		}
		for _, r := range seg {
			if isInvalidWindowsSegmentRune(r) {
				return false
			}
		}
		if isReservedWindowsDeviceName(seg) {
			return false
		}
	}
	return true
}

func isInvalidWindowsSegmentRune(r rune) bool {
	if r < 0x20 || r == 0x7f {
		return true
	}
	switch r {
	case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
		return true
	}
	return false
}

func isReservedWindowsDeviceName(seg string) bool {
	base := seg
	if dot := strings.IndexByte(base, '.'); dot >= 0 {
		base = base[:dot]
	}
	base = strings.TrimRight(base, " ")
	switch strings.ToUpper(base) {
	case "CON", "PRN", "AUX", "NUL", "CLOCK$",
		"COM0", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"COM¹", "COM²", "COM³",
		"LPT0", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"LPT¹", "LPT²", "LPT³":
		return true
	}
	return false
}

func finalPathByHandle(h windows.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n == 0 || n > 32768 {
			return "", errNotRegularFile
		}
		if int(n) < len(buf) {
			p := windows.UTF16ToString(buf[:n])
			if !isCanonicalLocalExtendedPath(p) {
				return "", errNotRegularFile
			}
			return p, nil
		}
		buf = make([]uint16, n+1)
	}
}

func fileInfoSize(info windows.ByHandleFileInformation) int64 {
	size := (uint64(info.FileSizeHigh) << 32) | uint64(info.FileSizeLow)
	if size > uint64(1<<63-1) {
		return -1
	}
	return int64(size)
}

func bookmarkMediaType(name string) string {
	kind := mime.TypeByExtension(filepath.Ext(name))
	if kind == "" || len(kind) > 128 {
		return "application/octet-stream"
	}
	if parsed, _, err := mime.ParseMediaType(kind); err != nil || !strings.Contains(parsed, "/") {
		return "application/octet-stream"
	}
	return kind
}

func newBookmarkID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "bm-" + hex.EncodeToString(raw[:]), nil
}

func hasBookmarkID(entries []storedBookmark, id string) bool {
	return slices.ContainsFunc(entries, func(e storedBookmark) bool { return e.ID == id })
}

func isAccessDenied(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, os.ErrPermission)
}

func isMissingPath(err error) bool {
	return errors.Is(err, windows.ERROR_FILE_NOT_FOUND) ||
		errors.Is(err, windows.ERROR_PATH_NOT_FOUND) ||
		errors.Is(err, windows.ERROR_INVALID_DRIVE) ||
		errors.Is(err, windows.ERROR_BAD_NETPATH) ||
		errors.Is(err, os.ErrNotExist)
}

func isExpiredReason(err error) bool {
	return isMissingPath(err) || errors.Is(err, errReparsePoint) || errors.Is(err, errNotRegularFile)
}
