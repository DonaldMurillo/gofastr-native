//go:build windows

package winhost

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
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
	if err := os.WriteFile(docPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	pick := files.PickBookmark{Title: "Pin report", Extensions: []string{".txt"}, MaxBytes: 1024}
	created := CreateBookmark(context.Background(), dataDir, docPath, pick)
	if created.Status != nativeui.EffectCompleted || created.GrantStatus != files.BookmarkActive || created.Bookmark == nil {
		t.Fatalf("CreateBookmark = %+v", created)
	}
	assertNoPathLeak(t, created, dataDir, docDir)
	bm := *created.Bookmark
	if err := bm.Validate(); err != nil || !strings.HasPrefix(bm.ID, "bm-") || bm.Name != "Report.TXT" || bm.Size != int64(len(initial)) {
		t.Fatalf("unexpected created bookmark: %+v (%v)", bm, err)
	}

	storePath := filepath.Join(dataDir, bookmarkStoreFileName)
	if err := privatefile.Check(storePath); err != nil {
		t.Fatalf("bookmark store DACL check failed: %v", err)
	}

	// List after creation (and simulate fresh process read from disk).
	listed := ListBookmarks(context.Background(), dataDir)
	assertNoPathLeak(t, listed, dataDir, docDir)
	if listed.Status != nativeui.EffectCompleted || listed.GrantStatus != "" || len(listed.Bookmarks) != 1 {
		t.Fatalf("ListBookmarks = %+v", listed)
	}
	if listed.Bookmarks[0].ID != bm.ID || listed.Bookmarks[0].Status != files.BookmarkActive || listed.Bookmarks[0].Size != int64(len(initial)) {
		t.Fatalf("listed bookmark = %+v", listed.Bookmarks[0])
	}

	// Reopen and verify streamed content.
	reopen := files.ReopenBookmark{BookmarkID: bm.ID, MaxBytes: 1024}
	reopened, body := runReopenTest(t, dataDir, reopen)
	assertNoPathLeak(t, reopened, dataDir, docDir)
	if reopened.Status != nativeui.EffectCompleted || reopened.GrantStatus != files.BookmarkActive || reopened.Bookmark == nil || body != initial {
		t.Fatalf("ReopenBookmark = %+v, body=%q", reopened, body)
	}

	// Update file in-place (preserves Windows FileIndex / VolumeSerial).
	updated := "version two updated payload with extra bytes"
	if err := os.WriteFile(docPath, []byte(updated), 0o600); err != nil {
		t.Fatal(err)
	}
	listed = ListBookmarks(context.Background(), dataDir)
	if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkActive || listed.Bookmarks[0].Size != int64(len(updated)) {
		t.Fatalf("ListBookmarks after in-place update = %+v", listed)
	}
	reopened, body = runReopenTest(t, dataDir, reopen)
	if reopened.Status != nativeui.EffectCompleted || reopened.Bookmark == nil || reopened.Bookmark.Size != int64(len(updated)) || body != updated {
		t.Fatalf("ReopenBookmark after in-place update = %+v, body=%q", reopened, body)
	}

	// Explicit forget removes entry and is idempotent.
	forgotten := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: bm.ID})
	assertNoPathLeak(t, forgotten, dataDir, docDir)
	if forgotten.Status != nativeui.EffectCompleted || forgotten.GrantStatus != files.BookmarkRevoked {
		t.Fatalf("ForgetBookmark = %+v", forgotten)
	}
	forgottenAgain := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: bm.ID})
	if forgottenAgain.Status != nativeui.EffectCompleted || forgottenAgain.GrantStatus != files.BookmarkRevoked {
		t.Fatalf("second ForgetBookmark = %+v", forgottenAgain)
	}
	listed = ListBookmarks(context.Background(), dataDir)
	if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
		t.Fatalf("ListBookmarks after forget = %+v", listed)
	}
	// Reopening forgotten bookmark reports expired.
	afterForget, _ := runReopenTest(t, dataDir, reopen)
	if afterForget.Status != nativeui.EffectFailed || afterForget.GrantStatus != files.BookmarkExpired {
		t.Fatalf("ReopenBookmark after forget = %+v", afterForget)
	}
}

func TestBookmarksEmptyFileAllowed(t *testing.T) {
	dataDir := t.TempDir()
	docPath := filepath.Join(t.TempDir(), "empty.txt")
	if err := os.WriteFile(docPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 16})
	if created.Status != nativeui.EffectCompleted || created.Bookmark == nil || created.Bookmark.Size != 0 {
		t.Fatalf("CreateBookmark empty file = %+v", created)
	}
	reopened, body := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 16})
	if reopened.Status != nativeui.EffectCompleted || body != "" || reopened.Bookmark == nil || reopened.Bookmark.Size != 0 {
		t.Fatalf("ReopenBookmark empty file = %+v, body=%q", reopened, body)
	}
}

func TestBookmarksDeletedAndReplacedFileExpired(t *testing.T) {
	t.Run("deleted file expires and prunes stale entry", func(t *testing.T) {
		dataDir := t.TempDir()
		docPath := filepath.Join(t.TempDir(), "gone.txt")
		if err := os.WriteFile(docPath, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
		created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
		if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
			t.Fatalf("CreateBookmark = %+v", created)
		}
		if err := os.Remove(docPath); err != nil {
			t.Fatal(err)
		}
		listed := ListBookmarks(context.Background(), dataDir)
		if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkExpired {
			t.Fatalf("ListBookmarks after delete = %+v", listed)
		}
		reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
		if reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired {
			t.Fatalf("ReopenBookmark after delete = %+v", reopened)
		}
		// Stale entry pruned on reopen.
		listed = ListBookmarks(context.Background(), dataDir)
		if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
			t.Fatalf("stale bookmark survived expired reopen: %+v", listed)
		}
	})

	t.Run("replaced with new file at same path fails closed as expired", func(t *testing.T) {
		dataDir := t.TempDir()
		dir := t.TempDir()
		docPath := filepath.Join(dir, "swap.txt")
		if err := os.WriteFile(docPath, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
		if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
			t.Fatalf("CreateBookmark = %+v", created)
		}
		// Keep a sibling file so the deleted MFT slot is not immediately reused.
		otherPath := filepath.Join(dir, "replacement.txt")
		if err := os.WriteFile(otherPath, []byte("swapped"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(docPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(otherPath, docPath); err != nil {
			t.Fatal(err)
		}
		listed := ListBookmarks(context.Background(), dataDir)
		if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkExpired {
			t.Fatalf("ListBookmarks after identity swap = %+v", listed)
		}
		reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
		if reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired {
			t.Fatalf("ReopenBookmark after identity swap = %+v", reopened)
		}
	})

	t.Run("replaced with directory fails closed as expired", func(t *testing.T) {
		dataDir := t.TempDir()
		docPath := filepath.Join(t.TempDir(), "doc.txt")
		if err := os.WriteFile(docPath, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
		if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
			t.Fatalf("CreateBookmark = %+v", created)
		}
		if err := os.Remove(docPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(docPath, 0o700); err != nil {
			t.Fatal(err)
		}
		listed := ListBookmarks(context.Background(), dataDir)
		if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkExpired {
			t.Fatalf("ListBookmarks after directory swap = %+v", listed)
		}
		reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
		if reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired {
			t.Fatalf("ReopenBookmark after directory swap = %+v", reopened)
		}
	})
}

func TestBookmarksPermissionRevokedReportsRevoked(t *testing.T) {
	dataDir := t.TempDir()
	docPath := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(docPath, []byte("confidential"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = privatefile.Harden(docPath, false) })

	created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
	if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
		t.Fatalf("CreateBookmark = %+v", created)
	}
	denyReadForCurrentUser(t, docPath)

	// Attempting to pick an unreadable file reports denied/revoked.
	deniedPick := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", MaxBytes: 64})
	if deniedPick.Status != nativeui.EffectDenied || deniedPick.GrantStatus != files.BookmarkRevoked {
		t.Fatalf("CreateBookmark on unreadable file = %+v", deniedPick)
	}

	// Listing reports revoked without reading bytes.
	listed := ListBookmarks(context.Background(), dataDir)
	if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 1 || listed.Bookmarks[0].Status != files.BookmarkRevoked {
		t.Fatalf("ListBookmarks after ACL deny = %+v", listed)
	}

	// Reopening reports denied/revoked and removes the stale entry.
	reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
	if reopened.Status != nativeui.EffectDenied || reopened.GrantStatus != files.BookmarkRevoked {
		t.Fatalf("ReopenBookmark after ACL deny = %+v", reopened)
	}
	listed = ListBookmarks(context.Background(), dataDir)
	if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != 0 {
		t.Fatalf("stale revoked bookmark survived reopen: %+v", listed)
	}
}

func TestBookmarksRefusesSymlinkReparsePointDirectoryAndNonRegular(t *testing.T) {
	dataDir := t.TempDir()
	work := t.TempDir()
	targetDir := filepath.Join(work, "target")
	if err := os.Mkdir(targetDir, 0o700); err != nil {
		t.Fatal(err)
	}
	realFile := filepath.Join(targetDir, "real.txt")
	if err := os.WriteFile(realFile, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Directory refused.
	if res := CreateBookmark(context.Background(), dataDir, targetDir, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("directory accepted: %+v", res)
	}
	// Non-regular device path refused.
	if res := CreateBookmark(context.Background(), dataDir, `\\.\NUL`, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("device path accepted: %+v", res)
	}
	// NTFS Alternate Data Stream refused.
	adsPath := realFile + ":ads"
	if err := os.WriteFile(adsPath, []byte("hidden"), 0o600); err == nil {
		if res := CreateBookmark(context.Background(), dataDir, adsPath, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
			t.Fatalf("NTFS ADS accepted: %+v", res)
		}
	}

	// NTFS junction (reparse point) refused without requiring admin privileges.
	junctionPath := filepath.Join(work, "junction")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", junctionPath, targetDir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J failed: %v (%s)", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(junctionPath) })
	if res := CreateBookmark(context.Background(), dataDir, junctionPath, files.PickBookmark{Title: "Pin", MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("directory junction accepted: %+v", res)
	}

	// Replacing a bookmarked file's parent directory with a junction fails closed as expired.
	parentDir := filepath.Join(work, "parent")
	if err := os.Mkdir(parentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pinnedFile := filepath.Join(parentDir, "real.txt")
	if err := os.WriteFile(pinnedFile, []byte("pinned"), 0o600); err != nil {
		t.Fatal(err)
	}
	created := CreateBookmark(context.Background(), dataDir, pinnedFile, files.PickBookmark{Title: "Pin", MaxBytes: 64})
	if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
		t.Fatalf("CreateBookmark = %+v", created)
	}
	if err := os.RemoveAll(parentDir); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", parentDir, targetDir).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J replacement failed: %v (%s)", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(parentDir) })
	reopened, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
	if reopened.Status != nativeui.EffectFailed || reopened.GrantStatus != files.BookmarkExpired {
		t.Fatalf("reopen through swapped parent junction succeeded: %+v", reopened)
	}

	// File symlink refused when symlink creation is permitted by host policy.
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
	if err := os.WriteFile(realFile, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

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
			tamperedEntry := storedBookmark{
				ID:          testBookmarkID,
				Path:        tc.path,
				Name:        "doc.txt",
				MediaType:   "text/plain",
				Size:        2,
				HasIdentity: true,
			}
			if err := validateStoredBookmark(tamperedEntry); err == nil {
				t.Fatalf("validateStoredBookmark(%q) = nil; want error", tc.path)
			}

			// PickBookmark (CreateBookmark) must reject before CreateFile.
			dataDir := t.TempDir()
			createFilePaths = nil
			res := CreateBookmark(context.Background(), dataDir, tc.path, files.PickBookmark{Title: "Pin", MaxBytes: 64})
			if res.Status != nativeui.EffectFailed {
				t.Fatalf("CreateBookmark(%q) = %+v, want failed", tc.path, res)
			}
			if len(createFilePaths) != 0 {
				t.Fatalf("CreateBookmark(%q) called CreateFile: %v", tc.path, createFilePaths)
			}

			// ReopenBookmark and ListBookmarks on tampered document_bookmarks.json must reject before CreateFile on the target path.
			rawStore, err := json.Marshal(bookmarkStoreFile{Version: 1, Bookmarks: []storedBookmark{tamperedEntry}})
			if err != nil {
				t.Fatal(err)
			}
			storePath := filepath.Join(dataDir, bookmarkStoreFileName)
			if err := os.WriteFile(storePath, rawStore, 0o600); err != nil {
				t.Fatal(err)
			}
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

	// Picker inputs starting with \\?\, containing ADS colons, or naming reserved DOS devices
	// must also be rejected before CreateFile even when pointing at a real directory/file.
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
		if len(createFilePaths) != 0 {
			t.Fatalf("CreateBookmark(%q) called CreateFile: %v", p, createFilePaths)
		}
	}

	// Valid canonical local drive path succeeds and stores a canonical \\?\<Drive>:\... path.
	dataDir := t.TempDir()
	created := CreateBookmark(context.Background(), dataDir, realFile, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
	if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
		t.Fatalf("CreateBookmark valid file = %+v", created)
	}
	reopened, body := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 64})
	if reopened.Status != nativeui.EffectCompleted || body != "ok" {
		t.Fatalf("ReopenBookmark valid file = %+v body=%q", reopened, body)
	}
}

func TestBookmarksOversizedExtensionAndForgedIDs(t *testing.T) {
	dataDir := t.TempDir()
	docDir := t.TempDir()
	docPath := filepath.Join(docDir, "note.txt")
	if err := os.WriteFile(docPath, []byte("1234567890"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Oversized pick refused.
	if res := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 5}); res.Status != nativeui.EffectFailed {
		t.Fatalf("oversized pick accepted: %+v", res)
	}
	// Extension mismatch refused.
	if res := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".pdf"}, MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("extension mismatch accepted: %+v", res)
	}
	// Valid pick succeeds.
	created := CreateBookmark(context.Background(), dataDir, docPath, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
	if created.Status != nativeui.EffectCompleted || created.Bookmark == nil {
		t.Fatalf("valid pick failed: %+v", created)
	}

	// Reopen with smaller MaxBytes fails WITHOUT removing the valid bookmark.
	tooBig, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 5})
	if tooBig.Status != nativeui.EffectFailed || tooBig.GrantStatus != "" {
		t.Fatalf("oversized reopen = %+v, want failed without grant revocation", tooBig)
	}
	okReopen, body := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: created.Bookmark.ID, MaxBytes: 10})
	if okReopen.Status != nativeui.EffectCompleted || body != "1234567890" {
		t.Fatalf("reopen after oversized attempt failed: %+v body=%q", okReopen, body)
	}

	// Forged / malformed IDs rejected.
	for _, badID := range []string{"", "../secret", `C:\Windows\win.ini`, "UPPER", "bm/123"} {
		res, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: badID, MaxBytes: 64})
		if res.Status != nativeui.EffectFailed || res.GrantStatus != "" {
			t.Fatalf("malformed reopen ID %q = %+v", badID, res)
		}
		if res := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: badID}); res.Status != nativeui.EffectFailed {
			t.Fatalf("malformed forget ID %q = %+v", badID, res)
		}
	}
	// Valid-format unknown ID reports expired on reopen.
	unknown, _ := runReopenTest(t, dataDir, files.ReopenBookmark{BookmarkID: "bm-00000000000000000000000000000000", MaxBytes: 64})
	if unknown.Status != nativeui.EffectFailed || unknown.GrantStatus != files.BookmarkExpired {
		t.Fatalf("unknown bookmark reopen = %+v", unknown)
	}
}

func TestBookmarksCorruptStoreFailsClosed(t *testing.T) {
	docPath := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(docPath, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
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
			if err := os.WriteFile(storePath, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if CanAddBookmark(dataDir) {
				t.Fatal("CanAddBookmark returned true on corrupt store")
			}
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
			// Corrupt store file must not be overwritten.
			after, err := os.ReadFile(storePath)
			if err != nil || string(after) != content {
				t.Fatalf("corrupt store file was modified: err=%v len=%d", err, len(after))
			}
		})
	}
}

func TestBookmarksBoundedCapacityAndConcurrency(t *testing.T) {
	dataDir := t.TempDir()
	docDir := t.TempDir()
	var ids []string
	for i := range files.MaxBookmarks {
		p := filepath.Join(docDir, fmt.Sprintf("doc-%02d.txt", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("body-%02d", i)), 0o600); err != nil {
			t.Fatal(err)
		}
		res := CreateBookmark(context.Background(), dataDir, p, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64})
		if res.Status != nativeui.EffectCompleted || res.Bookmark == nil {
			t.Fatalf("CreateBookmark %d = %+v", i, res)
		}
		ids = append(ids, res.Bookmark.ID)
	}
	if CanAddBookmark(dataDir) {
		t.Fatal("CanAddBookmark returned true at MaxBookmarks")
	}
	extra := filepath.Join(docDir, "extra.txt")
	if err := os.WriteFile(extra, []byte("extra"), 0o600); err != nil {
		t.Fatal(err)
	}
	if res := CreateBookmark(context.Background(), dataDir, extra, files.PickBookmark{Title: "Pin", Extensions: []string{".txt"}, MaxBytes: 64}); res.Status != nativeui.EffectFailed {
		t.Fatalf("33rd bookmark accepted: %+v", res)
	}
	listed := ListBookmarks(context.Background(), dataDir)
	if listed.Status != nativeui.EffectCompleted || len(listed.Bookmarks) != files.MaxBookmarks {
		t.Fatalf("existing bookmarks not preserved: len=%d status=%q", len(listed.Bookmarks), listed.Status)
	}

	// Forgetting one frees a slot.
	if res := ForgetBookmark(context.Background(), dataDir, files.ForgetBookmark{BookmarkID: ids[0]}); res.Status != nativeui.EffectCompleted {
		t.Fatalf("ForgetBookmark = %+v", res)
	}
	if !CanAddBookmark(dataDir) {
		t.Fatal("CanAddBookmark false after freeing a slot")
	}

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
	if finalList.Status != nativeui.EffectCompleted || len(finalList.Bookmarks) > files.MaxBookmarks {
		t.Fatalf("concurrent operations corrupted store: status=%q len=%d", finalList.Status, len(finalList.Bookmarks))
	}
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
	if h == nil {
		t.Fatalf("completed reopen did not publish a handle: %+v", res)
	}
	r, err := h.Open()
	if err != nil {
		_ = h.Close()
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	_ = r.Close()
	_ = h.Close()
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(scratchDir); err != nil || len(entries) != 0 {
		t.Fatalf("closed reopen handle left scratch files: %v (%v)", entries, err)
	}
	return res, string(data)
}

func assertNoPathLeak(t *testing.T, res nativeui.FileResult, dirs ...string) {
	t.Helper()
	wire, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ToLower(string(wire))
	for _, dir := range dirs {
		if dir != "" && strings.Contains(text, strings.ToLower(dir)) {
			t.Fatalf("OS path leaked on wire: %s", wire)
		}
	}
	if strings.Contains(text, `\\`) || strings.Contains(text, `:\`) {
		t.Fatalf("Windows path separator leaked on wire: %s", wire)
	}
}

func denyReadForCurrentUser(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// Deny read data while keeping write-DAC permission so Cleanup can restore it.
	sd, err := windows.SecurityDescriptorFromString("D:P(D;;FR;;;" + user.User.Sid.String() + ")(A;;WD;;;" + user.User.Sid.String() + ")(A;;FA;;;SY)(A;;FA;;;BA)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
}
