package winhost

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func mustErr(tb testing.TB, err error) {
	tb.Helper()
	if err != nil {
		tb.Fatal(err)
	}
}

func mustErrf(tb testing.TB, err error, format string, args ...any) {
	tb.Helper()
	if err != nil {
		tb.Fatalf(format+": %v", append(args, err)...)
	}
}

func mustErrIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Fatal(format)
		}
		tb.Fatalf(format, args...)
	}
}

func mustErrLogIf(tb testing.TB, bad bool, format string, args ...any) {
	tb.Helper()
	if bad {
		if len(args) == 0 {
			tb.Error(format)
		} else {
			tb.Errorf(format, args...)
		}
	}
}

func writeFolderFixture(t *testing.T, root string, tree map[string][]byte) {
	t.Helper()
	for rel, content := range tree {
		full := filepath.Join(root, filepath.FromSlash(rel))
		mustErr(t, os.MkdirAll(filepath.Dir(full), 0o700))
		mustErr(t, os.WriteFile(full, content, 0o600))
	}
}

func readHandles(t *testing.T, handles []*files.Handle) ([]string, map[string][]byte) {
	t.Helper()
	names := make([]string, 0, len(handles))
	data := make(map[string][]byte, len(handles))
	for _, handle := range handles {
		info := handle.Info()
		names = append(names, info.Name)
		reader, err := handle.Open()
		if err != nil {
			t.Fatalf("open %q: %v", info.Name, err)
		}
		raw, err := io.ReadAll(reader)
		reader.Close()
		if err != nil {
			t.Fatalf("read %q: %v", info.Name, err)
		}
		mustErrIf(t, int64(len(raw)) != info.Size, "%q size mismatch: info=%d, read=%d", info.Name, info.Size, len(raw))
		data[info.Name] = raw
	}
	return names, data
}

func TestTransferFolderImportFlatAndExtensionFilter(t *testing.T) {
	root, scratch := t.TempDir(), t.TempDir()
	chunked := bytes.Repeat([]byte("0123456789abcdef"), (filebridge.ChunkSize/16)+10)
	writeFolderFixture(t, root, map[string][]byte{
		"zeta.TXT":           []byte("last"),
		"alpha.txt":          []byte("first"),
		"empty.txt":          {},
		"chunked.txt":        chunked,
		"ignored.bin":        bytes.Repeat([]byte("x"), 200000),
		"sub/nested.txt":     []byte("skip in flat mode"),
		"sub/deeper/bad.txt": []byte("skip in flat mode"),
	})
	pick := files.FolderPick{
		Title: "Import texts", Extensions: []string{".txt"},
		MaxFiles: 4, MaxBytes: int64(len(chunked)), MaxTotalBytes: int64(len(chunked)) + 64,
		Recursive: false,
	}
	id := t.Name()
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
	defer filebridge.Release(id)
	if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectCompleted {
		t.Fatalf("flat folder import status = %q, want completed", status)
	}
	handles := transfer.BorrowMultiImport()
	mustErrIf(t, !transfer.SettleMultiImport(id), "failed to settle completed folder import")
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()
	mustErr(t, os.RemoveAll(root))
	names, data := readHandles(t, handles)
	wantOrder := []string{"alpha.txt", "chunked.txt", "empty.txt", "zeta.TXT"}
	mustErrIf(t, !slices.Equal(names, wantOrder), "imported names = %v, want %v", names, wantOrder)
	mustErrIf(t, string(data["alpha.txt"]) != "first" || string(data["zeta.TXT"]) != "last" || len(data["empty.txt"]) != 0 || !bytes.Equal(data["chunked.txt"], chunked),
		"unexpected imported bytes")
	for _, h := range handles {
		h.Close()
	}
	if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived Close: %v, %v", entries, err)
	}
}

func TestTransferFolderImportRecursiveBoundedDepthAndDeterministicOrder(t *testing.T) {
	root, scratch := t.TempDir(), t.TempDir()
	writeFolderFixture(t, root, map[string][]byte{
		"root.txt":               []byte("d0"),
		"b/file.txt":             []byte("d1b"),
		"a/file.txt":             []byte("d1a"),
		"a/b/file.txt":           []byte("d2"),
		"a/b/c/file.txt":         []byte("d3"),
		"a/b/c/d/file.txt":       []byte("d4"),
		"a/b/c/d/e/too_deep.txt": []byte("d5-excluded"),
		"a/b/c/d/e/f/deeper.txt": []byte("d6-excluded"),
		"a/b/c/d/ignored.log":    []byte("ignored"),
	})
	pick := files.FolderPick{Title: "Import tree", Extensions: []string{".txt"}, MaxFiles: 10, MaxBytes: 64, MaxTotalBytes: 256, Recursive: true}
	id := t.Name()
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
	defer filebridge.Release(id)
	if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectCompleted {
		t.Fatalf("recursive folder import status = %q, want completed", status)
	}
	handles := transfer.BorrowMultiImport()
	mustErrIf(t, !transfer.SettleMultiImport(id), "failed to settle recursive folder import")
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()
	names, data := readHandles(t, handles)
	want := []string{"a/b/c/d/file.txt", "a/b/c/file.txt", "a/b/file.txt", "a/file.txt", "b/file.txt", "root.txt"}
	mustErrIf(t, !slices.Equal(names, want), "recursive names = %v, want %v", names, want)
	if string(data["a/b/c/d/file.txt"]) != "d4" || string(data["root.txt"]) != "d0" {
		t.Fatalf("unexpected recursive content: %q, %q", data["a/b/c/d/file.txt"], data["root.txt"])
	}
}

func TestTransferFolderImportRejectsEmptyAndOverLimitWhole(t *testing.T) {
	cases := []struct {
		name      string
		tree      map[string][]byte
		recursive bool
		pick      files.FolderPick
	}{
		{name: "empty folder", tree: nil, pick: files.FolderPick{Title: "Import", MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16}},
		{
			name: "zero matching extensions",
			tree: map[string][]byte{"a.bin": []byte("12"), "b.log": []byte("34")},
			pick: files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16},
		},
		{
			name: "only subdirectories in flat mode",
			tree: map[string][]byte{"sub/a.txt": []byte("12")},
			pick: files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16},
		},
		{
			name: "over max files",
			tree: map[string][]byte{"a.txt": []byte("1"), "b.txt": []byte("2"), "c.txt": []byte("3")},
			pick: files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 8, MaxTotalBytes: 16},
		},
		{
			name: "over per-file bytes",
			tree: map[string][]byte{"a.txt": []byte("1234"), "b.txt": []byte("12345")},
			pick: files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 4, MaxTotalBytes: 16},
		},
		{
			name: "over combined total bytes",
			tree: map[string][]byte{"a.txt": []byte("1234"), "b.txt": []byte("1234"), "c.txt": []byte("12")},
			pick: files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 4, MaxTotalBytes: 8},
		},
		{name: "file path instead of folder", tree: map[string][]byte{"only.txt": []byte("12")}, pick: files.FolderPick{Title: "Import", MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, scratch := t.TempDir(), t.TempDir()
			writeFolderFixture(t, root, tc.tree)
			target := root
			if tc.name == "file path instead of folder" {
				target = filepath.Join(root, "only.txt")
			}
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, tc.pick.MaxFiles, tc.pick.MaxBytes, tc.pick.MaxTotalBytes, tc.pick.Accept)
			defer filebridge.Release(id)
			if status := TransferFolderImport(id, target, scratch, tc.pick); status != nativeui.EffectFailed {
				t.Fatalf("status = %q, want failed", status)
			}
			if handles := transfer.BorrowMultiImport(); handles != nil {
				t.Fatalf("rejected folder published %d handles", len(handles))
			}
			if err := filebridge.FinishMultiImport(id); err == nil {
				t.Fatal("FinishMultiImport succeeded after rejected folder import")
			}
			if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
				t.Fatalf("rejected folder left scratch files: %v, %v", entries, err)
			}
		})
	}
}

type fakeFileInfo struct {
	name string
	size int64
	mode fs.FileMode
}

func (f fakeFileInfo) Name() string { return f.name }

func (f fakeFileInfo) Size() int64 { return f.size }

func (f fakeFileInfo) Mode() fs.FileMode { return f.mode }

func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }

func (f fakeFileInfo) IsDir() bool { return f.mode.IsDir() }

func (f fakeFileInfo) Sys() any { return nil }

func TestTransferFolderImportRefusesSymlinksReparseCyclesAndNonRegular(t *testing.T) {
	pick := files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true}
	t.Run("os symlink if supported", func(t *testing.T) {
		root, outside, scratch := t.TempDir(), t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{"ok.txt": []byte("ok")})
		secret := filepath.Join(outside, "secret.txt")
		mustErr(t, os.WriteFile(secret, []byte("secret"), 0o600))
		if err := os.Symlink(secret, filepath.Join(root, "link.txt")); err != nil {
			t.Skipf("OS symlinks unavailable in this environment: %v", err)
		}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectFailed {
			t.Fatalf("symlink folder status = %q, want failed", status)
		}
		mustErrIf(t, transfer.BorrowMultiImport() != nil, "symlink folder published handles")
	})
	for _, tc := range []struct {
		name      string
		recursive bool
		setup     func(folderFS) folderFS
		want      nativeui.EffectStatus
	}{
		{
			name: "root symlink",
			setup: func(base folderFS) folderFS {
				base.reparse = func(os.FileInfo) bool { return true }
				return base
			},
			want: nativeui.EffectFailed,
		},
		{
			name: "file symlink",
			setup: func(base folderFS) folderFS {
				base.lstat = func(dir *folderDir, name string) (os.FileInfo, error) {
					if name == "b.txt" {
						return fakeFileInfo{name: "b.txt", size: 3, mode: os.ModeSymlink}, nil
					}
					return dir.lstat(name)
				}
				return base
			},
			want: nativeui.EffectFailed,
		},
		{
			name: "directory reparse point in flat mode",
			setup: func(base folderFS) folderFS {
				base.reparse = func(info os.FileInfo) bool { return info.Name() == "sub" }
				return base
			},
			want: nativeui.EffectFailed,
		},
		{
			name:      "directory cycle",
			recursive: true,
			setup: func(base folderFS) folderFS {
				base.sameFile = func(a, b os.FileInfo) bool {
					if a.IsDir() && b.Name() == "sub" {
						return true
					}
					return os.SameFile(a, b)
				}
				return base
			},
			want: nativeui.EffectFailed,
		},
		{
			name: "non-regular named pipe",
			setup: func(base folderFS) folderFS {
				base.lstat = func(dir *folderDir, name string) (os.FileInfo, error) {
					if name == "b.txt" {
						return fakeFileInfo{name: "b.txt", mode: os.ModeNamedPipe}, nil
					}
					return dir.lstat(name)
				}
				return base
			},
			want: nativeui.EffectFailed,
		},
		{
			name: "permission denied",
			setup: func(base folderFS) folderFS {
				base.open = func(dir *folderDir, name string) (*os.File, error) {
					if name == "b.txt" {
						return nil, os.ErrPermission
					}
					return dir.openSource(name)
				}
				return base
			},
			want: nativeui.EffectDenied,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, scratch := t.TempDir(), t.TempDir()
			writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("aaa"), "b.txt": []byte("bbb"), "sub/c.txt": []byte("ccc")})
			p := pick
			p.Recursive = tc.recursive
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, p.MaxFiles, p.MaxBytes, p.MaxTotalBytes, p.Accept)
			defer filebridge.Release(id)
			fs := tc.setup(defaultFolderFS())
			if status := transferFolderImport(id, root, scratch, p, fs); status != tc.want {
				t.Fatalf("status = %q, want %q", status, tc.want)
			}
			mustErrIf(t, transfer.BorrowMultiImport() != nil, "refused folder published handles")
			if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
				t.Fatalf("refused folder left scratch files before Release: %v, %v", entries, err)
			}
		})
	}
}

func TestTransferFolderImportMidCopyRollbackAndCancellation(t *testing.T) {
	pick := files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16}
	t.Run("mid-copy growth rolls back first snapshot immediately", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("1234"), "b.txt": []byte("5678")})
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
			if err := pick.Accept(name, mediaType); err != nil {
				return err
			}
			if name == "b.txt" {
				if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("56789"), 0o600); err != nil {
					return err
				}
			}
			return nil
		})
		defer filebridge.Release(id)
		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectFailed {
			t.Fatalf("mid-copy growth status = %q, want failed", status)
		}
		mustErrIf(t, transfer.BorrowMultiImport() != nil, "failed mid-copy folder published handles")
		if filebridge.Check(id) != nil {
			t.Fatalf("mid-copy failure falsely cancelled transfer context: %v", filebridge.Check(id))
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("earlier snapshot survived mid-copy rollback: %v, %v", entries, err)
		}
	})
	t.Run("mid-copy symlink swap rolls back first snapshot", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("1234"), "b.txt": []byte("5678")})
		id := t.Name()
		fs := defaultFolderFS()
		lstatCalls := 0
		fs.lstat = func(dir *folderDir, name string) (os.FileInfo, error) {
			if name == "b.txt" {
				lstatCalls++
				if lstatCalls >= 2 {
					return fakeFileInfo{name: "b.txt", size: 4, mode: os.ModeSymlink}, nil
				}
			}
			return dir.lstat(name)
		}
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		if status := transferFolderImport(id, root, scratch, pick, fs); status != nativeui.EffectFailed {
			t.Fatalf("symlink swap status = %q, want failed", status)
		}
		mustErrIf(t, transfer.BorrowMultiImport() != nil, "symlink swap published handles")
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("earlier snapshot survived symlink swap rollback: %v, %v", entries, err)
		}
	})
	t.Run("mid-copy cancellation rolls back earlier snapshot", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("1234"), "b.txt": []byte("5678")})
		id := t.Name()
		reachedB := false
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
			if err := pick.Accept(name, mediaType); err != nil {
				return err
			}
			if name == "b.txt" {
				reachedB = true
				filebridge.Cancel(id)
			}
			return nil
		})
		defer filebridge.Release(id)
		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectCancelled || !reachedB {
			t.Fatalf("mid-copy cancel status = %q, reachedB = %t", status, reachedB)
		}
		mustErrIf(t, transfer.BorrowMultiImport() != nil, "cancelled folder published handles")
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("earlier snapshot survived cancellation: %v, %v", entries, err)
		}
	})
	t.Run("owner release mid-copy revokes everything", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			root, scratch := t.TempDir(), t.TempDir()
			writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("1234"), "b.txt": []byte("5678")})
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
				if name == "b.txt" {
					filebridge.Release(id)
				}
				return pick.Accept(name, mediaType)
			})
			defer filebridge.Release(id)
			if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectCancelled {
				t.Fatalf("owner release status = %q, want cancelled", status)
			}
			mustErrIf(t, transfer.BorrowMultiImport() != nil, "released folder published handles")
			synctest.Wait()
			if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
				t.Fatalf("earlier snapshot survived owner release: %v, %v", entries, err)
			}
		})
	})
	t.Run("cancelled before scan opens nothing", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		id := t.Name()
		filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		filebridge.Cancel(id)
		defer filebridge.Release(id)
		fs := defaultFolderFS()
		fs.openRoot = func(string) (*folderDir, error) {
			t.Fatal("root opened after cancellation")
			return nil, errors.New("unexpected")
		}
		if status := transferFolderImport(id, root, scratch, pick, fs); status != nativeui.EffectCancelled {
			t.Fatalf("pre-cancelled status = %q, want cancelled", status)
		}
	})
}

func TestTransferFolderImportRejectsReplacedSource(t *testing.T) {
	pick := files.FolderPick{Title: "Import", MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16, Recursive: true}
	for _, tc := range []struct {
		name     string
		replaced string
	}{
		{"directory with same leaf", "sub"},
		{"directory link", "sub"},
		{"file with same size", "sub/b.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, outside, scratch := t.TempDir(), t.TempDir(), t.TempDir()
			writeFolderFixture(t, root, map[string][]byte{"a.txt": []byte("first"), "sub/b.txt": []byte("old")})
			rel := filepath.FromSlash(tc.replaced)
			target, replacement := filepath.Join(root, rel), filepath.Join(outside, rel)
			switch tc.name {
			case "directory with same leaf":
				if err := os.Mkdir(replacement, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(filepath.Join(target, "b.txt"), filepath.Join(replacement, "b.txt")); err != nil {
					t.Fatal(err)
				}
			case "directory link":
				writeFolderFixture(t, outside, map[string][]byte{"linked/b.txt": []byte("new")})
				if err := os.Symlink(filepath.Join(outside, "linked"), replacement); err != nil {
					t.Skipf("OS symlinks unavailable: %v", err)
				}
			default:
				writeFolderFixture(t, outside, map[string][]byte{"sub/b.txt": []byte("new")})
			}
			id := t.Name()
			swapped := false
			transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
				if name == "a.txt" {
					mustErr(t, os.Rename(target, filepath.Join(outside, "original")))
					mustErr(t, os.Rename(replacement, target))
					swapped = true
				}
				return pick.Accept(name, mediaType)
			})
			defer filebridge.Release(id)
			if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectFailed || !swapped {
				t.Errorf("replaced source status = %q, swapped = %t, want failed after swap", status, swapped)
			}
			mustErrLogIf(t, transfer.BorrowMultiImport() != nil || transfer.SettleMultiImport(id), "replaced source published handles")
			if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
				t.Errorf("replaced source left scratch files: %v, %v", entries, err)
			}
		})
	}
}

func TestScanFolderBoundsDirectoryEnumeration(t *testing.T) {
	pick := files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16}
	for _, tc := range []struct {
		name      string
		available int
		cancel    bool
		wantRead  int
		wantVisit int
		wantErr   error
	}{
		{"exact budget", maxFolderEntriesVisited, false, maxFolderEntriesVisited, maxFolderEntriesVisited, nil},
		{"exhausted", maxFolderEntriesVisited * 2, false, maxFolderEntriesVisited + 1, maxFolderEntriesVisited, errTooManyEntries},
		{"cancel during read", maxFolderEntriesVisited * 2, true, 2 * folderReadBatchSize, folderReadBatchSize, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := t.Name()
			filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
			defer filebridge.Release(id)
			fs := defaultFolderFS()
			root, err := fs.openRoot(t.TempDir())
			mustErr(t, err)
			defer root.Close()
			rootInfo, err := root.Stat()
			mustErr(t, err)
			reads, enumerated, visited := 0, 0, 0
			fs.readDir = func(_ *folderDir, n int) ([]string, error) {
				mustErrIf(t, n <= 0 || n > folderReadBatchSize, "requested %d directory names, want 1 to %d", n, folderReadBatchSize)
				if enumerated == tc.available {
					return nil, io.EOF
				}
				reads++
				mustErrIf(t, reads > 2 && tc.cancel, "directory read continued after cancellation")
				names := slices.Repeat([]string{"ignored.bin"}, min(n, tc.available-enumerated))
				if reads == 1 {
					names[0] = "first.txt"
				}
				enumerated += len(names)
				if reads == 2 && tc.cancel {
					filebridge.Cancel(id)
				}
				return names, nil
			}
			fs.lstat = func(_ *folderDir, name string) (os.FileInfo, error) {
				visited++
				return fakeFileInfo{name: name}, nil
			}
			entries, err := scanFolder(id, root, rootInfo, pick, fs)
			mustErrIf(t, !errors.Is(err, tc.wantErr), "scan error = %v, want %v", err, tc.wantErr)
			mustErrLogIf(t, enumerated != tc.wantRead || visited != tc.wantVisit, "names read = %d, entries visited = %d, want %d and %d", enumerated, visited, tc.wantRead, tc.wantVisit)
			mustErrLogIf(t, tc.wantErr == nil && (len(entries) != 1 || entries[0].relName != "first.txt"), "accepted entries = %v, want first.txt", entries)
		})
	}
}

func TestValidShareFilenames(t *testing.T) {
	for _, want := range []struct {
		valid bool
		names []string
	}{
		{true, []string{"summary.txt", "Plan 1.PDF", ".env", "com10.txt", "auxiliary.txt", "Caf\u00e9.txt"}},
		{false, []string{"", ".", "..", "../a.txt", "..\\a.txt", "C:a.txt", "<a>", "a|b", "a?", "a*", "a\"b", "a\x00b", "a\nb", "a\xff",
			" leading.txt", "trailing.txt ", "trailing.", "CON", "prn.txt", "Aux .txt", "nul.pdf", "conin$", "ConOut$.csv",
			"COM1", "lpt9.txt", "LPT\u00b9.dat", "COM\u00b2.txt", "lpt\u00b3"}},
	} {
		for _, name := range want.names {
			mustErrLogIf(t, validShareFilenames([]files.Document{{Name: name}}) != want.valid, "validShareFilenames(%q) != %t", name, want.valid)
		}
	}
}

func TestShareFilesPruneExpiredCopies(t *testing.T) {
	temp := t.TempDir()
	doc := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("test")}
	old, _, err := stageShareFiles(temp, []files.Document{doc})
	mustErr(t, err)
	root := old.root.Name()
	expired := filepath.Join(root, old.name)
	old.unpin()
	old.root.Close()
	unrelated := filepath.Join(root, "unrelated")
	mustErr(t, os.Mkdir(unrelated, 0700))
	then := time.Now().Add(-2 * shareFileLifetime)
	for _, dir := range []string{expired, unrelated} {
		mustErr(t, os.Chtimes(dir, then, then))
	}
	staged, paths, err := stageShareFiles(temp, []files.Document{doc})
	mustErr(t, err)
	if _, err := os.Stat(expired); !os.IsNotExist(err) {
		t.Fatalf("staging left expired copies: %v", err)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("staging pruned an unrelated directory: %v", err)
	}
	mustErr(t, os.Chtimes(filepath.Join(root, staged.name), then, then))
	retireStagedShare(staged, true)
	pruneStagedShares(staged.root, time.Now())
	got, err := os.ReadFile(paths[0])
	mustErrIf(t, err != nil || string(got) != "test", "handoff did not retain the staged file: %q, %v", got, err)
	pruneStagedShares(staged.root, time.Now().Add(2*shareFileLifetime))
	if _, err := os.Stat(filepath.Join(staged.root.Name(), staged.name)); !os.IsNotExist(err) {
		t.Fatalf("expired copies remained: %v", err)
	}
}

func TestShareFilesRemoveCancelledAndPartiallyStagedCopies(t *testing.T) {
	temp := t.TempDir()
	doc := files.Document{Name: "note.txt", MediaType: "text/plain", Data: []byte("test")}
	staged, _, err := stageShareFiles(temp, []files.Document{doc})
	mustErr(t, err)
	retireStagedShare(staged, false)
	if _, err := os.Stat(filepath.Join(staged.root.Name(), staged.name)); !os.IsNotExist(err) {
		t.Fatalf("cancelled share left a staged directory: %v", err)
	}
	_, _, err = stageShareFiles(temp, []files.Document{doc, {Name: ""}})
	mustErrIf(t, err == nil, "expected the second staging write to fail")
	entries, err := os.ReadDir(staged.root.Name())
	mustErrIf(t, err != nil || len(entries) != 0, "partially staged share remained: %v, %v", entries, err)
}

func TestSharePollsForAnObservedOutcome(t *testing.T) {
	start := time.Unix(0, 0)
	t.Run("no data request", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start}
		if status := s.poll(start.Add(shareDataDeadline-time.Millisecond), 1); status != "" {
			t.Fatalf("share ended before the data deadline with %q", status)
		}
		if status := s.poll(start.Add(shareDataDeadline), 1); status != nativeui.EffectFailed {
			t.Fatalf("no data request reported %q", status)
		}
	})
	t.Run("cancellation", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true, hasCancelEvent: true}
		if status := s.poll(start.Add(time.Second), 2); status != "" {
			t.Fatalf("share ended early with %q", status)
		}
		s.observe(nativeui.EffectCancelled)
		s.observe(nativeui.EffectCompleted)
		if status := s.poll(start.Add(2*time.Second), 1); status != nativeui.EffectCancelled {
			t.Fatalf("cancellation reported %q", status)
		}
	})
	t.Run("no cancellation event", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true}
		if status := s.poll(start, 1); status != nativeui.EffectCompleted {
			t.Fatalf("handoff without a cancel event reported %q", status)
		}
	})
	t.Run("no ending event", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true, hasCancelEvent: true}
		if status := s.poll(start.Add(shareChooserDeadline-time.Millisecond), 2); status != "" {
			t.Fatalf("share ended before the chooser deadline with %q", status)
		}
		if status := s.poll(start.Add(shareChooserDeadline), 2); status != nativeui.EffectCompleted {
			t.Fatalf("handed-off data reported %q", status)
		}
	})
	t.Run("owner regains focus", func(t *testing.T) {
		s := shareSettlement{owner: 1, started: start, handedOff: true, hasCancelEvent: true}
		s.poll(start.Add(time.Second), 2)
		returned := start.Add(2 * time.Second)
		if status := s.poll(returned, 1); status != "" {
			t.Fatalf("share ended before the event grace period with %q", status)
		}
		if status := s.poll(returned.Add(shareReturnGrace-time.Millisecond), 2); status != "" {
			t.Fatalf("share ended after focus left again with %q", status)
		}
		returned = returned.Add(time.Second)
		if status := s.poll(returned, 1); status != "" {
			t.Fatalf("share reused the old focus return with %q", status)
		}
		if status := s.poll(returned.Add(shareReturnGrace), 1); status != nativeui.EffectCompleted {
			t.Fatalf("handed-off data reported %q", status)
		}
	})
}

func TestDecodeClipboardText(t *testing.T) {
	for _, text := range []string{"", "café 🎵\r\n\t\ufffd", strings.Repeat("a", sharing.MaxTextBytes), strings.Repeat("🎵", sharing.MaxTextBytes/4)} {
		data := append(utf16.Encode([]rune(text)), 0, 0xffff)
		if got, err := decodeClipboardText(data); got != text || err != nil {
			t.Fatalf("clipboard of %d bytes decoded to %d bytes, %v", len(text), len(got), err)
		}
	}
	for _, test := range []struct {
		data []uint16
		err  error
	}{
		{[]uint16{'a'}, errClipboardInvalid},
		{[]uint16{0xdd1e, 0}, errClipboardInvalid},
		{[]uint16{0xd834, 'a', 0}, errClipboardInvalid},
		{append(utf16.Encode([]rune(strings.Repeat("é", sharing.MaxTextBytes/2+1))), 0), errClipboardTooLong},
		{utf16.Encode([]rune(strings.Repeat("a", sharing.MaxTextBytes+1))), errClipboardTooLong},
	} {
		if got, err := decodeClipboardText(test.data); got != "" || err != test.err {
			t.Fatalf("malformed clipboard of %d units returned %d bytes, %v", len(test.data), len(got), err)
		}
	}
}

func TestValidatePDFDocument(t *testing.T) {
	valid := files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
	mustErr(t, validatePDFDocument(&valid))
	tooLarge := make([]byte, files.MaxBytes+1)
	copy(tooLarge, valid.Data)
	for _, test := range []struct {
		name string
		file *files.Document
	}{
		{"missing", nil},
		{"invalid name", &files.Document{Name: "bad/sample.pdf", MediaType: valid.MediaType, Data: valid.Data}},
		{"wrong media type", &files.Document{Name: valid.Name, MediaType: "image/png", Data: valid.Data}},
		{"wrong signature", &files.Document{Name: valid.Name, MediaType: valid.MediaType, Data: []byte("not PDF")}},
		{"oversize", &files.Document{Name: valid.Name, MediaType: valid.MediaType, Data: tooLarge}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validatePDFDocument(test.file); err == nil {
				t.Fatal("accepted an invalid PDF source")
			}
		})
	}
}

func TestPDFRasterDimensions(t *testing.T) {
	for _, test := range []struct {
		w, h          float64
		width, height uint32
	}{
		{1536, 768, 768, 384},
		{768, 1536, 384, 768},
		{321, 100, 321, 100},
		{PDFMaxSourceEdge, 1, 768, 1},
		{1, PDFMaxSourceEdge, 1, 768},
		{0, 30, 0, 0},
		{20, -1, 0, 0},
		{PDFMaxSourceEdge + 1, 1, 0, 0},
		{1, PDFMaxSourceEdge + 1, 0, 0},
		{math.NaN(), 30, 0, 0},
		{10, math.Inf(1), 0, 0},
	} {
		w, h, err := pdfRasterDimensions(test.w, test.h)
		wantErr := test.width == 0
		mustErrLogIf(t, w != test.width || h != test.height || (err != nil) != wantErr, "dimensions for %v x %v = %d x %d, %v", test.w, test.h, w, h, err)
	}
}

func TestReadPDFRaster(t *testing.T) {
	for _, size := range []uint64{0, pdfPNGBytes + 1} {
		if _, err := readPDFRaster(size, func([]byte) error {
			t.Fatal("attempted to read a raster with an out-of-bounds size")
			return nil
		}); err == nil {
			t.Fatalf("accepted %d raster bytes", size)
		}
	}
	readErr := errors.New("test raster read")
	if _, err := readPDFRaster(1, func([]byte) error { return readErr }); !errors.Is(err, readErr) {
		t.Fatalf("lost raster read error: %v", err)
	}
	fromBytes := func(source []byte) (image.Image, error) {
		return readPDFRaster(uint64(len(source)), func(data []byte) error {
			copy(data, source)
			return nil
		})
	}
	if _, err := fromBytes([]byte("not PNG")); err == nil || !strings.Contains(err.Error(), "invalid PDF bitmap") {
		t.Fatalf("invalid PNG header: %v", err)
	}
	for _, size := range []image.Point{{X: 3, Y: 2}, {X: PDFMaxPixelEdge, Y: 1}, {X: PDFMaxPixelEdge + 1, Y: 1}, {X: 1, Y: PDFMaxPixelEdge + 1}} {
		var data bytes.Buffer
		mustErr(t, png.Encode(&data, image.NewRGBA(image.Rectangle{Max: size})))
		bitmap, err := fromBytes(data.Bytes())
		if size.X > PDFMaxPixelEdge || size.Y > PDFMaxPixelEdge {
			mustErrIf(t, err == nil || !strings.Contains(err.Error(), "dimensions"), "accepted PNG dimensions %v: %v", size, err)
		} else if err != nil || bitmap.Bounds().Size() != size {
			t.Fatalf("could not read PNG at %v: %v", size, err)
		}
	}
}

func TestWaitForPDF(t *testing.T) {
	noCancel := func() { t.Fatal("unexpected cancellation") }
	calls := 0
	if err := waitForPDF(t.Context(), func() (bool, error) {
		calls++
		return calls == 2, nil
	}, noCancel); err != nil || calls != 2 {
		t.Fatalf("wait did not poll through completion: calls=%d err=%v", calls, err)
	}
	statusErr := errors.New("test status read")
	if err := waitForPDF(t.Context(), func() (bool, error) { return false, statusErr }, noCancel); err != statusErr {
		t.Fatalf("lost status error: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := 0
	finished := make(chan error, 1)
	go func() {
		polls := 0
		finished <- waitForPDF(ctx, func() (bool, error) {
			polls++
			cancel()
			return polls == 3, nil
		}, func() { canceled++ })
	}()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) || canceled != 1 {
			t.Fatalf("wait did not cancel operation once: count=%d err=%v", canceled, err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait ignored a canceled context")
	}
}

func TestPrintSelection(t *testing.T) {
	const count = 4
	for _, example := range []struct {
		name   string
		hr     uintptr
		dialog printDialog
		pages  printPageRange
		status nativeui.EffectStatus
		chosen printPageRange
	}{
		{name: "cancel", dialog: printDialog{dc: 1}, status: nativeui.EffectCancelled},
		{name: "apply", dialog: printDialog{resultAction: printDialogApply, dc: 1}, status: nativeui.EffectCancelled},
		{name: "dialog error", hr: 0x80004005, dialog: printDialog{resultAction: printDialogPrint, dc: 1}, status: nativeui.EffectFailed},
		{name: "missing device context", dialog: printDialog{resultAction: printDialogPrint}, status: nativeui.EffectFailed},
		{name: "all", dialog: printDialog{resultAction: printDialogPrint, dc: 1}, status: nativeui.EffectCompleted, chosen: printPageRange{1, count}},
		{name: "range", dialog: printDialog{resultAction: printDialogPrint, dc: 1, flags: printPageNumbers, rangeCount: 1}, pages: printPageRange{2, 3}, status: nativeui.EffectCompleted, chosen: printPageRange{2, 3}},
		{name: "range outside document", dialog: printDialog{resultAction: printDialogPrint, dc: 1, flags: printPageNumbers, rangeCount: 1}, pages: printPageRange{1, count + 1}, status: nativeui.EffectFailed},
	} {
		t.Run(example.name, func(t *testing.T) {
			job, status := printSelection(example.hr, example.dialog, example.pages, count)
			mustErrIf(t, status != example.status || (job.dc != 0) != (status == nativeui.EffectCompleted) || job.printPageRange != example.chosen,
				"dialog gave job %+v and status %s", job, status)
		})
	}
}

func TestPrintRangeMustFitTheDocumentAndPageLimit(t *testing.T) {
	for _, test := range []struct {
		rangeToPrint printPageRange
		count        uint32
		valid        bool
	}{
		{printPageRange{2, 3}, 4, true},
		{printPageRange{1, printPageLimit}, printPageLimit, true},
		{printPageRange{0, 1}, 4, false},
		{printPageRange{3, 2}, 4, false},
		{printPageRange{1, 5}, 4, false},
		{printPageRange{1, 4}, printPageLimit + 1, false},
		{printPageRange{1, 64}, 64, true},
		{printPageRange{64, 64}, 64, true},
		{printPageRange{1, 65}, 65, false},
		{printPageRange{1, 1}, 65, false},
	} {
		if got := validPrintRange(test.rangeToPrint, test.count); got != test.valid {
			t.Errorf("validPrintRange(%+v, %d) = %v, want %v", test.rangeToPrint, test.count, got, test.valid)
		}
	}
}

func TestPDFPrinterValidatesBeforeChoosingAndSubmitsAfterPrint(t *testing.T) {
	for _, test := range []struct {
		name      string
		inspect   error
		selection nativeui.EffectStatus
		submit    error
		want      nativeui.EffectStatus
		steps     []string
	}{
		{"unreadable PDF", errPrintFailed, "", nil, nativeui.EffectFailed, []string{"inspect"}},
		{"PDF runtime unavailable", ErrPDFUnavailable, "", nil, nativeui.EffectUnsupported, []string{"inspect"}},
		{"cancel chooser", nil, nativeui.EffectCancelled, nil, nativeui.EffectCancelled, []string{"inspect", "choose"}},
		{"cancel submission", nil, nativeui.EffectCompleted, gdiPrintError(0, winPrintSpoolCancelled), nativeui.EffectCancelled, []string{"inspect", "choose", "submit"}},
		{"print", nil, nativeui.EffectCompleted, nil, nativeui.EffectCompleted, []string{"inspect", "choose", "submit"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var steps []string
			var workers sync.WaitGroup
			run := func(work func() func()) { work()() }
			file := files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
			print := pdfPrinter(t.Context(), run, &workers, func(ctx context.Context, doc *files.Document) (uint32, error) {
				steps = append(steps, "inspect")
				if _, bounded := ctx.Deadline(); !bounded || doc.Name != file.Name {
					t.Fatal("PDF inspection did not receive the requested document and a deadline")
				}
				return 2, test.inspect
			}, func(count uint32) (SubmitPDF, nativeui.EffectStatus) {
				steps = append(steps, "choose")
				mustErrIf(t, count != 2, "chooser received %d pages", count)
				if test.selection != nativeui.EffectCompleted {
					return nil, test.selection
				}
				return func(_ context.Context, doc *files.Document) error {
					steps = append(steps, "submit")
					mustErrIf(t, !slices.Equal(doc.Data, file.Data), "printer received different bytes")
					return test.submit
				}, test.selection
			})
			var answers []nativeui.EffectStatus
			print(nativeui.PrintRequest{PDF: file}, func(status nativeui.EffectStatus) { answers = append(answers, status) })
			if !slices.Equal(answers, []nativeui.EffectStatus{test.want}) || !slices.Equal(steps, test.steps) {
				t.Fatalf("answers=%v steps=%v, want %s and %v", answers, steps, test.want, test.steps)
			}
		})
	}
}

func TestWindowsPrintStatusMappings(t *testing.T) {
	for _, err := range []error{winPrintCancelled, winPrintSpoolCancelled} {
		mustErrLogIf(t, windowsPrintStatus(gdiPrintError(0, err)) != nativeui.EffectCancelled, "Windows cancellation %v was lost", err)
	}
	for _, test := range []struct {
		result uintptr
		err    error
		want   nativeui.EffectStatus
	}{
		{^uintptr(2), nil, nativeui.EffectCancelled},
		{1, errors.New("old error"), nativeui.EffectCompleted},
		{0, errors.New("printer unavailable"), nativeui.EffectFailed},
	} {
		if got := windowsPrintStatus(gdiPrintError(test.result, test.err)); got != test.want {
			t.Errorf("GDI result %d, %v gave %s, want %s", test.result, test.err, got, test.want)
		}
	}
}

type printQueue struct {
	t        *testing.T
	work     []func() func()
	inWorker bool
	inUI     bool
}

func (q *printQueue) run(work func() func()) { q.work = append(q.work, work) }

func (q *printQueue) step() {
	q.t.Helper()
	if len(q.work) != 1 {
		q.t.Fatalf("%d queued print workers, want 1", len(q.work))
	}
	work := q.work[0]
	q.work = q.work[1:]
	q.inWorker = true
	then := work()
	q.inWorker = false
	q.inUI = true
	then()
	q.inUI = false
}

func waitFor(workers *sync.WaitGroup) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		workers.Wait()
		close(done)
	}()
	return done
}

func assertWaiting(t *testing.T, done <-chan struct{}, stage string) {
	t.Helper()
	select {
	case <-done:
		t.Fatalf("Wait returned before %s finished", stage)
	case <-time.After(50 * time.Millisecond):
	}
}

func assertWaited(t *testing.T, done <-chan struct{}, stage string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("Wait did not return after %s finished", stage)
	}
}

func TestPDFPrinterTracksWorkersAndSubmitsOffTheControllerThread(t *testing.T) {
	var workers sync.WaitGroup
	q := &printQueue{t: t}
	var steps []string
	file := files.Document{Name: "fixture.pdf", MediaType: "application/pdf", Data: []byte("%PDF-1.4")}
	print := pdfPrinter(t.Context(), q.run, &workers, func(context.Context, *files.Document) (uint32, error) {
		mustErrLogIf(t, !q.inWorker, "inspection ran on the controller thread")
		steps = append(steps, "inspect")
		return 2, nil
	}, func(uint32) (SubmitPDF, nativeui.EffectStatus) {
		mustErrLogIf(t, q.inWorker, "chooser ran on a worker")
		steps = append(steps, "choose")
		return func(context.Context, *files.Document) error {
			mustErrLogIf(t, !q.inWorker || q.inUI, "submission ran on the controller thread")
			steps = append(steps, "submit")
			return nil
		}, nativeui.EffectCompleted
	})
	var answers []nativeui.EffectStatus
	print(nativeui.PrintRequest{PDF: file}, func(status nativeui.EffectStatus) {
		mustErrLogIf(t, q.inWorker, "answered from a worker")
		answers = append(answers, status)
	})
	inspection := waitFor(&workers)
	assertWaiting(t, inspection, "inspection")
	work := q.work[0]
	q.work = nil
	q.inWorker = true
	then := work()
	q.inWorker = false
	assertWaited(t, inspection, "inspection")
	q.inUI = true
	then()
	q.inUI = false
	mustErrIf(t, !slices.Equal(steps, []string{"inspect", "choose"}) || len(answers) != 0, "after the chooser: steps=%v answers=%v, want submission left to a worker", steps, answers)
	submission := waitFor(&workers)
	assertWaiting(t, submission, "submission")
	q.step()
	assertWaited(t, submission, "submission")
	mustErrIf(t, !slices.Equal(steps, []string{"inspect", "choose", "submit"}) || !slices.Equal(answers, []nativeui.EffectStatus{nativeui.EffectCompleted}),
		"steps=%v answers=%v", steps, answers)
}

func TestPDFPrinterCancelledDuringInspectionDoesNotChoose(t *testing.T) {
	var workers sync.WaitGroup
	q := &printQueue{t: t}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var steps []string
	print := pdfPrinter(ctx, q.run, &workers, func(context.Context, *files.Document) (uint32, error) {
		steps = append(steps, "inspect")
		return 2, nil
	}, func(uint32) (SubmitPDF, nativeui.EffectStatus) {
		steps = append(steps, "choose")
		return nil, nativeui.EffectCancelled
	})
	var answers []nativeui.EffectStatus
	print(nativeui.PrintRequest{PDF: files.Document{Name: "fixture.pdf"}}, func(status nativeui.EffectStatus) { answers = append(answers, status) })
	then := q.work[0]()
	q.work = nil
	cancel()
	then()
	if !slices.Equal(steps, []string{"inspect"}) || !slices.Equal(answers, []nativeui.EffectStatus{nativeui.EffectCancelled}) || len(q.work) != 0 {
		t.Fatalf("steps=%v answers=%v queued=%d, want cancellation without the chooser", steps, answers, len(q.work))
	}
}

func TestWindowsPrintStatusTreatsContextCancellationAsCancelled(t *testing.T) {
	for _, err := range []error{context.Canceled, fmt.Errorf("print page: %w", context.Canceled)} {
		if got := windowsPrintStatus(err); got != nativeui.EffectCancelled {
			t.Errorf("windowsPrintStatus(%v) = %s, want cancelled", err, got)
		}
	}
}
