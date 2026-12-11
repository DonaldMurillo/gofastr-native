package winhost

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/filebridge"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

func writeFolderFixture(t *testing.T, root string, tree map[string][]byte) {
	t.Helper()
	for rel, content := range tree {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o600); err != nil {
			t.Fatal(err)
		}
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
		if int64(len(raw)) != info.Size {
			t.Fatalf("%q size mismatch: info=%d, read=%d", info.Name, info.Size, len(raw))
		}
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
		"ignored.bin":        bytes.Repeat([]byte("x"), 200000), // exceeds MaxBytes, must be ignored by extension filter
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
	if !transfer.SettleMultiImport(id) {
		t.Fatal("failed to settle completed folder import")
	}
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()

	// Removing source directory proves snapshots are independent private copies.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}

	names, data := readHandles(t, handles)
	wantOrder := []string{"alpha.txt", "chunked.txt", "empty.txt", "zeta.TXT"}
	if !slices.Equal(names, wantOrder) {
		t.Fatalf("imported names = %v, want %v", names, wantOrder)
	}
	if string(data["alpha.txt"]) != "first" || string(data["zeta.TXT"]) != "last" || len(data["empty.txt"]) != 0 || !bytes.Equal(data["chunked.txt"], chunked) {
		t.Fatalf("unexpected imported bytes")
	}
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

	pick := files.FolderPick{
		Title: "Import tree", Extensions: []string{".txt"},
		MaxFiles: 10, MaxBytes: 64, MaxTotalBytes: 256,
		Recursive: true,
	}
	id := t.Name()
	transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
	defer filebridge.Release(id)

	if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectCompleted {
		t.Fatalf("recursive folder import status = %q, want completed", status)
	}
	handles := transfer.BorrowMultiImport()
	if !transfer.SettleMultiImport(id) {
		t.Fatal("failed to settle recursive folder import")
	}
	defer func() {
		for _, h := range handles {
			h.Close()
		}
	}()

	names, data := readHandles(t, handles)
	want := []string{
		"a/b/c/d/file.txt",
		"a/b/c/file.txt",
		"a/b/file.txt",
		"a/file.txt",
		"b/file.txt",
		"root.txt",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("recursive names = %v, want %v", names, want)
	}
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
		{
			name: "empty folder",
			tree: nil,
			pick: files.FolderPick{Title: "Import", MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16},
		},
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
		{
			name: "file path instead of folder",
			tree: map[string][]byte{"only.txt": []byte("12")},
			pick: files.FolderPick{Title: "Import", MaxFiles: 4, MaxBytes: 8, MaxTotalBytes: 16},
		},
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

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return f.size }
func (f fakeFileInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeFileInfo) ModTime() time.Time { return time.Time{} }
func (f fakeFileInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeFileInfo) Sys() any           { return nil }

func TestTransferFolderImportRefusesSymlinksReparseCyclesAndNonRegular(t *testing.T) {
	pick := files.FolderPick{Title: "Import", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 16, MaxTotalBytes: 32, Recursive: true}

	t.Run("os symlink if supported", func(t *testing.T) {
		root, outside, scratch := t.TempDir(), t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{"ok.txt": []byte("ok")})
		secret := filepath.Join(outside, "secret.txt")
		if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, filepath.Join(root, "link.txt")); err != nil {
			t.Skipf("OS symlinks unavailable in this environment: %v", err)
		}
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, pick.Accept)
		defer filebridge.Release(id)
		if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectFailed {
			t.Fatalf("symlink folder status = %q, want failed", status)
		}
		if transfer.BorrowMultiImport() != nil {
			t.Fatal("symlink folder published handles")
		}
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
				base.reparse = func(info os.FileInfo) bool {
					return info.Name() == "sub"
				}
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
			writeFolderFixture(t, root, map[string][]byte{
				"a.txt":     []byte("aaa"),
				"b.txt":     []byte("bbb"),
				"sub/c.txt": []byte("ccc"),
			})
			p := pick
			p.Recursive = tc.recursive
			id := t.Name()
			transfer := filebridge.ClaimMultiImport(id, p.MaxFiles, p.MaxBytes, p.MaxTotalBytes, p.Accept)
			defer filebridge.Release(id)

			fs := tc.setup(defaultFolderFS())
			if status := transferFolderImport(id, root, scratch, p, fs); status != tc.want {
				t.Fatalf("status = %q, want %q", status, tc.want)
			}
			if transfer.BorrowMultiImport() != nil {
				t.Fatal("refused folder published handles")
			}
			// Earlier snapshots must already be deleted before Release(id).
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
		writeFolderFixture(t, root, map[string][]byte{
			"a.txt": []byte("1234"),
			"b.txt": []byte("5678"),
		})
		id := t.Name()
		transfer := filebridge.ClaimMultiImport(id, pick.MaxFiles, pick.MaxBytes, pick.MaxTotalBytes, func(name, mediaType string) error {
			if err := pick.Accept(name, mediaType); err != nil {
				return err
			}
			if name == "b.txt" {
				// Grow b.txt after Stat() and before Read() to trigger size-change error.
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
		if transfer.BorrowMultiImport() != nil {
			t.Fatal("failed mid-copy folder published handles")
		}
		if filebridge.Check(id) != nil {
			t.Fatalf("mid-copy failure falsely cancelled transfer context: %v", filebridge.Check(id))
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("earlier snapshot survived mid-copy rollback: %v, %v", entries, err)
		}
	})

	t.Run("mid-copy symlink swap rolls back first snapshot", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{
			"a.txt": []byte("1234"),
			"b.txt": []byte("5678"),
		})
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
		if transfer.BorrowMultiImport() != nil {
			t.Fatal("symlink swap published handles")
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("earlier snapshot survived symlink swap rollback: %v, %v", entries, err)
		}
	})

	t.Run("mid-copy cancellation rolls back earlier snapshot", func(t *testing.T) {
		root, scratch := t.TempDir(), t.TempDir()
		writeFolderFixture(t, root, map[string][]byte{
			"a.txt": []byte("1234"),
			"b.txt": []byte("5678"),
		})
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
		if transfer.BorrowMultiImport() != nil {
			t.Fatal("cancelled folder published handles")
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("earlier snapshot survived cancellation: %v, %v", entries, err)
		}
	})

	t.Run("owner release mid-copy revokes everything", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			root, scratch := t.TempDir(), t.TempDir()
			writeFolderFixture(t, root, map[string][]byte{
				"a.txt": []byte("1234"),
				"b.txt": []byte("5678"),
			})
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
			if transfer.BorrowMultiImport() != nil {
				t.Fatal("released folder published handles")
			}
			// Release schedules cleanup when BeginImport still owns the lock.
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
					// The first snapshot starts after scanning, before the second source opens.
					if err := os.Rename(target, filepath.Join(outside, "original")); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(replacement, target); err != nil {
						t.Fatal(err)
					}
					swapped = true
				}
				return pick.Accept(name, mediaType)
			})
			defer filebridge.Release(id)

			if status := TransferFolderImport(id, root, scratch, pick); status != nativeui.EffectFailed || !swapped {
				t.Errorf("replaced source status = %q, swapped = %t, want failed after swap", status, swapped)
			}
			if transfer.BorrowMultiImport() != nil || transfer.SettleMultiImport(id) {
				t.Error("replaced source published handles")
			}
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
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			rootInfo, err := root.Stat()
			if err != nil {
				t.Fatal(err)
			}
			reads, enumerated, visited := 0, 0, 0
			fs.readDir = func(_ *folderDir, n int) ([]string, error) {
				if n <= 0 || n > folderReadBatchSize {
					t.Fatalf("requested %d directory names, want 1 to %d", n, folderReadBatchSize)
				}
				if enumerated == tc.available {
					return nil, io.EOF
				}
				reads++
				if reads > 2 && tc.cancel {
					t.Fatal("directory read continued after cancellation")
				}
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
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("scan error = %v, want %v", err, tc.wantErr)
			}
			if enumerated != tc.wantRead || visited != tc.wantVisit {
				t.Errorf("names read = %d, entries visited = %d, want %d and %d", enumerated, visited, tc.wantRead, tc.wantVisit)
			}
			if tc.wantErr == nil && (len(entries) != 1 || entries[0].relName != "first.txt") {
				t.Errorf("accepted entries = %v, want first.txt", entries)
			}
		})
	}
}
