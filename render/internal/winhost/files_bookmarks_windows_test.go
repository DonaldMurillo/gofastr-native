package winhost

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/internal/privatefile"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"golang.org/x/sys/windows"
)

func TestBookmarksCreateRestartReopenUpdateAndForget(t *testing.T) {
	dataDir := t.TempDir()
	docDir := t.TempDir()
	docPath := filepath.Join(docDir, "Report.TXT")
	initial := "version one payload"
	mustErr(t, os.WriteFile(docPath, []byte(initial), 0o600))
	pick := files.PickBookmark{Title: "Pin report", Extensions: []string{".txt"}, MaxBytes: 1024}
	created := CreateBookmark(context.Background(), dataDir, docPath, pick)
	mustErrIf(t, created.Status != nativeui.EffectCompleted || created.GrantStatus != files.BookmarkActive || created.Bookmark == nil, "CreateBookmark = %+v", created)
	assertNoPathLeak(t, created, dataDir, docDir)
	bm := *created.Bookmark
	if err := bm.Validate(); err != nil || !strings.HasPrefix(bm.ID, "bm-") || bm.Name != "Report.TXT" || bm.Size != int64(len(initial)) {
		t.Fatalf("unexpected created bookmark: %+v (%v)", bm, err)
	}
	storePath := filepath.Join(dataDir, bookmarkStoreFileName)
	mustErrf(t, privatefile.Check(storePath), "bookmark store DACL check failed")
	listed := ListBookmarks(context.Background(), dataDir)
	assertNoPathLeak(t, listed, dataDir, docDir)
	mustErrIf(t, listed.Status != nativeui.EffectCompleted || listed.GrantStatus != "" || len(listed.Bookmarks) != 1, "ListBookmarks = %+v", listed)
	if listed.Bookmarks[0].ID != bm.ID || listed.Bookmarks[0].Status != files.BookmarkActive || listed.Bookmarks[0].Size != int64(len(initial)) {
		t.Fatalf("listed bookmark = %+v", listed.Bookmarks[0])
	}
	reopen := files.ReopenBookmark{BookmarkID: bm.ID, MaxBytes: 1024}
	reopened, body := runReopenTest(t, dataDir, reopen)
	assertNoPathLeak(t, reopened, dataDir, docDir)
	mustErrIf(t, reopened.Status != nativeui.EffectCompleted || reopened.GrantStatus != files.BookmarkActive || reopened.Bookmark == nil || body != initial,
		"ReopenBookmark = %+v, body=%q", reopened, body)
	updated := "version two updated payload with extra bytes"
	mustErr(t, os.WriteFile(docPath, []byte(updated), 0o600))
	listed = ListBookmarks(context.Background(), dataDir)
	mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkActive || listed.Bookmarks[0].Size != int64(len(updated)),
		"ListBookmarks after in-place update = %+v", listed)
	reopened, body = runReopenTest(t, dataDir, reopen)
	mustErrIf(t, reopened.Status != nativeui.EffectCompleted || reopened.Bookmark == nil || reopened.Bookmark.Size != int64(len(updated)) || body != updated,
		"ReopenBookmark after in-place update = %+v, body=%q", reopened, body)
	forgotten := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: bm.ID})
	assertNoPathLeak(t, forgotten, dataDir, docDir)
	mustErrIf(t, forgotten.Status != nativeui.EffectCompleted || forgotten.GrantStatus != files.BookmarkRevoked, "ForgetBookmark = %+v", forgotten)
	forgottenAgain := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: bm.ID})
	mustErrIf(t, forgottenAgain.Status != nativeui.EffectCompleted || forgottenAgain.GrantStatus != files.BookmarkRevoked, "second ForgetBookmark = %+v", forgottenAgain)
	listed = ListBookmarks(context.Background(), dataDir)
	mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0, "ListBookmarks after forget = %+v", listed)
	afterForget, _ := runReopenTest(t, dataDir, reopen)
	mustErrIf(t, afterForget.Status != nativeui.EffectFailed || afterForget.GrantStatus != files.BookmarkExpired, "ReopenBookmark after forget = %+v", afterForget)
}

func TestBookmarksEmptyFileAllowed(t *testing.T) {
	dataDir := t.TempDir()
	docPath := filepath.Join(t.TempDir(), "empty.txt")
	mustErr(t, os.WriteFile(docPath, nil, 0o600))
	created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 16})
	mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil || created.Bookmark.Size != 0, "CreateBookmark empty file = %+v", created)
	reopened, body := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 16})
	mustErrIf(t, reopened.Status != nativeui.EffectCompleted || body != "" || reopened.Bookmark == nil || reopened.Bookmark.Size != 0,
		"ReopenBookmark empty file = %+v, body=%q", reopened, body)
}

func TestBookmarksDeletedAndReplacedFileExpired(t *testing.T) {
	t.Run("deleted file expires and prunes stale entry", func(t *testing.T) {
		dataDir := t.TempDir()
		docPath := filepath.Join(t.TempDir(), "gone.txt")
		mustErr(t, os.WriteFile(docPath, []byte("hello"), 0o600))
		created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
		mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "CreateBookmark = %+v", created)
		mustErr(t, os.Remove(docPath))
		listed := ListBookmarks(context.Background(), dataDir)
		mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkExpired,
			"ListBookmarks after delete = %+v", listed)
		reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
		mustErrIf(t, reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired, "ReopenBookmark after delete = %+v", reopened)
		listed = ListBookmarks(context.Background(), dataDir)
		mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0, "stale bookmark survived expired reopen: %+v", listed)
	})
	t.Run("replaced with new file at same path fails closed as expired", func(t *testing.T) {
		dataDir := t.TempDir()
		dir := t.TempDir()
		docPath := filepath.Join(dir, "swap.txt")
		mustErr(t, os.WriteFile(docPath, []byte("original"), 0o600))
		created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
		mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "CreateBookmark = %+v", created)
		otherPath := filepath.Join(dir, "replacement.txt")
		mustErr(t, os.WriteFile(otherPath, []byte("swapped"), 0o600))
		mustErr(t, os.Remove(docPath))
		mustErr(t, os.Rename(otherPath, docPath))
		listed := ListBookmarks(context.Background(), dataDir)
		mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkExpired,
			"ListBookmarks after identity swap = %+v", listed)
		reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
		mustErrIf(t, reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired, "ReopenBookmark after identity swap = %+v", reopened)
	})
	t.Run("replaced with directory fails closed as expired", func(t *testing.T) {
		dataDir := t.TempDir()
		docPath := filepath.Join(t.TempDir(), "doc.txt")
		mustErr(t, os.WriteFile(docPath, []byte("original"), 0o600))
		created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
		mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "CreateBookmark = %+v", created)
		mustErr(t, os.Remove(docPath))
		mustErr(t, os.Mkdir(docPath, 0o700))
		listed := ListBookmarks(context.Background(), dataDir)
		mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkExpired,
			"ListBookmarks after directory swap = %+v", listed)
		reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
		mustErrIf(t, reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired, "ReopenBookmark after directory swap = %+v", reopened)
	})
}

func TestBookmarksPermissionRevokedReportsRevoked(t *testing.T) {
	dataDir := t.TempDir()
	docPath := filepath.Join(t.TempDir(), "secret.txt")
	mustErr(t, os.WriteFile(docPath, []byte("confidential"), 0o600))
	t.Cleanup(func() { _ = privatefile.Harden(docPath, false) })
	created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
	mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "CreateBookmark = %+v", created)
	denyReadForCurrentUser(t, docPath)
	deniedPick := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
	mustErrIf(t, deniedPick.Status != nativeui.EffectDenied || deniedPick.GrantStatus != files.BookmarkRevoked, "CreateBookmark on unreadable file = %+v", deniedPick)
	listed := ListBookmarks(context.Background(), dataDir)
	mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkRevoked,
		"ListBookmarks after ACL deny = %+v", listed)
	reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
	mustErrIf(t, reopened.Status != nativeui.EffectDenied || reopened.GrantStatus != files.BookmarkRevoked, "ReopenBookmark after ACL deny = %+v", reopened)
	listed = ListBookmarks(context.Background(), dataDir)
	mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0, "stale revoked bookmark survived reopen: %+v", listed)
}

func TestBookmarksRefusesSymlinkReparsePointDirectoryAndNonRegular(t *testing.T) {
	dataDir := t.TempDir()
	work := t.TempDir()
	targetDir := filepath.Join(work, "target")
	mustErr(t, os.Mkdir(targetDir, 0o700))
	realFile := filepath.Join(targetDir, "real.txt")
	mustErr(t, os.WriteFile(realFile, []byte("hello"), 0o600))
	if res := CreateBookmark(context.Background(), dataDir, targetDir, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("directory accepted: %+v", res)
	}
	if res := CreateBookmark(context.Background(), dataDir, `\\.\NUL`, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("device path accepted: %+v", res)
	}
	adsPath := realFile + ":ads"
	if err := os.WriteFile(adsPath, []byte("hidden"), 0o600); err == nil {
		if res := CreateBookmark(context.Background(), dataDir, adsPath, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
			t.Fatalf("NTFS ADS accepted: %+v", res)
		}
	}
	junctionPath := filepath.Join(work, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junctionPath, targetDir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v (%s)", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(junctionPath) })
	if res := CreateBookmark(context.Background(), dataDir, junctionPath, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("directory junction accepted: %+v", res)
	}
	parentDir := filepath.Join(work, "parent")
	mustErr(t, os.Mkdir(parentDir, 0o700))
	pinnedFile := filepath.Join(parentDir, "real.txt")
	mustErr(t, os.WriteFile(pinnedFile, []byte("pinned"), 0o600))
	created := CreateBookmark(context.Background(), dataDir, pinnedFile, files.PickBookmark{Title: "Pin", MaxBytes: 64})
	mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "CreateBookmark = %+v", created)
	mustErr(t, os.RemoveAll(parentDir))
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", parentDir, targetDir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J replacement failed: %v (%s)", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(parentDir) })
	reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
	mustErrIf(t, reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired, "reopen through swapped parent junction succeeded: %+v", reopened)
	linkFile := filepath.Join(work, "link.txt")
	if err := os.Symlink(realFile, linkFile); err == nil {
		if res := CreateBookmark(context.Background(), dataDir, linkFile, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
			t.Fatalf("file symlink accepted: %+v", res)
		}
	}
}

func TestBookmarksRejectsNonCanonicalAndDevicePathsBeforeCreateFile(t *testing.T) {
	realDir := t.TempDir()
	realFile := filepath.Join(realDir, "valid.txt")
	mustErr(t, os.WriteFile(realFile, []byte("ok"), 0o600))
	origCreateFile := bookmarkCreateFile
	t.Cleanup(func() { bookmarkCreateFile = origCreateFile })
	var createFilePaths []string
	bookmarkCreateFile = func(name *uint16, access, mode uint32, sa *windows.SecurityAttributes, createmode, attrs uint32, templatefile windows.Handle) (windows.Handle, error) {
		createFilePaths = append(createFilePaths, windows.UTF16PtrToString(name))
		return origCreateFile(name, access, mode, sa, createmode, attrs, templatefile)
	}
	disallowedPaths := []struct {
		name string
		path string
	}{
		{"globalroot named pipe", `\\?\GLOBALROOT\Device\NamedPipe\gofastr-test-pipe`},
		{"globalroot lowercase", `\\?\globalroot\device\namedpipe\gofastr-test-pipe`},
		{"device pipe", `\\.\pipe\gofastr-test-pipe`},
		{"device nul", `\\.\NUL`},
		{"nt object path", `\??\C:\Windows\win.ini`},
		{"extended unc", `\\?\UNC\server\share\doc.txt`},
		{"plain unc", `\\server\share\doc.txt`},
		{"volume guid", `\\?\Volume{01234567-89ab-cdef-0123-456789abcdef}\doc.txt`},
		{"non-canonical dotdot", `\\?\C:\a\..\b.txt`},
		{"non-canonical dot", `\\?\C:\a\.\b.txt`},
		{"extended ads", `\\?\C:\dir\file.txt:stream`},
		{"extended forward slash", `\\?\C:\dir/file.txt`},
		{"extended trailing dot", `\\?\C:\dir\file.txt.`},
		{"extended trailing space", `\\?\C:\dir\file.txt `},
		{"extended reserved CON", `\\?\C:\dir\CON`},
		{"extended reserved NUL ext", `\\?\C:\dir\NUL.txt`},
		{"extended reserved COM1", `\\?\C:\dir\COM1`},
		{"extended reserved LPT9", `\\?\C:\dir\LPT9.txt`},
		{"extended embedded nul", `\\?\C:\dir\file` + "\x00" + `.txt`},
		{"extended control char", `\\?\C:\dir\file` + "\n" + `.txt`},
	}
	const testBookmarkID = "bm-0123456789abcdef0123456789abcdef"
	for _, tc := range disallowedPaths {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := toExtendedPath(tc.path); err == nil {
				t.Fatalf("toExtendedPath(%q) = %q, nil; want error", tc.path, got)
			}
			tamperedEntry := storedBookmark{ID: testBookmarkID, Path: tc.path, Name: "doc.txt", MediaType: "text/plain", Size: 2, HasIdentity: true}
			if err := validateStoredBookmark(tamperedEntry); err == nil {
				t.Fatalf("validateStoredBookmark(%q) = nil; want error", tc.path)
			}
			dataDir := t.TempDir()
			createFilePaths = nil
			res := CreateBookmark(context.Background(), dataDir, tc.path, files.PickBookmark{Title: "Pin", MaxBytes: 64})
			if res.Status != nativeui.EffectFailed {
				t.Fatalf("CreateBookmark(%q) = %+v, want failed", tc.path, res)
			}
			if len(createFilePaths) != 0 {
				t.Fatalf("CreateBookmark(%q) called CreateFile: %v", tc.path, createFilePaths)
			}
			rawStore, err := json.Marshal(bookmarkStoreFile{Version: 1, Bookmarks: []storedBookmark{tamperedEntry}})
			mustErr(t, err)
			storePath := filepath.Join(dataDir, bookmarkStoreFileName)
			mustErr(t, os.WriteFile(storePath, rawStore, 0o600))
			createFilePaths = nil
			reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: testBookmarkID, MaxBytes: 64})
			if reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != "" {
				t.Fatalf("ReopenBookmark tampered %q = %+v, want failed", tc.path, reopened)
			}
			for _, opened := range createFilePaths {
				if !strings.EqualFold(filepath.Base(opened), bookmarkStoreFileName) {
					t.Fatalf("ReopenBookmark tampered %q called CreateFile on %q", tc.path, opened)
				}
			}
			createFilePaths = nil
			listed := ListBookmarks(context.Background(), dataDir)
			if listed.Status != nativeui.EffectFailed {
				t.Fatalf("ListBookmarks tampered %q = %+v, want failed", tc.path, listed)
			}
			for _, opened := range createFilePaths {
				if !strings.EqualFold(filepath.Base(opened), bookmarkStoreFileName) {
					t.Fatalf("ListBookmarks tampered %q called CreateFile on %q", tc.path, opened)
				}
			}
		})
	}
	pickerDisallowed := []string{
		`\\?\` + realFile,
		realFile + ":stream",
		filepath.Join(realDir, "CON.txt"),
		filepath.Join(realDir, "valid.txt."),
		filepath.Join(realDir, "valid.txt "),
	}
	for _, p := range pickerDisallowed {
		dataDir := t.TempDir()
		createFilePaths = nil
		if res := CreateBookmark(context.Background(), dataDir, p, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
			t.Fatalf("CreateBookmark(%q) = %+v, want failed", p, res)
		}
		mustErrIf(t, len(createFilePaths) != 0, "CreateBookmark(%q) called CreateFile: %v", p, createFilePaths)
	}
	dataDir := t.TempDir()
	created := CreateBookmark(context.Background(), dataDir, realFile, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
	mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "CreateBookmark valid file = %+v", created)
	reopened, body := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
	mustErrIf(t, reopened.Status != nativeui.EffectCompleted || body != "ok", "ReopenBookmark valid file = %+v body=%q", reopened, body)
}

func TestBookmarksOversizedExtensionAndForgedIDs(t *testing.T) {
	dataDir := t.TempDir()
	docDir := t.TempDir()
	docPath := filepath.Join(docDir, "note.txt")
	mustErr(t, os.WriteFile(docPath, []byte("1234567890"), 0o600))
	if res := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 5}); res.Status != nativeui.EffectFailed {
		t.Fatalf("oversized pick accepted: %+v", res)
	}
	if res := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".pdf"}, MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("extension mismatch accepted: %+v", res)
	}
	created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
	mustErrIf(t, created.Status != nativeui.EffectCompleted || created.Bookmark == nil, "valid pick failed: %+v", created)
	tooBig, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 5})
	mustErrIf(t, tooBig.Status != nativeui.EffectFailed || tooBig.GrantStatus != "", "oversized reopen = %+v, want failed without grant revocation", tooBig)
	okReopen, body := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 10})
	mustErrIf(t, okReopen.Status != nativeui.EffectCompleted || body != "1234567890", "reopen after oversized attempt failed: %+v body=%q", okReopen, body)
	for _, badID := range []string{"", "../secret", `C:\Windows\win.ini`, "UPPER", "bm/123"} {
		res, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: badID, MaxBytes: 64})
		mustErrIf(t, res.Status != nativeui.EffectFailed || res.GrantStatus != "", "malformed reopen ID %q = %+v", badID, res)
		if res := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: badID}); res.Status != nativeui.EffectFailed {
			t.Fatalf("malformed forget ID %q = %+v", badID, res)
		}
	}
	unknown, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: "bm-00000000000000000000000000000000", MaxBytes: 64})
	mustErrIf(t, unknown.Status != nativeui.EffectFailed || unknown.GrantStatus != files.BookmarkExpired, "unknown bookmark reopen = %+v", unknown)
}

func TestBookmarksCorruptStoreFailsClosed(t *testing.T) {
	docPath := filepath.Join(t.TempDir(), "doc.txt")
	mustErr(t, os.WriteFile(docPath, []byte("ok"), 0o600))
	cases := map[string]string{
		"invalid json":       `{"bookmarks":[`,
		"empty file":         ``,
		"unknown field":      `{"version":1,"extra":true,"bookmarks":[]}`,
		"trailing tokens":    `{"version":1,"bookmarks":[]} {"extra":1}`,
		"missing array":      `{"version":1}`,
		"non-canonical path": `{"version":1,"bookmarks":[{"id":"bm-0123456789abcdef0123456789abcdef","path":"C:\\plain.txt","name":"a.txt","mediaType":"text/plain","size":2,"hasIdentity":true}]}`,
		"missing identity":   `{"version":1,"bookmarks":[{"id":"bm-0123456789abcdef0123456789abcdef","path":"\\\\?\\C:\\a.txt","name":"a.txt","mediaType":"text/plain","size":2,"hasIdentity":false}]}`,
		"invalid name":       `{"version":1,"bookmarks":[{"id":"bm-0123456789abcdef0123456789abcdef","path":"\\\\?\\C:\\a.txt","name":"../a.txt","mediaType":"text/plain","size":2,"hasIdentity":true}]}`,
		"duplicate ids":      `{"version":1,"bookmarks":[{"id":"bm-0123456789abcdef0123456789abcdef","path":"\\\\?\\C:\\a.txt","name":"a.txt","mediaType":"text/plain","size":2,"hasIdentity":true},{"id":"bm-0123456789abcdef0123456789abcdef","path":"\\\\?\\C:\\b.txt","name":"b.txt","mediaType":"text/plain","size":2,"hasIdentity":true}]}`,
		"oversized store":    strings.Repeat(" ", maxBookmarkStoreBytes+10),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			dataDir := t.TempDir()
			storePath := filepath.Join(dataDir, bookmarkStoreFileName)
			mustErr(t, os.WriteFile(storePath, []byte(content), 0o600))
			mustErrIf(t, CanAddBookmark(dataDir), "CanAddBookmark returned true on corrupt store")
			if res := ListBookmarks(context.Background(), dataDir); res.Status != nativeui.EffectFailed {
				t.Fatalf("ListBookmarks on corrupt store = %+v", res)
			}
			if res := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
				t.Fatalf("CreateBookmark on corrupt store = %+v", res)
			}
			if res, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: "bm-0123456789abcdef0123456789abcdef", MaxBytes: 64}); res.Status != nativeui.EffectFailed || res.GrantStatus != "" {
				t.Fatalf("ReopenBookmark on corrupt store = %+v", res)
			}
			if res := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: "bm-0123456789abcdef0123456789abcdef"}); res.Status != nativeui.EffectFailed {
				t.Fatalf("ForgetBookmark on corrupt store = %+v", res)
			}
			after, err := os.ReadFile(storePath)
			mustErrIf(t, err != nil || string(after) != content, "corrupt store file was modified: err=%v len=%d", err, len(after))
		})
	}
}

func TestBookmarksBoundedCapacityAndConcurrency(t *testing.T) {
	dataDir := t.TempDir()
	docDir := t.TempDir()
	var ids []string
	for i := range files.MaxBookmarks {
		p := filepath.Join(docDir, fmt.Sprintf("doc-%02d.txt", i))
		mustErr(t, os.WriteFile(p, []byte(fmt.Sprintf("body-%02d", i)), 0o600))
		res := CreateBookmark(context.Background(), dataDir, p, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
		mustErrIf(t, res.Status != nativeui.EffectCompleted || res.Bookmark == nil, "CreateBookmark %d = %+v", i, res)
		ids = append(ids, res.Bookmark.ID)
	}
	mustErrIf(t, CanAddBookmark(dataDir), "CanAddBookmark returned true at MaxBookmarks")
	extra := filepath.Join(docDir, "extra.txt")
	mustErr(t, os.WriteFile(extra, []byte("extra"), 0o600))
	if res := CreateBookmark(context.Background(), dataDir, extra, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("33rd bookmark accepted: %+v", res)
	}
	listed := ListBookmarks(context.Background(), dataDir)
	mustErrIf(t, listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != files.MaxBookmarks,
		"existing bookmarks not preserved: len=%d status=%q", len(listed.Bookmarks), listed.Status)
	if res := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: ids[0]}); res.Status != nativeui.EffectCompleted {
		t.Fatalf("ForgetBookmark = %+v", res)
	}
	mustErrIf(t, !CanAddBookmark(dataDir), "CanAddBookmark false after freeing a slot")
	// Concurrent create, list, reopen, and forget calls must stay within capacity and keep the store valid.
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_ = CreateBookmark(context.Background(), dataDir, extra, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
			_ = ListBookmarks(context.Background(), dataDir)
			transferID := fmt.Sprintf("concurrent-reopen-%d", n)
			reopen := files.ReopenBookmark{BookmarkID: ids[1+n%4], MaxBytes: 64}
			task := filebridge.ClaimImport(transferID, reopen.MaxBytes, reopen.Accept)
			res := ReopenBookmark(context.Background(), transferID, dataDir, dataDir, reopen)
			if res.Status == nativeui.EffectCompleted {
				if h := task.TakeImport(); h != nil {
					_ = h.Close()
				}
			}
			filebridge.Release(transferID)
		}(i)
	}
	wg.Wait()
	finalList := ListBookmarks(context.Background(), dataDir)
	mustErrIf(t, finalList.Status != nativeui.EffectCompleted || len(finalList.Bookmarks) > files.MaxBookmarks,
		"concurrent operations corrupted store: status=%q len=%d", finalList.Status, len(finalList.Bookmarks))
}

func runReopenTest(t *testing.T, dataDir string, reopen files.ReopenBookmark) (nativeui.FileResult, string) {
	t.Helper()
	scratchDir := t.TempDir()
	transferID := t.Name() + "-" + reopen.BookmarkID
	limit := reopen.MaxBytes
	if limit < 1 {
		limit = 1
	}
	task := filebridge.ClaimImport(transferID, limit, reopen.Accept)
	defer filebridge.Release(transferID)
	res := ReopenBookmark(context.Background(), transferID, dataDir, scratchDir, reopen)
	if res.Status != nativeui.EffectCompleted {
		if h := task.TakeImport(); h != nil {
			_ = h.Close()
			t.Fatalf("failed reopen published a handle: %+v", res)
		}
		if entries, err := os.ReadDir(scratchDir); err != nil || len(entries) != 0 {
			t.Fatalf("failed reopen leaked scratch files: %v (%v)", entries, err)
		}
		return res, ""
	}
	h := task.TakeImport()
	mustErrIf(t, h == nil, "completed reopen did not publish a handle: %+v", res)
	r, err := h.Open()
	if err != nil {
		_ = h.Close()
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	_ = r.Close()
	_ = h.Close()
	mustErr(t, err)
	if entries, err := os.ReadDir(scratchDir); err != nil || len(entries) != 0 {
		t.Fatalf("closed reopen handle left scratch files: %v (%v)", entries, err)
	}
	return res, string(data)
}

func assertNoPathLeak(t *testing.T, res nativeui.FileResult, dirs ...string) {
	t.Helper()
	wire, err := json.Marshal(res)
	mustErr(t, err)
	text := strings.ToLower(string(wire))
	for _, dir := range dirs {
		mustErrIf(t, dir != "" && strings.Contains(text, strings.ToLower(dir)), "OS path leaked on wire: %s", wire)
	}
	mustErrIf(t, strings.Contains(text, `\\`) || strings.Contains(text, `:\`), "Windows path separator leaked on wire: %s", wire)
}

func denyReadForCurrentUser(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	mustErr(t, err)
	sd, err := windows.SecurityDescriptorFromString("D:P(D;;FR;;;" + user.User.Sid.String() + ")(A;;WD;;;" + user.User.Sid.String() + ")(A;;FA;;;SY)(A;;FA;;;BA)")
	mustErr(t, err)
	dacl, _, err := sd.DACL()
	mustErr(t, err)
	mustErr(t, windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil))
}

func TestFolderImportSourceDisallowsConcurrentWrites(t *testing.T) {
	pick := files.FolderPick{Title: "Import", MaxFiles: 2, MaxBytes: 3, MaxTotalBytes: 6}
	t.Run("overwrite after open", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		const name = "source.txt"
		writeFolderFixture(t, root, map[string][]byte{name: []byte("old")})
		id := t.Name()
		var writeErr error
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
			writer, err := os.OpenFile(filepath.Join(root, name), os.O_WRONLY, 0)
			writeErr = err
			if err == nil {
				defer writer.Close()
				if _, err := writer.WriteString("new"); err != nil {
					t.Fatal(err)
				}
			}
			return pick.Accept(name, mediaType)
		})
		defer filebridge.Release(id)
		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectCompleted {
			t.Fatalf("folder import status = %q, want completed", status)
		}
		mustErrLogIf(t, !errors.Is(writeErr, windows.ERROR_SHARING_VIOLATION), "same-size overwrite error = %v, want sharing violation", writeErr)
		_, data := readHandles(t, transfer.BorrowMultiImport())
		if got := string(data[name]); got != "old" {
			t.Errorf("imported bytes = %q, want old", got)
		}
	})
	t.Run("existing writer rolls back earlier snapshot", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("one"), "b.txt": []byte("two")})
		writer, err := os.OpenFile(filepath.Join(root, "b.txt"), os.O_WRONLY, 0)
		mustErr(t, err)
		defer writer.Close()
		id := t.Name()
		firstAccepted := false
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
			if name == "a.txt" {
				firstAccepted = true
			}
			return pick.Accept(name, mediaType)
		})
		defer filebridge.Release(id)
		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectFailed || !firstAccepted {
			t.Errorf("folder import status = %q, first file accepted = %t, want failure after first file", status, firstAccepted)
		}
		mustErrLogIf(t, transfer.BorrowMultiImport() != nil || transfer.SettleMultiImport(id), "folder import with an existing writer published handles")
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Errorf("scratch files survived rollback: %v, %v", entries, err)
		}
	})
}

func TestFolderChooserAvailabilityAndValidation(t *testing.T) {
	mustErrIf(t, !FolderChooserAvailable(), "ole32 CoCreateInstance is unexpectedly unavailable on Windows")
	wantOptions := uint32(0x20 | 0x40 | 0x800 | 0x8)
	mustErrIf(t, folderDialogOptions != wantOptions, "folderDialogOptions = %#x, want %#x", folderDialogOptions, wantOptions)
	valid := &files.FolderPick{Title: "Choose folder", MaxFiles: 4, MaxBytes: 1024, MaxTotalBytes: 4096}
	for _, tc := range []struct {
		name    string
		owner   uintptr
		request nativeui.FileRequest
	}{
		{"zero owner", 0, nativeui.FileRequest{FolderPick: valid}},
		{"missing folderPick", 1, nativeui.FileRequest{}},
		{"invalid folderPick", 1, nativeui.FileRequest{FolderPick: &files.FolderPick{Title: ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, status := ChooseFolder(tc.owner, tc.request)
			if path != "" || status != nativeui.EffectFailed {
				t.Fatalf("ChooseFolder(%#x) = (%q, %q), want (\"\", failed)", tc.owner, path, status)
			}
		})
	}
}

func TestClipboardFileRoundTrip(t *testing.T) {
	temp := t.TempDir()
	documents := []files.Document{
		{Name: "Résumé 🗂.txt", MediaType: "text/plain", Data: []byte("first")},
		{Name: "Résumé 🗂.txt", MediaType: "text/plain", Data: []byte("second")},
	}
	var block uintptr
	clipboard := binaryClipboard{
		checkOwner: func(uintptr) error { return nil },
		open:       func(uintptr) bool { return true },
		close:      func() {},
		empty:      func() bool { return true },
		set:        func(value uintptr) bool { block = value; return true },
		available:  func() bool { return block != 0 },
		get:        func() uintptr { return block },
	}
	write := clipboard.writeFiles(1, temp, documents)
	mustErrIf(t, write.Status != nativeui.EffectCompleted || write.Clipboard != nil || block == 0, "write failed: %+v", write)
	defer globalFree.Call(block)
	if count, _, _ := dragQueryFile.Call(block, 0xffffffff, 0, 0); int(count) != len(documents) {
		t.Fatalf("DragQueryFileW found %d files", count)
	}
	read := clipboard.readFiles(1)
	mustErrIf(t, read.Status != nativeui.EffectCompleted || read.Clipboard == nil || len(read.Clipboard.Files) != len(documents), "read failed: %+v", read)
	for i, doc := range read.Clipboard.Files {
		mustErrIf(t, doc.Name != documents[i].Name || doc.MediaType == "" || !bytes.Equal(doc.Data, documents[i].Data), "document %d changed in transit", i)
	}
}

func TestClipboardFileListValidation(t *testing.T) {
	path := "C:\\folder\\file.txt"
	valid := encodeDropFiles([]string{path})
	if paths, err := decodeDropFiles(append(bytes.Clone(valid), 3, 7)); err != nil || !slices.Equal(paths, []string{path}) {
		t.Fatal("allocation padding affected the file list")
	}
	many := bytes.Clone(valid[:dropFilesHeader])
	for range sharing.MaxFiles + 1 {
		many = append(many, valid[dropFilesHeader:len(valid)-2]...)
	}
	many = append(many, 0, 0)
	invalidUTF16 := bytes.Clone(valid)
	binary.LittleEndian.PutUint16(invalidUTF16[len(valid)-6:], 0xd800)
	for _, data := range [][]byte{nil, valid[:19], valid[:len(valid)-2], many, invalidUTF16, make([]byte, 32)} {
		if paths, err := decodeDropFiles(data); err == nil || paths != nil {
			t.Fatal("accepted a malformed or oversized file list")
		}
	}
	for _, offset := range []uint32{0, 18, 21, 0xffffffff} {
		data := bytes.Clone(valid)
		binary.LittleEndian.PutUint32(data, offset)
		if _, err := decodeDropFiles(data); err == nil {
			t.Fatalf("accepted invalid DROPFILES offset %d", offset)
		}
	}
	for _, path := range []string{"", "relative.txt", "C:relative", "C:\\", "\\\\host\\share\\name", "\\\\?\\C:\\name",
		"C:\\..\\name", "C:\\dir\\.\\name", "C:\\a\\b:stream", "C:\\con.txt", "C:\\trailing.", "C:\\a/b", "C:\\bad\x00name"} {
		mustErrLogIf(t, validDropPath(path), "accepted unsafe path %q", path)
	}
}

func TestClipboardFileReadRefusal(t *testing.T) {
	temp := t.TempDir()
	makeFile := func(name string, size int) string {
		path := filepath.Join(temp, name)
		mustErr(t, os.WriteFile(path, make([]byte, size), 0600))
		return path
	}
	one := makeFile("private.txt", 1)
	for _, test := range []struct {
		name      string
		paths     []string
		loseOwner int
		want      nativeui.EffectStatus
	}{
		{"no format", nil, 0, nativeui.EffectUnsupported},
		{"background", nil, 1, nativeui.EffectDenied},
		{"lost before opening", []string{one}, 2, nativeui.EffectDenied},
		{"lost before delivery", []string{one}, 3, nativeui.EffectDenied},
		{"missing", []string{one, filepath.Join(temp, "missing.txt")}, 0, nativeui.EffectFailed},
		{"empty", []string{makeFile("empty.txt", 0)}, 0, nativeui.EffectFailed},
		{"oversize", []string{makeFile("big.txt", sharing.MaxBytes+1)}, 0, nativeui.EffectFailed},
		{"combined", []string{one, makeFile("full.txt", sharing.MaxBytes)}, 0, nativeui.EffectFailed},
		{"directory", []string{temp}, 0, nativeui.EffectFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			checks := 0
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error {
					checks++
					if checks == test.loseOwner {
						return errClipboardBackground
					}
					return nil
				},
				open: func(uintptr) bool {
					mustErrIf(t, test.loseOwner == 1, "opened clipboard in background")
					return true
				},
				close:     func() {},
				available: func() bool { return test.paths != nil },
				get: func() uintptr {
					block := allocClipboardBytes(encodeDropFiles(test.paths))
					t.Cleanup(func() { globalFree.Call(block) })
					return block
				},
			}
			got := clipboard.readFiles(1)
			mustErrIf(t, got.Status != test.want || got.Clipboard != nil || strings.Contains(got.Message, temp) || strings.Contains(got.Message, ".txt"), "unexpected refusal: %+v", got)
		})
	}
	denied := clipboardFileFailure(&os.PathError{Path: one, Err: os.ErrPermission}, errClipboardFilesRead)
	mustErrIf(t, denied.Status != nativeui.EffectDenied || denied.Clipboard != nil || strings.Contains(denied.Message, one), "permission failure: %+v", denied)
}

func TestClipboardFilesRejectReparsePoints(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	source := filepath.Join(outside, "private.txt")
	mustErr(t, os.WriteFile(source, []byte("private"), 0600))
	for _, target := range []string{source, outside} {
		link := filepath.Join(root, filepath.Base(target))
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("OS symlinks unavailable: %v", err)
		}
		if target == outside {
			link = filepath.Join(link, "private.txt")
		}
		if doc, err := readDropFile(link, sharing.MaxBytes); err == nil || doc.Data != nil {
			t.Fatal("followed a clipboard symlink")
		}
	}
}

func TestClipboardFileWriteRejectsLinkedStaging(t *testing.T) {
	for _, component := range []string{"gofastr-native-outgoing", "temp"} {
		t.Run(component, func(t *testing.T) {
			temp, target := t.TempDir(), t.TempDir()
			link := filepath.Join(temp, component)
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("OS symlinks unavailable: %v", err)
			}
			if component == "temp" {
				temp = link
			}
			expired := filepath.Join(target, "share-expired")
			mustErr(t, os.Mkdir(expired, 0700))
			sentinel := filepath.Join(expired, "keep.txt")
			mustErr(t, os.WriteFile(sentinel, []byte("keep"), 0600))
			then := time.Now().Add(-2 * shareFileLifetime)
			mustErr(t, os.Chtimes(expired, then, then))
			touched := false
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error { return nil },
				open:       func(uintptr) bool { touched = true; return true },
				close:      func() {},
				empty:      func() bool { touched = true; return true },
				set:        func(block uintptr) bool { touched = true; globalFree.Call(block); return true },
			}
			doc := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("private")}
			got := clipboard.writeFiles(1, temp, []files.Document{doc})
			mustErrLogIf(t, got.Status != nativeui.EffectFailed && got.Status != nativeui.EffectDenied || got.Clipboard != nil || touched,
				"linked staging result %+v, clipboard touched = %t", got, touched)
			if entries, err := os.ReadDir(target); err != nil || len(entries) != 1 || entries[0].Name() != "share-expired" {
				t.Errorf("linked target changed: %v, %v", entries, err)
			}
			if data, err := os.ReadFile(sentinel); err != nil || string(data) != "keep" {
				t.Errorf("expired file in linked target changed: %q, %v", data, err)
			}
		})
	}
}

func TestClipboardFileWriteRefusal(t *testing.T) {
	doc := files.Document{Name: "file.txt", MediaType: "text/plain", Data: []byte("private")}
	temp := t.TempDir()
	clipboard := binaryClipboard{checkOwner: func(uintptr) error { return errClipboardBackground }}
	for _, name := range []string{"NUL.txt", "..\\name", "file:stream", "bad?", ""} {
		bad := doc
		bad.Name = name
		if got := clipboard.writeFiles(1, temp, []files.Document{bad}); got.Status != nativeui.EffectFailed {
			t.Fatalf("invalid name reached owner check: %+v", got)
		}
	}
	if got := clipboard.writeFiles(1, temp, []files.Document{doc}); got.Status != nativeui.EffectDenied {
		t.Fatalf("background write: %+v", got)
	}
	if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
		t.Fatal("staged a rejected or background write")
	}
	clipboard.checkOwner = func(uintptr) error { return nil }
	clipboard.open = func(uintptr) bool { return false }
	if got := clipboard.writeFiles(1, temp, []files.Document{doc}); got.Status != nativeui.EffectFailed || got.Clipboard != nil {
		t.Fatalf("busy write: %+v", got)
	}
	if entries, err := os.ReadDir(filepath.Join(temp, "gofastr-native-outgoing")); err != nil || len(entries) != 0 {
		t.Fatal("failed write retained staged files")
	}
}

func clipboardPNGFixture(t *testing.T) sharing.ClipboardImage {
	t.Helper()
	var data bytes.Buffer
	mustErr(t, png.Encode(&data, image.NewNRGBA(image.Rect(0, 0, 2, 5))))
	return sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: data.Bytes()}
}

func TestClipboardPNGRead(t *testing.T) {
	sample := clipboardPNGFixture(t)
	padded := append(bytes.Clone(sample.Data), 0, 0, 7)
	var oversize bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&oversize, image.NewNRGBA(image.Rect(0, 0, 600, 600))); err != nil || oversize.Len() <= sharing.MaxImageBytes {
		t.Fatalf("large PNG fixture has %d bytes, %v", oversize.Len(), err)
	}
	for _, test := range []struct {
		name     string
		data     []byte
		busy     bool
		ownerErr error
		loss     bool
		want     nativeui.EffectStatus
		calls    []string
	}{
		{name: "allowed", data: padded, want: nativeui.EffectCompleted, calls: []string{"owner", "open", "available", "get", "close", "owner"}},
		{name: "missing", want: nativeui.EffectUnsupported, calls: []string{"owner", "open", "available", "close"}},
		{name: "invalid", data: sample.Data[:len(sample.Data)-1], want: nativeui.EffectFailed, calls: []string{"owner", "open", "available", "get", "close"}},
		{name: "oversized PNG", data: oversize.Bytes(), want: nativeui.EffectFailed, calls: []string{"owner", "open", "available", "get", "close"}},
		{name: "busy", busy: true, want: nativeui.EffectFailed, calls: []string{"owner", "open"}},
		{name: "denied", ownerErr: errClipboardBackground, want: nativeui.EffectDenied, calls: []string{"owner"}},
		{name: "owner lost", data: padded, loss: true, want: nativeui.EffectUnsupported, calls: []string{"owner", "open", "available", "get", "close", "owner"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls []string
			ownerErr := test.ownerErr
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error { calls = append(calls, "owner"); return ownerErr },
				open:       func(uintptr) bool { calls = append(calls, "open"); return !test.busy },
				close:      func() { calls = append(calls, "close") },
				available:  func() bool { calls = append(calls, "available"); return test.data != nil },
				get: func() uintptr {
					calls = append(calls, "get")
					if test.loss {
						ownerErr = errClipboardOwner
					}
					block := allocClipboardBytes(test.data)
					mustErrIf(t, block == 0, "could not allocate a fixture block")
					t.Cleanup(func() { globalFree.Call(block) })
					return block
				},
			}
			result := clipboard.readPNG(1)
			mustErrIf(t, result.Status != test.want || !slices.Equal(calls, test.calls), "result %+v, calls %v", result, calls)
			if test.want == nativeui.EffectCompleted {
				mustErrIf(t, result.Clipboard == nil || result.Clipboard.Image == nil || !bytes.Equal(result.Clipboard.Image.Data, sample.Data), "read returned incorrect PNG bytes")
			} else if result.Clipboard != nil {
				t.Fatal("unsuccessful read returned clipboard content")
			}
		})
	}
}

func TestClipboardPNGWrite(t *testing.T) {
	image := clipboardPNGFixture(t)
	for _, test := range []struct {
		name     string
		invalid  bool
		busy     bool
		denied   bool
		loss     bool
		rejected bool
		want     nativeui.EffectStatus
		calls    []string
	}{
		{name: "allowed", want: nativeui.EffectCompleted, calls: []string{"owner", "open", "empty", "owner", "set", "close"}},
		{name: "invalid", invalid: true, want: nativeui.EffectFailed},
		{name: "busy", busy: true, want: nativeui.EffectFailed, calls: []string{"owner", "open"}},
		{name: "denied", denied: true, want: nativeui.EffectDenied, calls: []string{"owner"}},
		{name: "owner lost", loss: true, want: nativeui.EffectUnsupported, calls: []string{"owner", "open", "empty", "owner", "close"}},
		{name: "rejected", rejected: true, want: nativeui.EffectFailed, calls: []string{"owner", "open", "empty", "owner", "set", "close"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls []string
			var published uintptr
			lost := false
			clipboard := binaryClipboard{
				checkOwner: func(uintptr) error {
					calls = append(calls, "owner")
					switch {
					case lost:
						return errClipboardOwner
					case test.denied:
						return errClipboardBackground
					}
					return nil
				},
				open:  func(uintptr) bool { calls = append(calls, "open"); return !test.busy },
				close: func() { calls = append(calls, "close") },
				empty: func() bool { calls = append(calls, "empty"); lost = test.loss; return true },
				set: func(block uintptr) bool {
					calls = append(calls, "set")
					published = block
					return !test.rejected
				},
			}
			outgoing := image
			if test.invalid {
				outgoing.Data = []byte("invalid")
			}
			result := clipboard.writePNG(1, outgoing)
			if result.Status == nativeui.EffectCompleted {
				t.Cleanup(func() { globalFree.Call(published) })
				replay := binaryClipboard{checkOwner: func(uintptr) error { return nil }, open: func(uintptr) bool { return true },
					close: func() {}, available: func() bool { return true }, get: func() uintptr { return published }}
				received := replay.readPNG(1)
				mustErrIf(t, received.Status != nativeui.EffectCompleted || !bytes.Equal(received.Clipboard.Image.Data, image.Data), "published block cannot be read: %+v", received)
			}
			if test.rejected {
				if size, _, _ := globalSize.Call(published); published == 0 || size != 0 {
					t.Fatal("a rejected write kept its global memory block")
				}
			}
			mustErrIf(t, result.Status != test.want || result.Clipboard != nil || !slices.Equal(calls, test.calls), "result %+v, calls %v", result, calls)
		})
	}
}

func TestBinaryClipboardServicesWithHiddenOrDestroyedOwner(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	class, _ := windows.UTF16PtrFromString("STATIC")
	create, destroy := user32.NewProc("CreateWindowExW"), user32.NewProc("DestroyWindow")
	hwnd, _, err := create.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal(err)
	}
	owner := hwnd
	defer func() {
		if owner != 0 {
			destroy.Call(owner)
		}
	}()
	services := Services(func(run func(uintptr)) { run(hwnd) }, func(func()) {})
	mustErrIf(t, services.ReadClipboardImage == nil || services.WriteClipboardImage == nil, "Windows PNG clipboard operations were not registered")
	if result := services.ReadClipboardImage(); result.Status != nativeui.EffectDenied || result.Clipboard != nil {
		t.Fatalf("read with a background owner: %+v", result)
	}
	if result := services.ReadClipboardFiles(); result.Status != nativeui.EffectDenied || result.Clipboard != nil {
		t.Fatalf("file read with a background owner: %+v", result)
	}
	if ok, _, err := destroy.Call(owner); ok == 0 {
		t.Fatal(err)
	}
	owner = 0
	if result := services.WriteClipboardImage(clipboardPNGFixture(t)); result.Status != nativeui.EffectUnsupported || result.Clipboard != nil {
		t.Fatalf("write with a destroyed owner: %+v", result)
	}
	docs := []files.Document{{Name: "note.txt", MediaType: "text/plain", Data: []byte("note")}}
	if result := services.WriteClipboardFiles(docs); result.Status != nativeui.EffectUnsupported || result.Clipboard != nil {
		t.Fatalf("file write with a destroyed owner: %+v", result)
	}
}
