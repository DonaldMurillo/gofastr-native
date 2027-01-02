package ios

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
)

func prepareFilePickerLifecycle(t *testing.T, name, extraBody string, replaceExportMove bool) string {
	t.Helper()
	requireSwift(t)
	controller := strings.Replace(readSource(t, Sources, "GofastrFileController.swift"), "import UIKit", "import Foundation\nimport UniformTypeIdentifiers", 1)
	if replaceExportMove {
		const exportMove = "stream.writeExport(streamExport, to: url)"
		if strings.Count(controller, exportMove) != 1 {
			t.Fatal("missing document picker export move")
		}
		controller = strings.Replace(controller, exportMove, "stream.writeExport(streamExport, to: url, move: ExportMoveGate.move)", 1)
	}
	before, _, found := strings.Cut(readSource(t, Sources, "GofastrForeground.swift"), "final class MobileServiceTask")
	if !found {
		t.Fatal("missing foreground coordinator boundary")
	}
	coordinator := strings.TrimPrefix(before, "import UIKit\n")
	dir := t.TempDir()
	srcs := swiftSources(t, dir, Sources, "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrBookmarks.swift")
	checks := controller + "\n" + coordinator + "\n" + filePickerUIKitStubs + "\n" + extraBody
	return compileRunChecks(t, dir, name, checks, name+" do not compile", "", srcs, nil)
}

func TestBookmarkSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrBookmarks.swift": {
			`Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)`,
			"Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)",
			"Darwin.openat(parentFD, leaf, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)",
			"(st.st_mode & S_IFMT) == S_IFREG",
			"fcntl(fd, F_GETPATH, &pathBuf)",
			"options: .minimalBookmark",
			"URL(\n            resolvingBookmarkData: data,\n            options: [],\n            relativeTo: nil,\n            bookmarkDataIsStale: &isStale\n        )",
			"stream.coordinateRead(at: resolvedURL)",
			"stream.importValidatedDescriptor(",
			"rv.isExcludedFromBackup = true",
			"Darwin.renameat(dirFD, tempName, dirFD, Self.storeFileName)",
			"static let maxBookmarks = 32\n    static let maxStoreBytes = 256 << 10",
		},
		"GofastrFileStreams.swift": {
			"func coordinateRead<T>(at url: URL", "func importValidatedDescriptor(",
		},
		"GofastrFileController.swift": {
			"private var pendingBookmarkRollback: MobileBookmarkRollbackGuard?",
			"private let bookmarkPersistGroup: DispatchGroup",
			"forOpeningContentTypes: try MobileFileAccess.contentTypes(forExtensions: pickBookmark.extensions), asCopy: false",
			"bookmarkPersistGroup.notify(queue: .main)", "func cancelBookmark()",
		},
		"GofastrComponents.swift": {
			`if removeOperations(["bookmarks"], for: "files/v1")`,
			`message == "nativeui: document bookmarks require streamed files"`,
		},
		"GofastrNative.swift": {
			`if backend.fileStreams != nil { operations["files/v1"] = ["stream", "multi-import", "bookmarks", "folder-import"] }`,
			"MobileBookmarkStore.contractSupportsBookmarks(",
			"var supportsBookmarks: Bool { bookmarksEnabled && backend.fileStreams != nil }",
			"if files.isBookmark && !host.supportsBookmarks",
			"activeRollback.commit()", "activeRollback.rollbackAfterRejection()",
		},
	}, "%s lost a document bookmark contract")
	if strings.Contains(readSource(t, Sources, "GofastrFileController.swift"), "bookmarkPersistGroup.wait()") {
		t.Fatal("GofastrFileController.swift must drain bookmark persistence asynchronously, never blocking the main thread with wait()")
	}
}

//gofastr:no-ci
func TestBookmarkUIKitSimulatorZeroWarnings(t *testing.T) {
	checkStrictFoundation(t, "iphonesimulator", "iOS bookmark Foundation sources failed simulator -warnings-as-errors typecheck",
		"GofastrComponents.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrBookmarks.swift")
	checkSimZeroWarnings(t, "UIKit renderer with document bookmarks failed simulator typecheck", nil,
		"GofastrBookmarks.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrFileController.swift",
		"GofastrForeground.swift", "GofastrNative.swift", "GofastrComponents.swift")
}

//gofastr:no-ci
func TestBookmarkSwiftStoreAndNegotiation(t *testing.T) {
	runFoundationChecks(t, "bookmark-store-checks", "", swiftScopeSpy+"\n"+bookmarkStoreChecks,
		"document bookmark store checks do not compile", "document bookmark store or negotiation regression", nil)
}

//gofastr:no-ci
func TestBookmarkPickerLifecycleAndRollback(t *testing.T) {
	executable := prepareFilePickerLifecycle(t, "bookmark-lifecycle-checks", bookmarkPickerLifecycleChecks, false)
	runExecutableScenarios(t, executable, "bookmark lifecycle scenario %q failed: %v\n%s",
		"unsupported", "user-cancel", "background-rollback", "owner-rollback", "stop-drain-rollback", "reopen-cancel", "single-active")
}

//gofastr:no-ci
func TestBookmarkUIKitCatalystEndToEnd(t *testing.T) {
	requireSwift(t)
	workDir := t.TempDir()
	docsDir, storeDir := filepath.Join(workDir, "docs"), filepath.Join(workDir, "store")
	must(t, os.MkdirAll(docsDir, 0o700))
	docPath := filepath.Join(docsDir, "quarterly.txt")
	const initialPayload = "UIKit persistent bookmark content across restart."
	writeFile(t, docPath, []byte(initialPayload))

	var savedBookmarkID, reopenedData string
	var listed []files.Bookmark
	var reopenExpiredStatus nativeui.EffectStatus
	var reopenExpiredGrant files.BookmarkStatus
	var forgotten bool

	rt := newTestRuntime(t, "/docs", nativeui.Route{
		Path: "/docs",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Documents", Text: "Persistent Bookmarks",
				Actions: []nativeui.Action{
					{ID: "pick", Label: "Pin Document"}, {ID: "pick-reject", Label: "Pin Reject"},
					{ID: "list", Label: "List Bookmarks"}, {ID: "reopen", Label: "Reopen Document"},
					{ID: "forget", Label: "Forget Document"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{Title: "Pin Document", Extensions: []string{".txt"}, MaxBytes: 1 << 20}}}, nil
			},
			"pick-reject": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick-reject", PickBookmark: &files.PickBookmark{Title: "Pin Reject", Extensions: []string{".txt"}, MaxBytes: 1 << 20}}}, nil
			},
			"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
			},
			"reopen": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: savedBookmarkID, MaxBytes: 1 << 20}}}, nil
			},
			"forget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{BookmarkID: savedBookmarkID}}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"pick": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				if result.Bookmark == nil || result.GrantStatus != files.BookmarkActive {
					return nativeui.Result{}, errors.New("missing active picked bookmark")
				}
				savedBookmarkID = result.Bookmark.ID
				return nativeui.Result{Announcement: "Pinned " + result.Bookmark.Name}, nil
			},
			"pick-reject": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				return nativeui.Result{}, errors.New("unexpected pick-reject continuation")
			},
			"list": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				listed = result.Bookmarks
				return nativeui.Result{Announcement: "Listed"}, nil
			},
			"reopen": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				if result.Status != nativeui.EffectCompleted {
					reopenExpiredStatus, reopenExpiredGrant = result.Status, result.GrantStatus
					return nativeui.Result{Announcement: "Expired"}, nil
				}
				if result.Handle == nil || result.GrantStatus != files.BookmarkActive {
					return nativeui.Result{}, errors.New("missing reopened handle")
				}
				defer result.Handle.Close()
				r, err := result.Handle.Open()
				if err != nil {
					return nativeui.Result{}, err
				}
				defer r.Close()
				data, err := io.ReadAll(r)
				if err != nil {
					return nativeui.Result{}, err
				}
				reopenedData = string(data)
				return nativeui.Result{Announcement: "Reopened " + result.Handle.Info().Name}, nil
			},
			"forget": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				if result.Status != nativeui.EffectCompleted || result.GrantStatus != files.BookmarkRevoked {
					return nativeui.Result{}, errors.New("unexpected forget result")
				}
				forgotten = true
				return nativeui.Result{Announcement: "Forgotten"}, nil
			},
		},
	})

	var rejectNextPickFileID string
	var helloSawBookmarks, downgradedHelloSawStreamAndMulti bool
	command := func(line string) (string, error) {
		if resp, ok, err := handleIOSFileBindStream(line, "", `{"ok":true}`, nil, nil); ok {
			return resp, err
		}
		if strings.Contains(line, workDir) || strings.Contains(line, docsDir) || strings.Contains(line, storeDir) || strings.Contains(line, "file://") {
			t.Errorf("OS path leaked on command wire: %s", line)
		}
		if rawCmd, isLegacy := strings.CutPrefix(line, "LEGACY:"); isLegacy {
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(rawCmd), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				ops := cmd.Hello.Operations[nativeui.CapabilityFiles]
				if slices.Contains(ops, nativeui.FileBookmarkOperation) {
					return `{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}`, nil
				}
				if slices.Equal(ops, []string{"stream", "multi-import"}) {
					downgradedHelloSawStreamAndMulti = true
				}
			}
			return rt.CommandJSON(t.Context(), rawCmd)
		}
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(line), &cmd); err != nil {
			return "", err
		}
		if cmd.Kind == "hello" && cmd.Hello != nil && slices.Contains(cmd.Hello.Operations[nativeui.CapabilityFiles], nativeui.FileBookmarkOperation) {
			helloSawBookmarks = true
		}
		if cmd.Kind == "file-result" && cmd.FileID == rejectNextPickFileID && cmd.FileResult != nil && cmd.FileResult.Status == nativeui.EffectCompleted {
			return `{"version":1,"error":{"code":"validation","message":"simulated Go bookmark validation failure"}}`, nil
		}
		out, err := rt.CommandJSON(t.Context(), line)
		if err != nil {
			return "", err
		}
		if cmd.Kind == "complete" {
			var reply nativeui.Reply
			if json.Unmarshal([]byte(out), &reply) == nil && reply.Response != nil && reply.Response.Files != nil && reply.Response.Files.ID == "pick-reject" {
				rejectNextPickFileID = reply.FileID
			}
		}
		return out, nil
	}

	runUIKitCatalystCommandChecks(t, bookmarkCatalystChecks, command, docPath, storeDir)
	if !helloSawBookmarks {
		t.Fatal("UIKit hello did not advertise files/v1 bookmarks")
	}
	if !downgradedHelloSawStreamAndMulti {
		t.Fatal("UIKit legacy hello did not selectively strip bookmarks while preserving stream and multi-import")
	}
	if !strings.HasPrefix(savedBookmarkID, "bm-") || len(savedBookmarkID) != 35 {
		t.Fatalf("unexpected saved bookmark ID: %q", savedBookmarkID)
	}
	if len(listed) != 1 || listed[0].ID != savedBookmarkID || listed[0].Status != files.BookmarkActive {
		t.Fatalf("unexpected listed bookmarks: %+v", listed)
	}
	if reopenedData != initialPayload {
		t.Fatalf("reopened data = %q, want %q", reopenedData, initialPayload)
	}
	if !forgotten {
		t.Fatal("forget continuation did not run")
	}
	if reopenExpiredStatus != nativeui.EffectFailed || reopenExpiredGrant != files.BookmarkExpired {
		t.Fatalf("post-forget reopen = (%q, %q), want (failed, expired)", reopenExpiredStatus, reopenExpiredGrant)
	}
}

func TestFolderImportSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrFolderImport.swift": {
			`Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)`,
			`Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)`,
			`Darwin.openat(dirFD, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)`,
			`fdopendir(dupFD)`,
			`Darwin.openat(leafDirFD, entry.leafName, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)`,
			`stream.coordinateRead(at: targetURL)`, `fgetxattr(fd, "com.apple.FinderInfo",`,
			`static func entryResourceFlags(path: String, isDirectory: Bool) throws`,
			`UIDocumentPickerViewController(forOpeningContentTypes: [.folder])`, `picker.allowsMultipleSelection = false`,
			`static func contractSupportsFolderImport(`, `precondition(!Thread.isMainThread)`, `stream.finishMultiImport()`,
		},
		"GofastrFileStreams.swift": {
			`struct DescriptorSnapshot: Equatable`, `st.st_mtimespec.tv_sec`, `st.st_ctimespec.tv_sec`,
			`func checkTransferActive() throws`, `DescriptorSnapshot(stat: afterStat) == baseline`,
		},
		"GofastrFiles.swift": {
			`struct MobileFolderPick: Decodable, Equatable`, `let folderPick: MobileFolderPick?`, `var isFolderPick: Bool { folderPick != nil }`,
		},
		"GofastrForeground.swift": {
			`var folderPickerPresenter: MobileFolderPickerPresenting?`, `folderImportSupported: Bool = false`,
			`if let folderPick = model.folderPick`, `MobileFolderImportTask(`,
		},
		"GofastrNative.swift": {
			`if backend.fileStreams != nil { operations["files/v1"] = ["stream", "multi-import", "bookmarks", "folder-import"] }`,
			`var supportsFolderImport: Bool { folderImportEnabled && backend.fileStreams != nil }`,
			`MobileFolderImport.contractSupportsFolderImport(`,
			`if files.isFolderPick && !host.supportsFolderImport`, `if files.isFolderPick && !admittedAction`,
			`folderImportSupported: host.supportsFolderImport`,
		},
		"GofastrComponents.swift": {
			`nativeui: folder import requires streamed files`, `removeOperations(["folder-import"], for: "files/v1")`,
		},
	}, "%s lost a folder-import contract")
}

//gofastr:no-ci
func TestFolderImportUIKitSimulatorZeroWarnings(t *testing.T) {
	checkStrictFoundation(t, "macosx", "iOS folder-import Foundation sources failed macOS -warnings-as-errors typecheck",
		"GofastrComponents.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrFolderImport.swift")
	checkSimZeroWarnings(t, "UIKit renderer with folder import failed simulator typecheck", nil,
		"GofastrFolderImport.swift", "GofastrFiles.swift", "GofastrFileStreams.swift",
		"GofastrForeground.swift", "GofastrNative.swift", "GofastrComponents.swift")
}

//gofastr:no-ci
func TestFolderImportSwiftPolicyAndHardening(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	workRoot := filepath.Join(directory, "work")
	must(t, os.MkdirAll(workRoot, 0o700))
	t.Cleanup(func() {
		_ = filepath.WalkDir(workRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				_ = os.Chmod(path, 0o700)
			} else {
				_ = os.Chmod(path, 0o600)
			}
			return nil
		})
	})
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "folder-import-policy-checks",
		"import Foundation\nimport UniformTypeIdentifiers\nimport Darwin\n"+draftDTOs(t)+folderImportPolicyChecks,
		"folder import policy and hardening checks do not compile",
		"folder import policy or security hardening regression", sources, []string{workRoot})
}

//gofastr:no-ci
func TestFolderImportUIKitCatalystEndToEnd(t *testing.T) {
	ctx := t.Context()
	scratchRoot, fixturesRoot := t.TempDir(), t.TempDir()
	flatDir, recDir := filepath.Join(fixturesRoot, "flat"), filepath.Join(fixturesRoot, "recursive")
	bigPayload := bytes.Repeat([]byte("gofastr-uikit-folder-import-chunk-"), 1200)
	writeTree := func(base string, items map[string][]byte) {
		for rel, content := range items {
			full := filepath.Join(base, rel)
			must(t, os.MkdirAll(filepath.Dir(full), 0o700))
			writeFile(t, full, content)
		}
	}
	writeTree(flatDir, map[string][]byte{"b.txt": []byte("beta"), "a.TXT": bigPayload, "skip.bin": []byte("ignored"), "nested/deep.txt": []byte("ignored-in-flat")})
	writeTree(recDir, map[string][]byte{
		"root.txt": []byte("root"), "empty.txt": {}, "d1/d2/d3/d4/at-depth-4.txt": []byte("depth4"),
		"d1/d2/d3/d4/d5/too-deep.txt": []byte("depth5-skipped"), "alpha/note.md": []byte("markdown"),
		"alpha/ignore.png": []byte("binary"), "Pkg.rtfd/TXT.rtf": []byte("package-ignored"),
	})

	type importedEntry struct {
		name, mediaType string
		data            []byte
	}
	var mu sync.Mutex
	var receivedBatches [][]importedEntry
	var activeTransferIDs, rawWireMessages []string
	var writeChunks int

	flatPick := &files.FolderPick{Title: "Import flat folder", Extensions: []string{".txt"}, MaxFiles: 4, MaxBytes: 128 << 10, MaxTotalBytes: 256 << 10}
	recPick := &files.FolderPick{Title: "Import recursive folder", Extensions: []string{".txt", ".md"}, MaxFiles: 8, MaxBytes: 64 << 10, MaxTotalBytes: 128 << 10, Recursive: true}
	collectBatch := func(res nativeui.FileResult, announcement string) (nativeui.Result, error) {
		var batch []importedEntry
		for _, handle := range res.Handles {
			rc, err := handle.Open()
			if err != nil {
				return nativeui.Result{}, err
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nativeui.Result{}, err
			}
			info := handle.Info()
			handle.Close()
			batch = append(batch, importedEntry{name: info.Name, mediaType: info.MediaType, data: data})
		}
		mu.Lock()
		receivedBatches = append(receivedBatches, batch)
		mu.Unlock()
		return nativeui.Result{Announcement: announcement}, nil
	}

	rt := newTestRuntime(t, "/files", nativeui.Route{
		Path: "/files",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Files", Text: "Folder import", Actions: []nativeui.Action{{ID: "pick-flat", Label: "Pick flat"}, {ID: "pick-rec", Label: "Pick recursive"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick-flat": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "flat", FolderPick: flatPick}}, nil
			},
			"pick-rec": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "rec", FolderPick: recPick}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"flat": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				return collectBatch(res, "Imported flat folder")
			},
			"rec": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				return collectBatch(res, "Imported recursive folder")
			},
		},
	}, nativeui.Route{
		Path: "/protected",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Protected", Text: "Protected folder", Protection: &nativeui.ScreenProtection{LockRoute: "/files"}, Actions: []nativeui.Action{{ID: "pick-flat", Label: "Pick flat"}}}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick-flat": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "flat", FolderPick: flatPick}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"flat": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				t.Error("protected continuation must not run after privacy lock")
				return nativeui.Result{}, nil
			},
		},
	})

	handler := func(line string) (string, error) {
		if resp, ok, err := handleIOSFileBindStream(line, scratchRoot, "{}",
			func(id string) { mu.Lock(); activeTransferIDs = append(activeTransferIDs, id); mu.Unlock() },
			func() { mu.Lock(); writeChunks++; mu.Unlock() }); ok {
			return resp, err
		}
		raw, legacy := strings.CutPrefix(line, "LEGACY:")
		if !legacy {
			raw = line
		}
		mu.Lock()
		rawWireMessages = append(rawWireMessages, raw)
		mu.Unlock()
		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
			return "", err
		}
		if legacy && cmd.Kind == "hello" && cmd.Hello != nil && slices.Contains(cmd.Hello.Operations[nativeui.CapabilityFiles], nativeui.FileFolderImportOperation) {
			out, _ := json.Marshal(nativeui.Reply{Version: nativeui.ProtocolVersion, Error: &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid operation "folder-import" for capability "files/v1"`}})
			return string(out), nil
		}
		out, err := json.Marshal(rt.Handle(ctx, cmd))
		return string(out), err
	}

	runUIKitCatalystCommandChecks(t, folderImportCatalystHarness, handler, flatDir, recDir, scratchRoot)
	mu.Lock()
	defer mu.Unlock()
	if len(receivedBatches) != 2 {
		t.Fatalf("expected 2 settled folder batches (flat + recursive), got %d", len(receivedBatches))
	}
	flatBatch := receivedBatches[0]
	if len(flatBatch) != 2 || flatBatch[0].name != "a.TXT" || flatBatch[1].name != "b.txt" {
		t.Fatalf("flat batch names = %v", flatBatch)
	}
	if !bytes.Equal(flatBatch[0].data, bigPayload) || string(flatBatch[1].data) != "beta" {
		t.Fatalf("flat batch content mismatch (len0=%d, data1=%q)", len(flatBatch[0].data), flatBatch[1].data)
	}
	recBatch := receivedBatches[1]
	wantRecNames := []string{"alpha/note.md", "d1/d2/d3/d4/at-depth-4.txt", "empty.txt", "root.txt"}
	var gotRecNames []string
	for _, item := range recBatch {
		gotRecNames = append(gotRecNames, item.name)
	}
	if !slices.Equal(gotRecNames, wantRecNames) {
		t.Fatalf("recursive batch names = %v, want %v", gotRecNames, wantRecNames)
	}
	if string(recBatch[0].data) != "markdown" || string(recBatch[1].data) != "depth4" || len(recBatch[2].data) != 0 || string(recBatch[3].data) != "root" {
		t.Fatalf("recursive batch payload mismatch: %+v", recBatch)
	}
	if writeChunks < 2 {
		t.Fatalf("expected multi-chunk writes for >32 KiB file, got %d", writeChunks)
	}
	for _, msg := range rawWireMessages {
		if strings.Contains(msg, fixturesRoot) || strings.Contains(msg, scratchRoot) {
			t.Fatalf("OS path leaked onto JSON wire message: %s", msg)
		}
	}
	for _, id := range activeTransferIDs {
		if iosfilebind.Check(id) == nil {
			t.Fatalf("leaked active filebridge transfer %q", id)
		}
	}
	if entries := mustVal(os.ReadDir(scratchRoot))(t); len(entries) != 0 {
		t.Fatalf("leaked %d scratch file(s) in scratchRoot: %v", len(entries), entries)
	}
}

//gofastr:ci-uikit
func TestFileStreamsSwiftContracts(t *testing.T) {
	t.Parallel()
	runFoundationChecks(t, "file-streams-checks", "", swiftScopeSpy+"\n"+fileStreamsChecks,
		"file stream checks do not compile", "file stream or multi-file import regression", nil)
}

//gofastr:ci-uikit-optimized
func TestFileStreamsUIKitSimulatorCompile(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	sources := swiftDirectorySources(t, directory, Sources)
	ofm := make(map[string]map[string]string, len(sources))
	for _, s := range sources {
		ofm[s] = map[string]string{"object": s + ".o"}
	}
	ofmPath := writeJSON(t, directory, "output-file-map.json", ofm)
	arguments := append(uikitSimulatorArguments(t, directory, "-parse-as-library", "-O", "-whole-module-optimization",
		"-num-threads", strconv.Itoa(swiftcheck.Jobs()), "-emit-object", "-module-name", "GofastrNative",
		"-output-file-map", ofmPath), sources...)
	requireXcrun(t, "UIKit renderer with file streams fails optimized simulator compilation", arguments...)
}

func TestFileStreamsSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`if backend.fileStreams != nil { operations["files/v1"] = ["stream", "multi-import", "bookmarks", "folder-import"] }`,
			"negotiation.connect(send:", "if !preservePermissionPrompts { host.foreground.suspendFileStreams() }",
			"host.foreground.cancelFileStream(ownedBy: self)", "host.foreground.cancel(ownedBy: self)",
			"let exportInstance = files.streamExport == nil ? nil : instance",
			"guard let target = privacyRevoked ? settlementInstance : instance else { return }",
			`fields.removeValue(forKey: "values")`, `if !statusOnly && host.supportsDraftNumbers && !numbers.isEmpty`,
			"guard settlementInstance != nil || self?.privacyRevoked == false else { return }",
			"host.command(fields, afterPrivacyLock: privacyRevoked)",
			"fileGeneration: fileGeneration, exportInstance: exportInstance",
			"self.finishForeground(foregroundID, restoreFocus: false) {}", "if self.ownerClosed {",
			"self.finishClosedForeground(foregroundID)", "fileGeneration != host.filePresentationGeneration",
			"fileRejection: fileRejection, fileGeneration: fileGeneration",
			"fileResult(fileID, result: MobileFileResult(status: .cancelled), streamed: true)",
			"fileResult(fileID, result: MobileFileResult(status: .failed), streamed: files.isStream)",
		},
		"GofastrFileController.swift": {
			"picker.allowsMultipleSelection = true",
			"forOpeningContentTypes: try MobileFileAccess.contentTypes(forExtensions: multiPick.extensions), asCopy: false",
			"func suspendForBackground()", "func isStreamOwned(by controller: UIViewController) -> Bool",
			"stream.runMultiImport(urls, pick: multiPick)", "guard self.source?.viewIfLoaded?.window != nil else",
			"stream?.cancel()", "stream?.discard()",
		},
		"GofastrFiles.swift": {
			"url.startAccessingSecurityScopedResource()", "url.stopAccessingSecurityScopedResource()",
			"O_RDONLY | O_NOFOLLOW | O_NONBLOCK", "info.st_mode & S_IFMT == S_IFREG",
		},
		"GofastrForeground.swift": {
			"func suspendFileStreams()", "func cancelFileStream(ownedBy source: UIViewController)", "fileScratchDirectory()",
		},
	}, "%s lost a file-stream contract")
}

//gofastr:ci-uikit
func TestStreamedFilePickerLifecycle(t *testing.T) {
	t.Parallel()
	executable := prepareFilePickerLifecycle(t, "file-lifecycle-checks", filePickerLifecycleChecks, true)
	runExecutableScenarios(t, executable, "file picker command lifetime regression (%q): %v\n%s",
		"suspend", "owner", "export", "published-export", "locked-export", "blocked-export")
}

//gofastr:no-ci
func TestFilesWireAndBoundedAccess(t *testing.T) {
	runFoundationChecks(t, "files-checks", "", filesChecks,
		"file checks do not compile", "file wire, bounded I/O, or result lifecycle regression", nil)
}

func TestFilesForegroundAndSettlementContract(t *testing.T) {
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "missing file foreground/wire contract",
		`"files/v1": "available"`, "let files: MobileFiles?", "let fileId: String?",
		"foreground: MobileForegroundCoordinator = MobileForegroundCoordinator()", "guard !busy, !host.foreground.isActive",
		`["kind": kind, "instance": target, "revision": privacyRevoked ? 0 : bufferRevision]`,
		`let statusOnly = privacyRevoked || (kind == "file-result" && settlementInstance != nil && protectionReturnRoute != nil)`,
		`fields.removeValue(forKey: "values")`, `if !statusOnly && host.supportsDraftNumbers && !numbers.isEmpty`,
		"let chained = reply.error == nil && (reply.response?.presentation != nil || reply.response?.files != nil || reply.response?.service != nil)",
		"if !chained && reply.revision == self.bufferRevision", "(!editor.dirty || serviceRevision == self.bufferRevision)",
		"fileID: reply.fileId", "self.finishCompletedForeground(foregroundID, restoreFocus: restoreFocus, preserveFocus: chained)")
	start, end := strings.Index(native, "private func fileResult("), strings.Index(native, "private func finishForeground(")
	if start < 0 || end <= start {
		t.Fatal("missing file result submission boundary")
	}
	submission := native[start:end]
	requireTokens(t, submission, "file results must write once then settle",
		"let request = UUID().uuidString", `send("file-result", extra: ["requestId": request, "fileId": identifier, "fileResult": result.wire, "values": submitted],`,
		"self.complete(request, clipboardGeneration: clipboardGeneration, foregroundID: identifier,",
		"numbers: self.host.supportsDraftNumbers ? numbers : [:], fileRejection: rejection,",
		"fileGeneration: fileGeneration, exportInstance: exportInstance)",
		`response.response == nil, let error = response.error`,
		`self.fileResult(identifier, result: MobileFileResult(status: .cancelled), streamed: true, rejection: error,`)
	if strings.Count(submission, `send("file-result"`) != 1 || strings.Contains(submission, "self.fileResult(identifier, result: result") {
		t.Error("file-result must never resubmit the same outcome")
	}
	requireTokens(t, readSource(t, Sources, "GofastrFileController.swift"), "missing picker lifecycle boundary",
		"UIDocumentPickerViewController(forOpeningContentTypes:", "asCopy: true", "UIDocumentPickerViewController(forExporting: [url], asCopy: true)",
		"func documentPickerWasCancelled(", "queue.async", "MobileFileAccess.read(url, pick: pick)",
		"MobileForegroundDismissal.dismiss(controller)", "guard state.report() else { return }", "cleanExport()")
	if strings.Contains(native, "files.id") || strings.Contains(native, "fileId: files.id") {
		t.Error("the declared file continuation id is not a runtime task identity")
	}
	if strings.Count(readSource(t, Sources, "GofastrPresentationController.swift"), "if !(controller is UIAlertController) { controller.presentationController?.delegate = self }") != 2 {
		t.Error("do not reintroduce the system alert presentationController.delegate trap")
	}
	foreground := readSource(t, Sources, "GofastrForeground.swift")
	if strings.Count(foreground, "guard active == nil, !identifier.isEmpty") != 1 || strings.Count(foreground, "begin(identifier, source: source)") != 3 || !strings.Contains(foreground, "private var active: MobileForegroundTask?") {
		t.Error("file tasks, presentations, and device services must reserve the same foreground slot")
	}
}

//gofastr:no-ci
func TestIncomingSharesExecutableInbox(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	library := swiftSources(t, directory, Sources, "GofastrIncomingShares.swift")[0]
	executable := compileRunChecks(t, directory, "incoming-share-checks", incomingShareChecks, "Swift inbox compile", "", []string{library}, nil)
	for _, name := range []string{"direct", "symlink-parent"} {
		t.Run(name, func(t *testing.T) {
			inbox := filepath.Join(directory, name, "inbox")
			if name == "symlink-parent" {
				target := filepath.Join(directory, "target")
				must(t, os.Mkdir(target, 0o700))
				must(t, os.Symlink(target, filepath.Dir(inbox)))
			}
			if output, err := exec.Command(executable, inbox).CombinedOutput(); err != nil {
				t.Fatalf("Swift inbox behavior: %v\n%s", err, output)
			}
		})
	}
}

const swiftScopeSpy = `
private final class ScopeSpy {
    private let lock = NSLock()
    private(set) var started: [String] = []
    private(set) var stopped: [String] = []
    private(set) var active = 0
    func access(_ url: URL) -> (() -> Void) {
        let name = url.lastPathComponent
        lock.withLock {
            started.append(name)
            active += 1
        }
        var released = false
        return {
            self.lock.withLock {
                guard !released else { return }
                released = true
                self.active -= 1
                self.stopped.append(name)
            }
        }
    }
    func assertBalanced(_ context: String) {
        lock.withLock {
            precondition(active == 0, "\(context): leaked \(active) security-scoped resource(s)")
            precondition(started.count == stopped.count, "\(context): started \(started) != stopped \(stopped)")
        }
    }
}
`

const filePickerUIKitStubs = `
class UIView {
    var window: NSObject? = NSObject()
    var accessibilityIdentifier: String?
    var accessibilityViewIsModal = false
}
class UIViewController: NSObject {
    let view = UIView()
    var viewIfLoaded: UIView? { view }
    var presentedViewController: UIViewController?
    var isModalInPresentation = false
    var title: String?
    func present(_ controller: UIViewController, animated: Bool, completion: () -> Void) {
        presentedViewController = controller
        completion()
    }
}
protocol UIDocumentPickerDelegate: AnyObject {}
protocol UIAdaptivePresentationControllerDelegate: AnyObject {}
class UIPresentationController {
    weak var delegate: UIAdaptivePresentationControllerDelegate?
}
final class UIDocumentPickerViewController: UIViewController {
    let contentTypes: [UTType]
    let asCopy: Bool
    let presentationController: UIPresentationController? = UIPresentationController()
    weak var delegate: UIDocumentPickerDelegate?
    var allowsMultipleSelection = false
    init(forOpeningContentTypes types: [UTType], asCopy: Bool) {
        self.contentTypes = types
        self.asCopy = asCopy
    }
    init(forExporting: [URL], asCopy: Bool) {
        self.contentTypes = []
        self.asCopy = asCopy
    }
}
struct MobileForegroundFocus {
    init(_ controller: UIViewController) {}
    func restore(_ controller: UIViewController?) {}
}
enum MobileForegroundDismissal {
    static func dismiss(_ controller: UIViewController?, completion: () -> Void) { completion() }
}
struct MobilePresentation { var kind: String }
class MobilePresentationTask: MobileForegroundTask {
    let identifier: String
    init(_ model: MobilePresentation, identifier: String, source: UIViewController, focus: MobileForegroundFocus, respond: @escaping (String, [String]) -> Void) { self.identifier = identifier }
    func show() {}
    func reject(_ message: String) {}
    func finish(restoreFocus: Bool, completion: () -> Void) { completion() }
}
struct MobileServiceRequest {}
struct MobileServiceResult {}
struct MobileClipboardAdapter {}
struct MobilePasskeysConfiguration { static let disabled = MobilePasskeysConfiguration() }
struct UIApplication {
    enum State { case active }
    static let shared = UIApplication()
    let applicationState = State.active
}
struct GofastrServiceRunner {
    init(presenter: UIViewController, openRoute: @escaping (String) -> Bool, nativeServices: Bool, admittedAction: Bool, isForegroundActive: @escaping () -> Bool,
         allowAudioRouteSelection: Bool?, passkeysConfiguration: MobilePasskeysConfiguration, composerImagePasteToken: Int? = nil, queue: DispatchQueue?, clipboardAdapter: MobileClipboardAdapter?) { preconditionFailure("unexpected service") }
}
class MobileServiceTask: MobileForegroundTask {
    let identifier: String
    init(_ model: MobileServiceRequest, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
         queue: DispatchQueue, runner: GofastrServiceRunner, respond: @escaping (MobileServiceResult) -> Void) { self.identifier = identifier }
    func show() {}
    func suspendAR(preservePermissionPrompt: Bool) {}
    func suspendPrint() {}
    func cancelPrint(for source: UIViewController) {}
    func suspendPasskeys() {}
    func cancelPasskeys(for source: UIViewController) {}
    func suspendAudioRoute() {}
    func cancelAudioRoute(for source: UIViewController) {}
    func suspendBluetoothLE(preservePermissionPrompt: Bool) {}
    func cancelBluetoothLE(for source: UIViewController) {}
    func suspendNFC() {}
    func cancelNFC(for source: UIViewController) {}
    func cancelClipboardImage(from source: UIViewController?) -> Bool { false }
    func finish(restoreFocus: Bool, completion: () -> Void) { completion() }
}
enum MobileFileExtensions {
    static func make(_ operation: MobileFileExtension, identifier: String, source: UIViewController, focus: MobileForegroundFocus, queue: DispatchQueue,
                     respond: @escaping (MobileFileResult) -> Void) -> MobileForegroundTask? { nil }
}
`

const bookmarkStoreChecks = `
private final class Box<T> {
    var value: T?
}
private final class MockStreamBridge {
    struct ImportedFile: Equatable {
        let name: String
        let mediaType: String
        let data: Data
    }
    private let lock = NSLock()
    let chunkSize: Int
    var openFile: (name: String, mediaType: String, data: Data)?
    var finishedFiles: [String: ImportedFile] = [:]
    var cancelledIDs: Set<String> = []
    var releasedIDs: Set<String> = []
    var onWrite: ((String, Data) -> Void)?
    init(chunkSize: Int = 16 << 10) { self.chunkSize = chunkSize }
    func finished(for id: String) -> ImportedFile? {
        lock.withLock { finishedFiles[id] }
    }
    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(chunkSize: chunkSize, beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    openFile = (name, mediaType, Data())
                }
            }, writeImport: { [self] id, data in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard var current = openFile else { throw MobileFileAccess.Failure.invalid }
                    current.data.append(data)
                    openFile = current
                }
                onWrite?(id, data)
            }, finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard let current = openFile else { throw MobileFileAccess.Failure.invalid }
                    finishedFiles[id] = ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data)
                    openFile = nil
                }
            }, finishMultiImport: { _ in }, readExport: { _ in Data() }, check: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                }
            }, cancel: { [self] id in
                lock.withLock { _ = cancelledIDs.insert(id) }
            }, release: { [self] id in
                lock.withLock {
                    _ = releasedIDs.insert(id)
                    openFile = nil
                }
            })
    }
}
@main
enum BookmarkStoreChecks {
    static func background<T>(_ work: @escaping () -> T) -> T {
        let box = Box<T>()
        let done = DispatchSemaphore(value: 0)
        DispatchQueue(label: "bookmarks.store.checks").async {
            box.value = work()
            done.signal()
        }
        done.wait()
        return box.value!
    }
    static func testHelloNegotiation() {
        let caps = ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "lifecycle/v1": "available"]
        let ops = ["files/v1": ["stream", "multi-import", "bookmarks"], "network/v1": ["status"]]
        do {
            var offer = MobileHelloNegotiation(capabilities: caps, operations: ops)
            precondition(offer.operations["files/v1"] == ["stream", "multi-import", "bookmarks"])
            precondition(MobileBookmarkStore.contractSupportsBookmarks(capabilities: caps, operations: offer.operations, advertised: true))
            offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
            precondition(offer.operations["files/v1"] == ["stream", "multi-import"])
            precondition(offer.operations["network/v1"] == ["status"])
            precondition(!MobileBookmarkStore.contractSupportsBookmarks(capabilities: caps, operations: offer.operations, advertised: false))
            offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
            precondition(offer.operations["files/v1"] == ["stream"])
            precondition(offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#) == nil)
        }
        do {
            let offer = MobileHelloNegotiation(capabilities: caps, operations: ops)
            let next = offer.retry(protocolError: "nativeui: document bookmarks require streamed files")!
            precondition(next.operations["files/v1"] == ["stream", "multi-import"])
            precondition(next.retry(protocolError: "nativeui: document bookmarks require streamed files") == nil)
        }
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(capabilities: ["files/v1": "fallback"], operations: ops, advertised: true))
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(capabilities: caps, operations: ["files/v1": ["bookmarks"]], advertised: true))
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(capabilities: caps, operations: nil, advertised: true))
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(capabilities: caps, operations: ops, advertised: false))
    }
    static func testStoreAndSecurityInvariants(in root: URL) throws {
        let docsDir = root.appendingPathComponent("docs", isDirectory: true)
        let storeDir = root.appendingPathComponent("private-store", isDirectory: true)
        try FileManager.default.createDirectory(at: docsDir, withIntermediateDirectories: true)
        let docURL = docsDir.appendingPathComponent("report.txt")
        let initialBytes = Data((0..<((48 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0 &* 13 &+ 5) })
        try initialBytes.write(to: docURL)
        let spy = ScopeSpy()
        let store = MobileBookmarkStore(baseDirectory: storeDir, scopeAccess: spy.access)
        precondition(store.canAddBookmark())
        let pick = MobilePickBookmark(title: "Pin report", extensions: [".txt"], maxBytes: 1 << 20)
        let created = store.createBookmark(for: docURL, pick: pick)
        guard created.result.status == .completed, created.result.grantStatus == .active, let pickedInfo = created.result.bookmark, let createdGuard = created.rollback else {
            preconditionFailure("pick valid file failed: \(created.result)")
        }
        createdGuard.commit()
        spy.assertBalanced("pick valid")
        precondition(pickedInfo.id.hasPrefix("bm-") && pickedInfo.id.count == 35)
        precondition(pickedInfo.name == "report.txt" && pickedInfo.mediaType == "text/plain" && pickedInfo.size == Int64(initialBytes.count) && pickedInfo.status == "active")
        let wireData = try JSONSerialization.data(withJSONObject: created.result.wire)
        let wireText = String(decoding: wireData, as: UTF8.self)
        precondition(!wireText.contains(root.path) && !wireText.contains("file://"))
        var dirStat = stat()
        precondition(lstat(storeDir.path, &dirStat) == 0 && (dirStat.st_mode & 0o777) == 0o700)
        var fileStat = stat()
        precondition(lstat(store.storeURL.path, &fileStat) == 0 && (fileStat.st_mode & 0o777) == 0o600)
        let rv = try store.storeURL.resourceValues(forKeys: [.isExcludedFromBackupKey])
        precondition(rv.isExcludedFromBackup == true)
        let leftover = try FileManager.default.contentsOfDirectory(atPath: storeDir.path).filter { $0.hasPrefix(".document-bookmarks-") }
        precondition(leftover.isEmpty)
        let reloaded = MobileBookmarkStore(baseDirectory: storeDir, scopeAccess: spy.access)
        let listed1 = reloaded.listBookmarks()
        precondition(listed1.status == .completed && listed1.bookmarks == [pickedInfo] && listed1.grantStatus == nil)
        spy.assertBalanced("list active")
        let mockBridge = MockStreamBridge()
        let reopen1 = background {
            let stream = MobileFileStream(mockBridge.bridge, id: "reopen-1", directory: root.path, scopeAccess: spy.access)
            return reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: stream)
        }
        precondition(reopen1.status == .completed && reopen1.grantStatus == .active && reopen1.bookmark == pickedInfo)
        precondition(mockBridge.finished(for: "reopen-1")?.data == initialBytes)
        spy.assertBalanced("reopen multi-chunk")
        let updatedBytes = Data("updated in-place content!".utf8)
        let writeHandle = try FileHandle(forWritingTo: docURL)
        try writeHandle.truncate(atOffset: 0)
        try writeHandle.write(contentsOf: updatedBytes)
        try writeHandle.close()
        let reopen2 = background {
            let stream = MobileFileStream(mockBridge.bridge, id: "reopen-2", directory: root.path, scopeAccess: spy.access)
            return reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: stream)
        }
        precondition(reopen2.status == .completed && reopen2.bookmark?.size == Int64(updatedBytes.count))
        precondition(mockBridge.finished(for: "reopen-2")?.data == updatedBytes)
        spy.assertBalanced("reopen after edit")
        let tooSmall = background {
            let stream = MobileFileStream(mockBridge.bridge, id: "reopen-small", directory: root.path, scopeAccess: spy.access)
            return reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 4), stream: stream)
        }
        precondition(tooSmall == MobileFileResult(status: .failed))
        let wrongExt = background {
            let stream = MobileFileStream(mockBridge.bridge, id: "reopen-ext", directory: root.path, scopeAccess: spy.access)
            return reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20, extensions: [".pdf"]), stream: stream)
        }
        precondition(wrongExt == MobileFileResult(status: .failed))
        let preserved = background {
            let stream = MobileFileStream(mockBridge.bridge, id: "reopen-preserved", directory: root.path, scopeAccess: spy.access)
            return reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: stream)
        }
        precondition(preserved.status == .completed && mockBridge.finished(for: "reopen-preserved")?.data == updatedBytes)
        spy.assertBalanced("reopen bounds")
        do {
            let staleDir = root.appendingPathComponent("stale-store", isDirectory: true)
            let staleDoc = docsDir.appendingPathComponent("stale.txt")
            try Data("stale refresh payload".utf8).write(to: staleDoc)
            let v1Token = Data("bookmark-v1".utf8)
            let v2Token = Data("bookmark-v2".utf8)
            var generation = 0
            let staleStore = MobileBookmarkStore(baseDirectory: staleDir, scopeAccess: spy.access, createBookmarkData: { _ in
                    generation += 1
                    return generation == 1 ? v1Token : v2Token
                }, resolveBookmarkData: { data in
                    if data == v1Token { return (staleDoc, true) }
                    if data == v2Token { return (staleDoc, false) }
                    throw CocoaError(.fileNoSuchFile)
                })
            let res = staleStore.createBookmark(for: staleDoc, pick: pick)
            guard let staleInfo = res.result.bookmark else { preconditionFailure("create stale bookmark") }
            res.rollback?.commit()
            let beforeJSON = try String(contentsOf: staleStore.storeURL, encoding: .utf8)
            precondition(beforeJSON.contains(v1Token.base64EncodedString()))
            let staleReopen = background {
                let stream = MobileFileStream(mockBridge.bridge, id: "stale-reopen", directory: root.path, scopeAccess: spy.access)
                return staleStore.reopenBookmark(.init(bookmarkId: staleInfo.id, maxBytes: 1024), stream: stream)
            }
            precondition(staleReopen.status == .completed && staleReopen.bookmark?.id == staleInfo.id)
            let afterJSON = try String(contentsOf: staleStore.storeURL, encoding: .utf8)
            precondition(afterJSON.contains(v2Token.base64EncodedString()) && !afterJSON.contains(v1Token.base64EncodedString()))
            spy.assertBalanced("stale refresh")
        }
        do {
            let execDir = docsDir.appendingPathComponent("exec-only", isDirectory: true)
            try FileManager.default.createDirectory(at: execDir, withIntermediateDirectories: true)
            defer { _ = chmod(execDir.path, 0o700) }
            let hiddenFile = execDir.appendingPathComponent("guarded.txt")
            try Data("inside 0111 dir".utf8).write(to: hiddenFile)
            precondition(chmod(execDir.path, 0o111) == 0)
            let execStoreDir = root.appendingPathComponent("exec-store", isDirectory: true)
            let execStore = MobileBookmarkStore(baseDirectory: execStoreDir, scopeAccess: spy.access)
            let execPick = execStore.createBookmark(for: hiddenFile, pick: pick)
            guard execPick.result.status == .completed, let execInfo = execPick.result.bookmark else { preconditionFailure("O_SEARCH failed through 0111 directory: \(execPick.result)") }
            execPick.rollback?.commit()
            let execList = execStore.listBookmarks()
            precondition(execList.bookmarks == [execInfo])
            let execReopen = background {
                let stream = MobileFileStream(mockBridge.bridge, id: "exec-reopen", directory: root.path, scopeAccess: spy.access)
                return execStore.reopenBookmark(.init(bookmarkId: execInfo.id, maxBytes: 1024), stream: stream)
            }
            precondition(execReopen.status == .completed && mockBridge.finished(for: "exec-reopen")?.data == Data("inside 0111 dir".utf8))
            spy.assertBalanced("0111 ancestor")
        }
        do {
            let coordDoc = docsDir.appendingPathComponent("coordinated.txt")
            try Data("before-write".utf8).write(to: coordDoc)
            let coordStore = MobileBookmarkStore(baseDirectory: root.appendingPathComponent("coord-store", isDirectory: true), scopeAccess: spy.access)
            let cPick = coordStore.createBookmark(for: coordDoc, pick: pick)
            guard let cInfo = cPick.result.bookmark else { preconditionFailure("pick coordinated doc") }
            cPick.rollback?.commit()
            let writerHolding = DispatchSemaphore(value: 0)
            let releaseWriter = DispatchSemaphore(value: 0)
            let writerDone = DispatchSemaphore(value: 0)
            let afterContent = Data("after-coordinated-write-complete".utf8)
            DispatchQueue.global(qos: .userInitiated).async {
                var coordErr: NSError?
                NSFileCoordinator(filePresenter: nil).coordinate(writingItemAt: coordDoc, options: [], error: &coordErr) { dest in
                    writerHolding.signal()
                    _ = releaseWriter.wait(timeout: .now() + 5)
                    if let fh = try? FileHandle(forWritingTo: dest) {
                        try? fh.truncate(atOffset: 0)
                        try? fh.write(contentsOf: afterContent)
                        try? fh.close()
                    }
                }
                writerDone.signal()
            }
            precondition(writerHolding.wait(timeout: .now() + 5) == .success)
            let readDone = DispatchSemaphore(value: 0)
            var readFinishedBeforeRelease = false
            var coordOutcome: MobileFileResult?
            DispatchQueue.global(qos: .userInitiated).async {
                let stream = MobileFileStream(mockBridge.bridge, id: "coord-reopen", directory: root.path, scopeAccess: spy.access)
                coordOutcome = coordStore.reopenBookmark(.init(bookmarkId: cInfo.id, maxBytes: 1024), stream: stream)
                readDone.signal()
            }
            if readDone.wait(timeout: .now() + 0.1) == .success { readFinishedBeforeRelease = true }
            precondition(!readFinishedBeforeRelease, "reopen bypassed NSFileCoordinator write lock")
            releaseWriter.signal()
            precondition(writerDone.wait(timeout: .now() + 5) == .success)
            precondition(readDone.wait(timeout: .now() + 5) == .success)
            precondition(coordOutcome?.status == .completed)
            precondition(mockBridge.finished(for: "coord-reopen")?.data == afterContent)
            spy.assertBalanced("NSFileCoordinator read")
        }
        precondition(chmod(docURL.path, 0o000) == 0)
        defer { _ = chmod(docURL.path, 0o600) }
        let revList = reloaded.listBookmarks()
        precondition(revList.bookmarks?.count == 1 && revList.bookmarks?[0].status == "revoked")
        let revReopen = background {
            let stream = MobileFileStream(mockBridge.bridge, id: "reopen-rev", directory: root.path, scopeAccess: spy.access)
            return reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: stream)
        }
        precondition(revReopen == MobileFileResult(status: .denied, grantStatus: .revoked))
        precondition(reloaded.listBookmarks().bookmarks?.isEmpty == true)
        precondition(chmod(docURL.path, 0o600) == 0)
        spy.assertBalanced("chmod 000")
        let symTarget = docsDir.appendingPathComponent("secret.txt")
        try Data("secret".utf8).write(to: symTarget)
        for (label, mutate) in [("deleted", { (u: URL) throws in try FileManager.default.removeItem(at: u) }), ("replaced-inode", { (u: URL) throws in
                let tmp = docsDir.appendingPathComponent("new-\(UUID().uuidString).txt")
                try Data("new".utf8).write(to: tmp)
                precondition(rename(tmp.path, u.path) == 0)
            }), ("replaced-symlink", { (u: URL) throws in
                try FileManager.default.removeItem(at: u)
                try FileManager.default.createSymbolicLink(at: u, withDestinationURL: symTarget)
            }), ] as [(String, (URL) throws -> Void)] {
            let u = docsDir.appendingPathComponent("\(label).txt")
            try Data("initial".utf8).write(to: u)
            let c = store.createBookmark(for: u, pick: pick)
            guard let info = c.result.bookmark else { preconditionFailure("pick \(label)") }
            c.rollback?.commit()
            try mutate(u)
            let l = store.listBookmarks()
            precondition(l.bookmarks?.count == 1 && l.bookmarks?[0].status == "expired", "\(label) list expired")
            let r = background {
                let stream = MobileFileStream(mockBridge.bridge, id: "reopen-\(label)", directory: root.path, scopeAccess: spy.access)
                return store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 1024), stream: stream)
            }
            precondition(r == MobileFileResult(status: .failed, grantStatus: .expired), "\(label) reopen expired")
            precondition(store.listBookmarks().bookmarks?.isEmpty == true, "\(label) pruned")
        }
        spy.assertBalanced("mutations")
        let directLink = docsDir.appendingPathComponent("direct-link.txt")
        try FileManager.default.createSymbolicLink(at: directLink, withDestinationURL: symTarget)
        let realSub = docsDir.appendingPathComponent("real-sub", isDirectory: true)
        try FileManager.default.createDirectory(at: realSub, withIntermediateDirectories: true)
        let subFile = realSub.appendingPathComponent("inside.txt")
        try Data("inside".utf8).write(to: subFile)
        let linkDir = docsDir.appendingPathComponent("link-dir")
        try FileManager.default.createSymbolicLink(at: linkDir, withDestinationURL: realSub)
        let ancestorLink = linkDir.appendingPathComponent("inside.txt")
        let dirAsTxt = docsDir.appendingPathComponent("folder.txt", isDirectory: true)
        try FileManager.default.createDirectory(at: dirAsTxt, withIntermediateDirectories: true)
        let fifo = docsDir.appendingPathComponent("pipe.txt")
        precondition(mkfifo(fifo.path, 0o600) == 0)
        let aliasFile = docsDir.appendingPathComponent("alias.txt")
        let aliasData = try symTarget.bookmarkData(options: .suitableForBookmarkFile, includingResourceValuesForKeys: nil, relativeTo: nil)
        try URL.writeBookmarkData(aliasData, to: aliasFile)
        let wrongExtFile = docsDir.appendingPathComponent("bad.bin")
        try Data("bin".utf8).write(to: wrongExtFile)
        for badURL in [directLink, ancestorLink, dirAsTxt, fifo, aliasFile, wrongExtFile] {
            let res = store.createBookmark(for: badURL, pick: pick)
            precondition(res.result == MobileFileResult(status: .failed) && res.rollback == nil)
        }
        let oversized = store.createBookmark(for: symTarget, pick: .init(title: "Tiny", extensions: [".txt"], maxBytes: 2))
        precondition(oversized.result == MobileFileResult(status: .failed) && oversized.rollback == nil)
        precondition(store.listBookmarks().bookmarks?.isEmpty == true)
        spy.assertBalanced("rejected picks")
        var ids: [String] = []
        for i in 0..<32 {
            let f = docsDir.appendingPathComponent("cap-\(i).txt")
            try Data("item \(i)".utf8).write(to: f)
            let r = store.createBookmark(for: f, pick: pick)
            guard let info = r.result.bookmark else { preconditionFailure("cap \(i)") }
            r.rollback?.commit()
            ids.append(info.id)
        }
        precondition(!store.canAddBookmark())
        let extra = docsDir.appendingPathComponent("cap-32.txt")
        try Data("33rd".utf8).write(to: extra)
        precondition(store.createBookmark(for: extra, pick: pick).result == MobileFileResult(status: .failed))
        precondition(store.listBookmarks().bookmarks?.count == 32)
        precondition(store.forgetBookmark(.init(bookmarkId: ids[0])) == MobileFileResult(status: .completed, grantStatus: .revoked))
        precondition(store.forgetBookmark(.init(bookmarkId: ids[0])) == MobileFileResult(status: .completed, grantStatus: .revoked))
        precondition(store.canAddBookmark())
        let extraOK = store.createBookmark(for: extra, pick: pick)
        precondition(extraOK.result.status == .completed)
        extraOK.rollback?.commit()
        spy.assertBalanced("cap and forget")
        let corruptDir = root.appendingPathComponent("corrupt-store", isDirectory: true)
        try FileManager.default.createDirectory(at: corruptDir, withIntermediateDirectories: true)
        let corruptStore = MobileBookmarkStore(baseDirectory: corruptDir, scopeAccess: spy.access)
        for payload in [Data("{bad".utf8), Data(#"{"version":1,"bookmarks":[],"extra":true}"#.utf8), Data(#"{"version":2,"bookmarks":[]}"#.utf8), Data(repeating: 0x20, count: (256 << 10) + 16),
            Data(#"{"version":1,"bookmarks":[{"id":"bm-0123456789abcdef0123456789abcdef","bookmarkData":"AQ==","canonicalPath":"/tmp/a.txt","name":"a.txt","mediaType":"text/plain","size":1,"device":1,"inode":1},{"id":"bm-0123456789abcdef0123456789abcdef","bookmarkData":"AQ==","canonicalPath":"/tmp/a.txt","name":"a.txt","mediaType":"text/plain","size":1,"device":1,"inode":1}]}"#.utf8),
        ] {
            try payload.write(to: corruptStore.storeURL)
            precondition(!corruptStore.canAddBookmark())
            precondition(corruptStore.listBookmarks() == MobileFileResult(status: .failed))
            precondition(corruptStore.createBookmark(for: symTarget, pick: pick).result == MobileFileResult(status: .failed))
            let cReopen = background {
                let stream = MobileFileStream(mockBridge.bridge, id: "corrupt", directory: root.path, scopeAccess: spy.access)
                return corruptStore.reopenBookmark(.init(bookmarkId: "bm-0123456789abcdef0123456789abcdef", maxBytes: 1024), stream: stream)
            }
            precondition(cReopen == MobileFileResult(status: .failed))
            precondition(corruptStore.forgetBookmark(.init(bookmarkId: "bm-0123456789abcdef0123456789abcdef")) == MobileFileResult(status: .failed))
            let onDisk = try Data(contentsOf: corruptStore.storeURL)
            precondition(onDisk == payload)
        }
        spy.assertBalanced("corrupt store")
        let rbStore = MobileBookmarkStore(baseDirectory: root.appendingPathComponent("rb-store", isDirectory: true), scopeAccess: spy.access)
        do {
            let c = rbStore.createBookmark(for: symTarget, pick: pick)
            precondition(c.result.status == .completed && c.rollback != nil)
        }
        precondition(rbStore.listBookmarks().bookmarks?.isEmpty == true)
    }
    static func main() throws {
        testHelloNegotiation()
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("gofastr-ios-bm-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        try testStoreAndSecurityInvariants(in: root)
    }
}
`

const bookmarkPickerLifecycleChecks = `
final class StreamSpy {
    private let lock = NSLock()
    private var cancelled: Set<String> = []
    private var released: Set<String> = []
    var onWrite: (() -> Void)?
    var onCancel: (() -> Void)?
    var wasCancelled: Bool { lock.withLock { !cancelled.isEmpty } }
    var wasReleased: Bool { lock.withLock { !released.isEmpty } }
    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(chunkSize: 16, beginImport: { _, _, _, _ in }, writeImport: { [self] id, _ in
                if lock.withLock({ cancelled.contains(id) }) { throw CocoaError(.userCancelled) }
                onWrite?()
            }, finishImport: { [self] id in
                if lock.withLock({ cancelled.contains(id) }) { throw CocoaError(.userCancelled) }
            }, finishMultiImport: { _ in }, readExport: { _ in Data() }, check: { [self] id in
                if lock.withLock({ cancelled.contains(id) }) { throw CocoaError(.userCancelled) }
            }, cancel: { [self] id in
                lock.withLock { _ = cancelled.insert(id) }
                onCancel?()
            }, release: { [self] id in
                lock.withLock { _ = released.insert(id) }
            })
    }
}
@main
enum BookmarkLifecycleChecks {
    static func waitFor(_ condition: () -> Bool) {
        let deadline = Date().addingTimeInterval(5)
        while !condition() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(condition(), "timed out waiting for lifecycle condition")
    }
    static func main() throws {
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("bm-life-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: root) }
        let doc = root.appendingPathComponent("note.txt")
        try Data(repeating: 0x41, count: 64).write(to: doc)
        let storeDir = root.appendingPathComponent("store", isDirectory: true)
        switch CommandLine.arguments[1] {
        case "unsupported":
            let store = MobileBookmarkStore(baseDirectory: storeDir)
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            for req in [MobileFiles(id: "p", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024)),
                MobileFiles(id: "r", reopenBookmark: .init(bookmarkId: "bm-0123456789abcdef0123456789abcdef", maxBytes: 1024)), MobileFiles(id: "l", listBookmarks: .init()),
                MobileFiles(id: "f", forgetBookmark: .init(bookmarkId: "bm-0123456789abcdef0123456789abcdef")), ] {
                var got: [MobileFileStatus] = []
                precondition(foreground.show(req, identifier: "id-\(req.id)", from: source, fileStreams: StreamSpy().bridge, bookmarkStore: store, bookmarksSupported: false) { res, rb in
                    precondition(rb == nil)
                    got.append(res.status)
                    foreground.finish("id-\(req.id)", restoreFocus: false) {}
                })
                precondition(got == [.unsupported] && source.presentedViewController == nil)
            }
        case "user-cancel":
            let store = MobileBookmarkStore(baseDirectory: storeDir)
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            var got: [MobileFileStatus] = []
            let req = MobileFiles(id: "pick", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            precondition(foreground.show(req, identifier: "u-cancel", from: source, fileStreams: StreamSpy().bridge, bookmarkStore: store, bookmarksSupported: true) { res, rb in
                precondition(rb == nil)
                got.append(res.status)
            })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            precondition(!picker.asCopy && !picker.allowsMultipleSelection)
            let task = picker.delegate as! MobileFileTask
            task.documentPickerWasCancelled(picker)
            task.presentationControllerDidDismiss(picker.presentationController!)
            precondition(got == [.cancelled])
            precondition(store.listBookmarks().bookmarks?.isEmpty == true)
            foreground.finish("u-cancel", restoreFocus: false) {}
        case "background-rollback":
            let persisted = DispatchSemaphore(value: 0)
            let store = MobileBookmarkStore(baseDirectory: storeDir, createBookmarkData: { url in
                    let data = try MobileBookmarkStore.defaultCreateBookmarkData(url)
                    DispatchQueue.global().asyncAfter(deadline: .now() + 0.02) { persisted.signal() }
                    return data
                })
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            var got: [MobileFileStatus] = []
            let req = MobileFiles(id: "pick", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            precondition(foreground.show(req, identifier: "bg-rb", from: source, fileStreams: StreamSpy().bridge, bookmarkStore: store, bookmarksSupported: true) { res, rb in
                rb?.cancelBeforeSend()
                got.append(res.status)
            })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            let task = picker.delegate as! MobileFileTask
            task.documentPicker(picker, didPickDocumentsAt: [doc])
            precondition(persisted.wait(timeout: .now() + 5) == .success)
            let deadline = Date().addingTimeInterval(5)
            while (store.listBookmarks().bookmarks?.isEmpty ?? true) && Date() < deadline { Thread.sleep(forTimeInterval: 0.005) }
            precondition(store.listBookmarks().bookmarks?.count == 1, "worker persisted bookmark before main pump")
            foreground.suspendFileStreams()
            precondition(got == [.cancelled], "background settled immediately as cancelled")
            precondition(store.listBookmarks().bookmarks?.isEmpty == true, "synchronous rollback left zero orphans")
            foreground.finish("bg-rb", restoreFocus: false) {}
            waitFor { got.count == 1 }
        case "owner-rollback":
            let store = MobileBookmarkStore(baseDirectory: storeDir)
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            var got: [MobileFileStatus] = []
            let req = MobileFiles(id: "pick", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            precondition(foreground.show(req, identifier: "own-rb", from: source, fileStreams: StreamSpy().bridge, bookmarkStore: store, bookmarksSupported: true) { res, rb in
                rb?.cancelBeforeSend()
                got.append(res.status)
            })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            let task = picker.delegate as! MobileFileTask
            task.documentPicker(picker, didPickDocumentsAt: [doc])
            let deadline = Date().addingTimeInterval(5)
            while (store.listBookmarks().bookmarks?.isEmpty ?? true) && Date() < deadline { Thread.sleep(forTimeInterval: 0.005) }
            foreground.cancelFileStream(ownedBy: source)
            precondition(got == [.cancelled])
            precondition(store.listBookmarks().bookmarks?.isEmpty == true, "owner loss rolled back bookmark synchronously")
            foreground.finish("own-rb", restoreFocus: false) {}
        case "stop-drain-rollback":
            let inWorker = DispatchSemaphore(value: 0)
            let releaseWorker = DispatchSemaphore(value: 0)
            let store = MobileBookmarkStore(baseDirectory: storeDir, createBookmarkData: { url in
                    inWorker.signal()
                    precondition(releaseWorker.wait(timeout: .now() + 5) == .success, "worker gate timed out")
                    return try MobileBookmarkStore.defaultCreateBookmarkData(url)
                })
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            let req = MobileFiles(id: "pick", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            precondition(foreground.show(req, identifier: "stop-rb", from: source, fileStreams: StreamSpy().bridge, bookmarkStore: store, bookmarksSupported: true) { _, rb in rb?.cancelBeforeSend() })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            let task = picker.delegate as! MobileFileTask
            task.documentPicker(picker, didPickDocumentsAt: [doc])
            precondition(inWorker.wait(timeout: .now() + 5) == .success)
            foreground.cancel()
            precondition(foreground.isActive, "foreground slot stayed retained while draining in-flight bookmark persistence")
            releaseWorker.signal()
            waitFor { !foreground.isActive }
            precondition(store.listBookmarks().bookmarks?.isEmpty == true, "async teardown drain left zero orphans")
        case "reopen-cancel":
            let store = MobileBookmarkStore(baseDirectory: storeDir)
            let created = store.createBookmark(for: doc, pick: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            guard let info = created.result.bookmark else { preconditionFailure("seed bookmark") }
            created.rollback?.commit()
            let spy = StreamSpy()
            let blocked = DispatchSemaphore(value: 0)
            let unblock = DispatchSemaphore(value: 0)
            spy.onWrite = {
                blocked.signal()
                _ = unblock.wait(timeout: .now() + 5)
            }
            spy.onCancel = { unblock.signal() }
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            var got: [MobileFileStatus] = []
            let req = MobileFiles(id: "reopen", reopenBookmark: .init(bookmarkId: info.id, maxBytes: 1024))
            precondition(foreground.show(req, identifier: "re-c", from: source, fileStreams: spy.bridge, bookmarkStore: store, bookmarksSupported: true) { res, _ in got.append(res.status) })
            precondition(blocked.wait(timeout: .now() + 5) == .success)
            foreground.suspendFileStreams()
            waitFor { got == [.cancelled] }
            precondition(spy.wasCancelled && spy.wasReleased)
            foreground.finish("re-c", restoreFocus: false) {}
            precondition(store.listBookmarks().bookmarks?.count == 1, "cancelled reopen preserves valid bookmark")
        case "single-active":
            let store = MobileBookmarkStore(baseDirectory: storeDir)
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            let req = MobileFiles(id: "pick", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            precondition(foreground.show(req, identifier: "first", from: source, fileStreams: StreamSpy().bridge, bookmarkStore: store, bookmarksSupported: true) { _, _ in })
            precondition(!foreground.show(MobileFiles(id: "list", listBookmarks: .init()), identifier: "second", from: source, fileStreams: StreamSpy().bridge, bookmarkStore: store, bookmarksSupported: true) { _, _ in })
            foreground.cancel()
            precondition(!foreground.isActive)
        default:
            preconditionFailure("unknown bookmark lifecycle case")
        }
    }
}
`

const bookmarkCatalystChecks = `
import UIKit
final class BookmarkTestAppDelegate: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let cfg = UISceneConfiguration(name: nil, sessionRole: session.role)
        cfg.delegateClass = BookmarkTestSceneDelegate.self
        return cfg
    }
}
final class BookmarkTestSceneDelegate: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        let w = UIWindow(windowScene: scene as! UIWindowScene)
        window = w
        RunLoop.main.perform {
            BookmarkCatalystRunner.run(window: w)
            exit(EXIT_SUCCESS)
        }
    }
}
@main
enum BookmarkCatalystRunner {
    private static let pipeLock = NSLock()
    static func expect(_ cond: Bool, _ msg: String) {
        guard cond else {
            FileHandle.standardError.write(Data(("FAIL: " + msg + "\n").utf8))
            exit(EXIT_FAILURE)
        }
    }
    static func wait(_ msg: String, _ ready: () -> Bool) {
        let deadline = Date().addingTimeInterval(10)
        while !ready() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        expect(ready(), msg)
    }
    static func exchange(_ line: String) throws -> String {
        pipeLock.lock()
        defer { pipeLock.unlock() }
        FileHandle.standardOutput.write(Data((line + "\n").utf8))
        guard let reply = readLine() else { throw NSError(domain: "BookmarkPipe", code: 1) }
        return reply
    }
    static func makePipeStreams() -> GofastrIOSFileStreams {
        func sendStream(_ payload: [String: Any]) throws {
            let data = try JSONSerialization.data(withJSONObject: payload)
            let reply = try exchange("STREAM:" + String(decoding: data, as: UTF8.self))
            let obj = (try? JSONSerialization.jsonObject(with: Data(reply.utf8))) as? [String: Any]
            if let err = obj?["error"] as? String { throw NSError(domain: "StreamBridge", code: 1, userInfo: [NSLocalizedDescriptionKey: err]) }
        }
        return GofastrIOSFileStreams(chunkSize: 16 << 10, beginImport: { id, dir, name, mediaType in
                try sendStream(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
            }, writeImport: { id, data in
                try sendStream(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
            }, finishImport: { id in
                try sendStream(["op": "finishImport", "id": id])
            }, finishMultiImport: { _ in }, readExport: { _ in Data() }, check: { id in
                try sendStream(["op": "check", "id": id])
            }, cancel: { id in
                try? sendStream(["op": "cancel", "id": id])
            }, release: { id in try? sendStream(["op": "release", "id": id]) })
    }
    static func makeHost(storeDir: URL, legacy: Bool = false) -> MobileHost {
        let streams = makePipeStreams()
        let backend = GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/docs" }, render: { _, _ in "{}" }, dispatch: { _, _, _ in "{}" }, command: { raw in
                try exchange(legacy ? "LEGACY:" + raw : raw)
            }, fileStreams: streams)
        let host = MobileHost(backend, bookmarkStore: MobileBookmarkStore(baseDirectory: storeDir))
        var connected = false
        host.connect { result in
            if case .success(let reply) = result, reply.error == nil { connected = true }
        }
        wait("host connected (legacy=\(legacy))") { connected }
        return host
    }
    static func openScreen(host: MobileHost, window: UIWindow) -> NativeScreenController {
        var opened: MobileReply?
        host.open("/docs") { opened = try? $0.get() }
        wait("opened /docs") { opened != nil }
        let reply = opened!
        expect(reply.error == nil && reply.screen != nil, "open /docs succeeded")
        let screen = NativeScreenController(reply.screen!, host: host, reply: reply)
        let nav = UINavigationController(rootViewController: screen)
        window.rootViewController = nav
        window.makeKeyAndVisible()
        screen.loadViewIfNeeded()
        return screen
    }
    static func run(window: UIWindow) {
        let docURL = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: false)
        let storeDir = URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true)
        do {
            let legacyHost = makeHost(storeDir: storeDir, legacy: true)
            expect(!legacyHost.supportsBookmarks, "downgraded runtime disables bookmarks")
            legacyHost.closeAppEvents()
        }
        do {
            let host = makeHost(storeDir: storeDir)
            expect(host.supportsBookmarks, "modern runtime enables bookmarks")
            let screen = openScreen(host: host, window: window)
            screen.perform("pick-reject")
            wait("pick-reject presented document picker") { screen.presentedViewController is UIDocumentPickerViewController }
            let picker = screen.presentedViewController as! UIDocumentPickerViewController
            let delegate = picker.delegate!
            delegate.documentPicker?(picker, didPickDocumentsAt: [docURL])
            wait("pick-reject settled and foreground freed") { !host.foreground.isActive && !screen.navigationBlocked }
            let afterReject = MobileBookmarkStore(baseDirectory: storeDir).listBookmarks()
            expect(afterReject.bookmarks?.isEmpty == true, "Go validation rejection rolled back newly persisted bookmark")
            screen.closeSession()
            host.closeAppEvents()
        }
        do {
            let host1 = makeHost(storeDir: storeDir)
            let screen1 = openScreen(host: host1, window: window)
            screen1.perform("pick")
            wait("pick presented document picker") { screen1.presentedViewController is UIDocumentPickerViewController }
            let picker = screen1.presentedViewController as! UIDocumentPickerViewController
            picker.delegate?.documentPicker?(picker, didPickDocumentsAt: [docURL])
            wait("pick settled") { !host1.foreground.isActive && !screen1.navigationBlocked }
            screen1.perform("list")
            wait("list settled") { !host1.foreground.isActive && !screen1.navigationBlocked }
            screen1.closeSession()
            host1.closeAppEvents()
            let host2 = makeHost(storeDir: storeDir)
            let screen2 = openScreen(host: host2, window: window)
            screen2.perform("reopen")
            wait("reopen after restart settled") { !host2.foreground.isActive && !screen2.navigationBlocked }
            screen2.perform("forget")
            wait("forget settled") { !host2.foreground.isActive && !screen2.navigationBlocked }
            screen2.perform("reopen")
            wait("reopen after forget settled") { !host2.foreground.isActive && !screen2.navigationBlocked }
            screen2.closeSession()
            host2.closeAppEvents()
        }
    }
    static func main() { UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(BookmarkTestAppDelegate.self)) }
}
`

const folderImportPolicyChecks = `
private func expect(_ condition: Bool, _ message: String) {
    if !condition {
        fputs("FAIL: \(message)\n", stderr)
        exit(1)
    }
}
private final class FolderScopeSpy {
    private let lock = NSLock()
    private(set) var started: [String] = []
    private(set) var stopped: [String] = []
    private(set) var active = 0
    func access(_ url: URL) -> (() -> Void) {
        let name = url.lastPathComponent
        lock.withLock {
            started.append(name)
            active += 1
        }
        var released = false
        return {
            self.lock.withLock {
                guard !released else { return }
                released = true
                self.active -= 1
                self.stopped.append(name)
            }
        }
    }
    func assertBalanced(_ context: String) {
        lock.withLock {
            expect(active == 0, "\(context): leaked \(active) security-scoped resource(s)")
            expect(started.count == stopped.count, "\(context): started \(started.count) != stopped \(stopped.count)")
        }
    }
}
private final class MockFolderBridge {
    struct ImportedFile: Equatable {
        let name: String
        let mediaType: String
        let data: Data
    }
    private let lock = NSLock()
    let chunkSize: Int
    private var openFile: [String: (name: String, mediaType: String, data: Data)] = [:]
    private var staged: [String: [ImportedFile]] = [:]
    private var committed: [String: [ImportedFile]] = [:]
    private var cancelled: Set<String> = []
    private var released: Set<String> = []
    var onWrite: ((String, String, Int) -> Void)?
    var onBeforeFinishMulti: ((String) -> Void)?
    init(chunkSize: Int = 16) { self.chunkSize = chunkSize }
    func simulateGoCancel(_ id: String) {
        lock.withLock { _ = cancelled.insert(id) }
    }
    func committedItems(for id: String) -> [ImportedFile]? {
        lock.withLock { committed[id] }
    }
    func wasReleased(_ id: String) -> Bool {
        lock.withLock { released.contains(id) }
    }
    func hasStaged(_ id: String) -> Bool {
        lock.withLock { openFile[id] != nil || !(staged[id] ?? []).isEmpty }
    }
    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(chunkSize: chunkSize, beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else { throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"]) }
                    guard openFile[id] == nil else { throw MobileFileAccess.Failure.invalid }
                    openFile[id] = (name, mediaType, Data())
                }
            }, writeImport: { [self] id, data in
                let (name, count): (String, Int) = try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else { throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"]) }
                    guard var current = openFile[id] else { throw MobileFileAccess.Failure.invalid }
                    guard !data.isEmpty, data.count <= chunkSize else { throw MobileFileAccess.Failure.invalid }
                    current.data.append(data)
                    openFile[id] = current
                    return (current.name, current.data.count)
                }
                onWrite?(id, name, count)
            }, finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else { throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"]) }
                    guard let current = openFile.removeValue(forKey: id) else { throw MobileFileAccess.Failure.invalid }
                    var list = staged[id] ?? []
                    list.append(ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data))
                    staged[id] = list
                }
            }, finishMultiImport: { [self] id in
                onBeforeFinishMulti?(id)
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else { throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"]) }
                    guard openFile[id] == nil, let list = staged.removeValue(forKey: id), !list.isEmpty else { throw MobileFileAccess.Failure.invalid }
                    committed[id] = list
                }
            }, readExport: { _ in Data() }, check: { [self] id in
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else { throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"]) }
                }
            }, cancel: { [self] id in
                lock.withLock { _ = cancelled.insert(id) }
            }, release: { [self] id in
                lock.withLock {
                    _ = released.insert(id)
                    openFile.removeValue(forKey: id)
                    staged.removeValue(forKey: id)
                }
            })
    }
}
private final class TestFilePresenter: NSObject, NSFilePresenter {
    let presentedItemURL: URL?
    let presentedItemOperationQueue: OperationQueue
    private let lock = NSLock()
    private var _relinquishCount = 0
    let reacquired = DispatchSemaphore(value: 0)
    var relinquishCount: Int { lock.withLock { _relinquishCount } }
    init(url: URL) {
        self.presentedItemURL = url
        let q = OperationQueue()
        q.maxConcurrentOperationCount = 1
        self.presentedItemOperationQueue = q
        super.init()
    }
    func relinquishPresentedItem(toReader reader: @escaping ((() -> Void)?) -> Void) {
        lock.withLock { _relinquishCount += 1 }
        reader { [weak self] in self?.reacquired.signal() }
    }
}
private func writeTree(_ root: URL, _ files: [String: Data]) throws {
    try FileManager.default.createDirectory(at: root, withIntermediateDirectories: true)
    for (rel, data) in files {
        let url = root.appendingPathComponent(rel)
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try data.write(to: url)
    }
}
private func runTransferOffMain(_ rootURL: URL, pick: MobileFolderPick, bridge: MockFolderBridge, id: String, scratchDir: String, scope: FolderScopeSpy
) -> MobileFileStatus {
    let stream = MobileFileStream(bridge.bridge, id: id, directory: scratchDir, scopeAccess: scope.access)
    let done = DispatchSemaphore(value: 0)
    var status: MobileFileStatus = .failed
    DispatchQueue.global(qos: .userInitiated).async {
        status = MobileFolderImport.runTransfer(rootURL, pick: pick, stream: stream, scopeAccess: scope.access)
        done.signal()
    }
    expect(done.wait(timeout: .now() + 30) == .success, "transfer \(id) timed out")
    return status
}
@main
struct FolderImportPolicyMain {
    static func main() throws {
        let args = CommandLine.arguments
        expect(args.count >= 2, "missing work root argument")
        let workRoot = URL(fileURLWithPath: args[1], isDirectory: true)
        let scratch = workRoot.appendingPathComponent("scratch", isDirectory: true).path
        try FileManager.default.createDirectory(atPath: scratch, withIntermediateDirectories: true)
        testDTOAndNegotiation()
        try testTraversalAndBudgets(in: workRoot, scratch: scratch)
        try testSecurityHardening(in: workRoot, scratch: scratch)
        try testCoordinatorPresenterAndGoCancel(in: workRoot, scratch: scratch)
    }
    static func testDTOAndNegotiation() {
        let omittedJSON = #"{"title":"Notes","extensions":[".txt"],"maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096}"#
        let decodedOmitted = try? JSONDecoder().decode(MobileFolderPick.self, from: Data(omittedJSON.utf8))
        expect(decodedOmitted != nil && decodedOmitted!.recursive == false && decodedOmitted!.isValid, "omitted recursive decodes to false and validates")
        let recJSON = #"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":true}"#
        let decodedRec = try? JSONDecoder().decode(MobileFolderPick.self, from: Data(recJSON.utf8))
        expect(decodedRec != nil && decodedRec!.recursive == true && decodedRec!.isValid, "explicit recursive true decodes and validates")
        for badJSON in [#"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":"true"}"#,
            #"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":1}"#, #"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":null}"#, ] {
            let decoded = try? JSONDecoder().decode(MobileFolderPick.self, from: Data(badJSON.utf8))
            expect(decoded == nil, "strict decoder rejected invalid recursive JSON: \(badJSON)")
        }
        let validPick = MobileFolderPick(title: "Choose", extensions: [".txt"], maxFiles: 4, maxBytes: 16, maxTotalBytes: 32, recursive: true)
        expect(validPick.isValid, "valid folder pick accepted")
        for invalid in [MobileFolderPick(title: "", maxFiles: 1, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "   ", maxFiles: 1, maxBytes: 1, maxTotalBytes: 1), MobileFolderPick(title: String(repeating: "a", count: 201), maxFiles: 1, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "bad\ntitle", maxFiles: 1, maxBytes: 1, maxTotalBytes: 1), MobileFolderPick(title: "Choose", maxFiles: 0, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "Choose", maxFiles: 33, maxBytes: 1, maxTotalBytes: 1), MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: 0, maxTotalBytes: 1),
            MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: MobileFolderPick.maxFolderFileBytes + 1, maxTotalBytes: MobileFolderPick.maxFolderTotalBytes),
            MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: 16, maxTotalBytes: 8), MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: 16, maxTotalBytes: MobileFolderPick.maxFolderTotalBytes + 1),
            MobileFolderPick(title: "Choose", extensions: [".TXT"], maxFiles: 1, maxBytes: 16, maxTotalBytes: 16), MobileFolderPick(title: "Choose", extensions: ["txt"], maxFiles: 1, maxBytes: 16, maxTotalBytes: 16), ] {
            expect(!invalid.isValid, "invalid folder pick rejected: \(invalid)")
        }
        let solo = MobileFiles(id: "f", folderPick: validPick)
        expect(solo.isValid && solo.isFolderPick && solo.isStream && solo.usesStreamBridge, "solo folderPick is valid stream")
        let combined = MobileFiles(id: "f", multiPick: MobileMultiPick(title: "M", extensions: nil, maxFiles: 1, maxBytes: 8, maxTotalBytes: 8), folderPick: validPick)
        expect(!combined.isValid, "combined multiPick + folderPick rejected")
        let caps = ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "network/v1": "available"]
        let ops = ["files/v1": ["stream", "multi-import", "bookmarks", "folder-import"], "network/v1": ["status"], ]
        var offer = MobileHelloNegotiation(capabilities: caps, operations: ops)
        expect(MobileFolderImport.contractSupportsFolderImport(capabilities: caps, operations: offer.operations, advertised: true), "advertised contract supports folder-import")
        let explicitNext = offer.retry(protocolError: #"nativeui: invalid operation "folder-import" for capability "files/v1""#)!
        expect(explicitNext.operations["files/v1"] == ["stream", "multi-import", "bookmarks"], "explicit rejection stripped only folder-import")
        expect(explicitNext.operations["network/v1"] == ["status"], "unrelated ops preserved")
        expect(!MobileFolderImport.contractSupportsFolderImport(capabilities: caps, operations: explicitNext.operations, advertised: false), "downgraded contract disables folder-import")
        let reqStreamNext = offer.retry(protocolError: "nativeui: folder import requires streamed files")!
        expect(reqStreamNext.operations["files/v1"] == ["stream", "multi-import", "bookmarks"], "stream requirement error stripped only folder-import")
        offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
        expect(offer.operations["files/v1"] == ["stream", "multi-import", "bookmarks"], "step 1 strips folder-import")
        offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
        expect(offer.operations["files/v1"] == ["stream", "multi-import"], "step 2 strips bookmarks")
        offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
        expect(offer.operations["files/v1"] == ["stream"], "step 3 strips multi-import")
        expect(offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#) == nil, "step 4 terminates")
        expect(!MobileFolderImport.contractSupportsFolderImport(capabilities: ["files/v1": "fallback"], operations: ops, advertised: true), "fallback files/v1 cannot support folder-import")
        expect(!MobileFolderImport.contractSupportsFolderImport(capabilities: caps, operations: ["files/v1": ["folder-import"]], advertised: true), "folder-import without stream rejected")
    }
    static func testTraversalAndBudgets(in root: URL, scratch: String) throws {
        let bridge = MockFolderBridge(chunkSize: 16)
        let scope = FolderScopeSpy()
        let flatRoot = root.appendingPathComponent("flat-tree", isDirectory: true)
        try writeTree(flatRoot, ["z.txt": Data("zeta".utf8), "A.TXT": Data("alpha-upper".utf8), ".txt": Data("dotfile".utf8), "ignore.bin": Data("skip".utf8), "sub/nested.txt": Data("ignored".utf8), ])
        let flatPick = MobileFolderPick(title: "Flat", extensions: [".txt"], maxFiles: 4, maxBytes: 64, maxTotalBytes: 128, recursive: false)
        expect(runTransferOffMain(flatRoot, pick: flatPick, bridge: bridge, id: "flat-1", scratchDir: scratch, scope: scope) == .completed, "flat import succeeds")
        let flatItems = bridge.committedItems(for: "flat-1") ?? []
        expect(flatItems.map(\.name) == [".txt", "A.TXT", "z.txt"], "flat UTF-8 order: \(flatItems.map(\.name))")
        scope.assertBalanced("flat-1")
        let recRoot = root.appendingPathComponent("rec-tree", isDirectory: true)
        try writeTree(recRoot, ["top.txt": Data("0".utf8), "a/b/c/d/depth4.txt": Data("4".utf8), "a/b/c/d/e/depth5.txt": Data("5-skipped".utf8), ])
        let recPick = MobileFolderPick(title: "Rec", extensions: [".txt"], maxFiles: 8, maxBytes: 64, maxTotalBytes: 128, recursive: true)
        expect(runTransferOffMain(recRoot, pick: recPick, bridge: bridge, id: "rec-depth", scratchDir: scratch, scope: scope) == .completed, "recursive depth-4 import succeeds")
        let recItems = bridge.committedItems(for: "rec-depth") ?? []
        expect(recItems.map(\.name) == ["a/b/c/d/depth4.txt", "top.txt"], "depth 4 included and depth 5 skipped: \(recItems.map(\.name))")
        scope.assertBalanced("rec-depth")
        let zeroRoot = root.appendingPathComponent("zero-budget", isDirectory: true)
        try writeTree(zeroRoot, ["a.txt": Data("12345".utf8), "empty.txt": Data(), ])
        let exactPick = MobileFolderPick(title: "Exact", extensions: [".txt"], maxFiles: 2, maxBytes: 5, maxTotalBytes: 5, recursive: false)
        expect(runTransferOffMain(zeroRoot, pick: exactPick, bridge: bridge, id: "zero-exact", scratchDir: scratch, scope: scope) == .completed, "zero-byte file succeeds when remainingTotal == 0")
        let zeroItems = bridge.committedItems(for: "zero-exact") ?? []
        expect(zeroItems.map(\.name) == ["a.txt", "empty.txt"] && zeroItems[1].data.isEmpty, "zero-byte payload preserved")
        scope.assertBalanced("zero-exact")
        let emptyRoot = root.appendingPathComponent("empty-dir", isDirectory: true)
        try FileManager.default.createDirectory(at: emptyRoot, withIntermediateDirectories: true)
        expect(runTransferOffMain(emptyRoot, pick: flatPick, bridge: bridge, id: "empty-1", scratchDir: scratch, scope: scope) == .failed, "empty folder fails")
        expect(bridge.committedItems(for: "empty-1") == nil && bridge.wasReleased("empty-1"), "empty folder released")
        let noMatchRoot = root.appendingPathComponent("no-match", isDirectory: true)
        try writeTree(noMatchRoot, ["a.bin": Data("bin".utf8)])
        expect(runTransferOffMain(noMatchRoot, pick: flatPick, bridge: bridge, id: "nomatch-1", scratchDir: scratch, scope: scope) == .failed, "no-match folder fails")
        expect(bridge.committedItems(for: "nomatch-1") == nil && bridge.wasReleased("nomatch-1"), "no-match released")
        let capRoot = root.appendingPathComponent("caps", isDirectory: true)
        try writeTree(capRoot, ["1.txt": Data("123456".utf8), "2.txt": Data("123456".utf8), "3.txt": Data("123456".utf8), ])
        let countCapPick = MobileFolderPick(title: "Count", extensions: [".txt"], maxFiles: 2, maxBytes: 16, maxTotalBytes: 64)
        expect(runTransferOffMain(capRoot, pick: countCapPick, bridge: bridge, id: "cap-count", scratchDir: scratch, scope: scope) == .failed, "count cap fails")
        expect(bridge.committedItems(for: "cap-count") == nil && bridge.wasReleased("cap-count"), "count cap released")
        let fileCapPick = MobileFolderPick(title: "File", extensions: [".txt"], maxFiles: 4, maxBytes: 4, maxTotalBytes: 64)
        expect(runTransferOffMain(capRoot, pick: fileCapPick, bridge: bridge, id: "cap-file", scratchDir: scratch, scope: scope) == .failed, "per-file cap fails")
        expect(bridge.committedItems(for: "cap-file") == nil && bridge.wasReleased("cap-file"), "per-file cap released")
        let totalCapPick = MobileFolderPick(title: "Total", extensions: [".txt"], maxFiles: 4, maxBytes: 10, maxTotalBytes: 12)
        expect(runTransferOffMain(capRoot, pick: totalCapPick, bridge: bridge, id: "cap-total", scratchDir: scratch, scope: scope) == .failed, "total cap fails")
        expect(bridge.committedItems(for: "cap-total") == nil && bridge.wasReleased("cap-total"), "total cap released")
        let hugeRoot = root.appendingPathComponent("huge-scan", isDirectory: true)
        try FileManager.default.createDirectory(at: hugeRoot, withIntermediateDirectories: true)
        for idx in 0...MobileFolderImport.maxEntriesVisited {
            let entryPath = hugeRoot.appendingPathComponent("f\(idx).bin").path
            let fd = Darwin.open(entryPath, O_CREAT | O_WRONLY | O_TRUNC, 0o600)
            expect(fd >= 0, "create huge scan file \(idx)")
            Darwin.close(fd)
        }
        expect(runTransferOffMain(hugeRoot, pick: flatPick, bridge: bridge, id: "cap-scan", scratchDir: scratch, scope: scope) == .failed, ">8192 scan cap fails batch")
        expect(bridge.committedItems(for: "cap-scan") == nil && bridge.wasReleased("cap-scan"), "scan cap released")
        scope.assertBalanced("traversal-end")
    }
    static func testSecurityHardening(in root: URL, scratch: String) throws {
        let bridge = MockFolderBridge(chunkSize: 8)
        let scope = FolderScopeSpy()
        let pick = MobileFolderPick(title: "Secure", extensions: [".txt"], maxFiles: 8, maxBytes: 1024, maxTotalBytes: 4096, recursive: true)
        let outside = root.appendingPathComponent("outside", isDirectory: true)
        try writeTree(outside, ["secret.txt": Data("secret".utf8)])
        let rootLink = root.appendingPathComponent("linked-root")
        try FileManager.default.createSymbolicLink(at: rootLink, withDestinationURL: outside)
        expect(runTransferOffMain(rootLink, pick: pick, bridge: bridge, id: "sec-root-link", scratchDir: scratch, scope: scope) == .failed, "symlinked root refused")
        let fileLinkRoot = root.appendingPathComponent("file-link-root", isDirectory: true)
        try writeTree(fileLinkRoot, ["ok.txt": Data("ok".utf8)])
        try FileManager.default.createSymbolicLink(at: fileLinkRoot.appendingPathComponent("leak.txt"), withDestinationURL: outside.appendingPathComponent("secret.txt"))
        expect(runTransferOffMain(fileLinkRoot, pick: pick, bridge: bridge, id: "sec-file-link", scratchDir: scratch, scope: scope) == .failed, "symlinked file refused")
        expect(bridge.committedItems(for: "sec-file-link") == nil && bridge.wasReleased("sec-file-link"), "symlinked file released")
        let dirLinkRoot = root.appendingPathComponent("dir-link-root", isDirectory: true)
        try writeTree(dirLinkRoot, ["ok.txt": Data("ok".utf8)])
        try FileManager.default.createSymbolicLink(at: dirLinkRoot.appendingPathComponent("linked-sub"), withDestinationURL: outside)
        expect(runTransferOffMain(dirLinkRoot, pick: pick, bridge: bridge, id: "sec-dir-link", scratchDir: scratch, scope: scope) == .failed, "symlinked subdirectory refused")
        let execAncestor = root.appendingPathComponent("exec-0111", isDirectory: true)
        let insideExec = execAncestor.appendingPathComponent("selected", isDirectory: true)
        try writeTree(insideExec, ["sub/note.txt": Data("via-0111".utf8)])
        try FileManager.default.setAttributes([.posixPermissions: 0o111], ofItemAtPath: execAncestor.path)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execAncestor.path) }
        let execStatus = runTransferOffMain(insideExec, pick: pick, bridge: bridge, id: "sec-0111", scratchDir: scratch, scope: scope)
        try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execAncestor.path)
        expect(execStatus == .completed, "0111 execute-only ancestor succeeds")
        let execItems = bridge.committedItems(for: "sec-0111") ?? []
        expect(execItems.map(\.name) == ["sub/note.txt"] && execItems[0].data == Data("via-0111".utf8), "0111 ancestor imported expected bytes")
        let deniedRoot = root.appendingPathComponent("denied-0000", isDirectory: true)
        try writeTree(deniedRoot, ["a.txt": Data("ok".utf8), "b.txt": Data("secret".utf8)])
        let unreadable = deniedRoot.appendingPathComponent("b.txt")
        try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: unreadable.path)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path) }
        let deniedStatus = runTransferOffMain(deniedRoot, pick: pick, bridge: bridge, id: "sec-0000", scratchDir: scratch, scope: scope)
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path)
        expect(deniedStatus == .denied, "0000 unreadable file reports .denied, got \(deniedStatus)")
        expect(bridge.committedItems(for: "sec-0000") == nil && bridge.wasReleased("sec-0000") && !bridge.hasStaged("sec-0000"), "denied file rolled back earlier staged file")
        let rootPkg = root.appendingPathComponent("RootDoc.rtfd", isDirectory: true)
        try writeTree(rootPkg, ["inside.txt": Data("pkg-secret".utf8)])
        expect(runTransferOffMain(rootPkg, pick: pick, bridge: bridge, id: "sec-root-pkg", scratchDir: scratch, scope: scope) == .failed, "package root refused")
        let nestedPkgParent = root.appendingPathComponent("nested-pkg-parent", isDirectory: true)
        try writeTree(nestedPkgParent, ["visible.txt": Data("ok".utf8), "Nested.rtfd/inside.txt": Data("no".utf8), "Sub.bundle/inside.txt": Data("no".utf8), ])
        expect(runTransferOffMain(nestedPkgParent, pick: pick, bridge: bridge, id: "sec-nested-pkg", scratchDir: scratch, scope: scope) == .completed,
               "folder with nested package imports regular files without descending")
        let pkgItems = bridge.committedItems(for: "sec-nested-pkg") ?? []
        expect(pkgItems.map(\.name) == ["visible.txt"], "nested packages skipped: \(pkgItems.map(\.name))")
        var flagsThrew = false
        do {
            _ = try MobileFolderImport.entryResourceFlags(path: root.appendingPathComponent("does-not-exist").path, isDirectory: false)
        } catch { flagsThrew = true }
        expect(flagsThrew, "entryResourceFlags fails closed on error")
        let aliasRoot = root.appendingPathComponent("alias-root", isDirectory: true)
        try writeTree(aliasRoot, ["ok.txt": Data("ok".utf8)])
        let aliasURL = aliasRoot.appendingPathComponent("alias.txt")
        let aliasData = try outside.appendingPathComponent("secret.txt").bookmarkData(options: .suitableForBookmarkFile, includingResourceValuesForKeys: nil, relativeTo: nil)
        try URL.writeBookmarkData(aliasData, to: aliasURL)
        expect(runTransferOffMain(aliasRoot, pick: pick, bridge: bridge, id: "sec-alias", scratchDir: scratch, scope: scope) == .failed, "Finder alias refused in scan")
        let xattrAliasFile = root.appendingPathComponent("xattr-alias.txt")
        try Data("plain".utf8).write(to: xattrAliasFile)
        var finderInfo = [UInt8](repeating: 0, count: 32)
        finderInfo[8] = 0x80 // kIsAlias high byte (0x8000)
        finderInfo[9] = 0x00
        let setRes = finderInfo.withUnsafeBytes { raw -> Int32 in setxattr(xattrAliasFile.path, "com.apple.FinderInfo", raw.baseAddress, raw.count, 0, 0) }
        expect(setRes == 0, "set FinderInfo kIsAlias xattr")
        let aliasFD = Darwin.open(xattrAliasFile.path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        expect(aliasFD >= 0, "opened xattr alias file")
        defer { Darwin.close(aliasFD) }
        var aliasFDRejected = false
        do {
            try MobileFolderImport.verifyRegularFileDescriptor(aliasFD)
        } catch { aliasFDRejected = true }
        expect(aliasFDRejected, "verifyRegularFileDescriptor rejects kIsAlias FinderInfo xattr")
        let fifoRoot = root.appendingPathComponent("fifo-root", isDirectory: true)
        try writeTree(fifoRoot, ["ok.txt": Data("ok".utf8)])
        expect(mkfifo(fifoRoot.appendingPathComponent("pipe.txt").path, 0o600) == 0, "created test FIFO")
        expect(runTransferOffMain(fifoRoot, pick: pick, bridge: bridge, id: "sec-fifo", scratchDir: scratch, scope: scope) == .failed, "FIFO refused without blocking")
        let growthRoot = root.appendingPathComponent("growth-root", isDirectory: true)
        let growthPayload = Data(repeating: UInt8(ascii: "A"), count: 32)
        try writeTree(growthRoot, ["a.txt": Data("first".utf8), "b.txt": growthPayload])
        let growthTarget = growthRoot.appendingPathComponent("b.txt")
        var grewOnce = false
        bridge.onWrite = { id, name, _ in
            if id == "sec-growth" && name == "b.txt" && !grewOnce {
                grewOnce = true
                if let handle = try? FileHandle(forWritingTo: growthTarget) {
                    _ = try? handle.seekToEnd()
                    try? handle.write(contentsOf: Data("EXTRA".utf8))
                    try? handle.close()
                }
            }
        }
        expect(runTransferOffMain(growthRoot, pick: pick, bridge: bridge, id: "sec-growth", scratchDir: scratch, scope: scope) == .failed, "mid-copy growth rejected")
        expect(grewOnce && bridge.committedItems(for: "sec-growth") == nil && bridge.wasReleased("sec-growth") && !bridge.hasStaged("sec-growth"), "mid-copy growth rolled back whole batch")
        let overwriteRoot = root.appendingPathComponent("overwrite-root", isDirectory: true)
        let origPayload = Data(repeating: UInt8(ascii: "X"), count: 32)
        try writeTree(overwriteRoot, ["a.txt": Data("first".utf8), "b.txt": origPayload])
        let overwriteTarget = overwriteRoot.appendingPathComponent("b.txt")
        var overwroteOnce = false
        bridge.onWrite = { id, name, _ in
            if id == "sec-overwrite" && name == "b.txt" && !overwroteOnce {
                overwroteOnce = true
                let fd = Darwin.open(overwriteTarget.path, O_WRONLY)
                if fd >= 0 {
                    let replacement = [UInt8](repeating: UInt8(ascii: "Y"), count: 32)
                    _ = replacement.withUnsafeBytes { raw in pwrite(fd, raw.baseAddress!, raw.count, 0) }
                    var st = stat()
                    if fstat(fd, &st) == 0 {
                        var times = [timespec(tv_sec: st.st_atimespec.tv_sec, tv_nsec: st.st_atimespec.tv_nsec), timespec(tv_sec: st.st_mtimespec.tv_sec + 2, tv_nsec: st.st_mtimespec.tv_nsec), ]
                        _ = futimens(fd, &times)
                    }
                    Darwin.close(fd)
                }
            }
        }
        expect(runTransferOffMain(overwriteRoot, pick: pick, bridge: bridge, id: "sec-overwrite", scratchDir: scratch, scope: scope) == .failed, "mid-copy same-size overwrite rejected before FinishImport")
        expect(overwroteOnce && bridge.committedItems(for: "sec-overwrite") == nil && bridge.wasReleased("sec-overwrite") && !bridge.hasStaged("sec-overwrite"), "same-size overwrite rolled back whole batch")
        bridge.onWrite = nil
        scope.assertBalanced("security-end")
    }
    static func testCoordinatorPresenterAndGoCancel(in root: URL, scratch: String) throws {
        let bridge = MockFolderBridge(chunkSize: 16)
        let scope = FolderScopeSpy()
        let pick = MobileFolderPick(title: "Coord", extensions: [".txt"], maxFiles: 4, maxBytes: 1024, maxTotalBytes: 2048)
        let coordRoot = root.appendingPathComponent("coord-root", isDirectory: true)
        try writeTree(coordRoot, ["doc.txt": Data("coordinated-bytes".utf8)])
        let canonicalRoot = coordRoot.resolvingSymlinksInPath()
        let docURL = canonicalRoot.appendingPathComponent("doc.txt")
        let presenter = TestFilePresenter(url: docURL)
        NSFileCoordinator.addFilePresenter(presenter)
        defer { NSFileCoordinator.removeFilePresenter(presenter) }
        let coordStatus = runTransferOffMain(canonicalRoot, pick: pick, bridge: bridge, id: "coord-1", scratchDir: scratch, scope: scope)
        expect(coordStatus == .completed, "coordinated folder transfer succeeded")
        expect(presenter.relinquishCount >= 1, "NSFilePresenter relinquished to reader during transfer")
        expect(presenter.reacquired.wait(timeout: .now() + 10) == .success, "NSFilePresenter reacquired cleanly without races")
        scope.assertBalanced("coord-1")
        let cancelRoot = root.appendingPathComponent("go-cancel-root", isDirectory: true)
        try writeTree(cancelRoot, ["a.txt": Data("alpha".utf8), "b.txt": Data("beta".utf8)])
        bridge.onBeforeFinishMulti = { id in
            if id == "go-cancel-commit" { bridge.simulateGoCancel(id) }
        }
        let cancelStatus = runTransferOffMain(cancelRoot, pick: pick, bridge: bridge, id: "go-cancel-commit", scratchDir: scratch, scope: scope)
        bridge.onBeforeFinishMulti = nil
        expect(cancelStatus == .cancelled, "Go-side cancellation before FinishMultiImport mapped to .cancelled, got \(cancelStatus)")
        expect(bridge.committedItems(for: "go-cancel-commit") == nil && bridge.wasReleased("go-cancel-commit") && !bridge.hasStaged("go-cancel-commit"), "Go-side cancellation discarded staged files")
        scope.assertBalanced("go-cancel-commit")
    }
}
`

const folderImportCatalystHarness = `
import Foundation
import UIKit
import UniformTypeIdentifiers
private func expect(_ condition: Bool, _ message: String) {
    if !condition {
        fputs("FAIL: \(message)\n", stderr)
        exit(1)
    }
}
private final class WirePipe {
    private let lock = NSLock()
    func exchange(_ line: String) throws -> String {
        lock.lock()
        defer { lock.unlock() }
        guard let data = (line + "\n").data(using: .utf8) else { throw NSError(domain: "WirePipe", code: 1) }
        FileHandle.standardOutput.write(data)
        guard let reply = readLine() else { throw NSError(domain: "WirePipe", code: 2) }
        return reply
    }
}
private func makePipeFileStreams(_ pipe: WirePipe) -> GofastrIOSFileStreams {
    func send(_ payload: [String: Any]) throws {
        let json = String(decoding: try JSONSerialization.data(withJSONObject: payload), as: UTF8.self)
        let raw = try pipe.exchange("STREAM:" + json)
        let obj = (try? JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any]) ?? [:]
        if let err = obj["error"] as? String { throw NSError(domain: "iosfilebind", code: 1, userInfo: [NSLocalizedDescriptionKey: err]) }
    }
    return GofastrIOSFileStreams(chunkSize: 32 << 10, beginImport: { id, dir, name, mediaType in
            try send(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        }, writeImport: { id, data in
            try send(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
        }, finishImport: { id in
            try send(["op": "finishImport", "id": id])
        }, finishMultiImport: { id in
            try send(["op": "finishMultiImport", "id": id])
        }, readExport: { _ in Data() }, check: { id in
            try send(["op": "check", "id": id])
        }, cancel: { id in
            try? send(["op": "cancel", "id": id])
        }, release: { id in try? send(["op": "release", "id": id]) })
}
private func makeBackend(_ pipe: WirePipe, prefix: String = "", streams: GofastrIOSFileStreams?) -> GofastrNativeBackend {
    GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/files" }, render: { _, _ in "{}" }, dispatch: { _, _, _ in "{}" }, command: { cmd in try pipe.exchange(prefix + cmd) }, fileStreams: streams)
}
private final class CatalystScopeSpy {
    private let lock = NSLock()
    private(set) var started = 0
    private(set) var stopped = 0
    private(set) var active = 0
    func access(_ url: URL) -> (() -> Void) {
        lock.withLock {
            started += 1
            active += 1
        }
        var released = false
        return {
            self.lock.withLock {
                guard !released else { return }
                released = true
                self.active -= 1
                self.stopped += 1
            }
        }
    }
    func assertBalanced(_ context: String) {
        lock.withLock { expect(active == 0 && started == stopped && started > 0, "\(context): scope active=\(active) started=\(started) stopped=\(stopped)") }
    }
}
private final class StubFolderPickerPresenter: MobileFolderPickerPresenting {
    enum Behavior {
        case select(URL)
        case cancel
        case hold
        case refuse
    }
    var behavior: Behavior = .cancel
    private(set) var presentCount = 0
    private(set) var lastRequest: MobileFolderPick?
    var pendingSelect: ((URL) -> Void)?
    var pendingCancel: (() -> Void)?
    func presentFolderPicker(request: MobileFolderPick, from source: UIViewController, onSelect: @escaping (URL) -> Void, onCancel: @escaping () -> Void
    ) -> UIViewController? {
        presentCount += 1
        lastRequest = request
        switch behavior {
        case .select(let url):
            let vc = UIViewController()
            DispatchQueue.main.async { onSelect(url) }
            return vc
        case .cancel:
            let vc = UIViewController()
            DispatchQueue.main.async { onCancel() }
            return vc
        case .hold:
            pendingSelect = onSelect
            pendingCancel = onCancel
            return UIViewController()
        case .refuse:
            return nil
        }
    }
}
private func runOnMain<T>(_ body: (@escaping (T) -> Void) -> Void) -> T {
    var result: T?
    let deadline = Date().addingTimeInterval(20)
    body { value in result = value }
    while result == nil && Date() < deadline { RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01)) }
    expect(result != nil, "timed out waiting for main-loop callback")
    return result!
}
private func sendCommand(_ host: MobileHost, _ fields: [String: Any]) -> MobileReply {
    let res: Result<MobileReply, Error> = runOnMain { done in
        host.command(fields) { done($0) }
    }
    switch res {
    case .success(let reply): return reply
    case .failure(let error):
        expect(false, "command \(fields["kind"] ?? "?") failed: \(error)")
        fatalError()
    }
}
private final class FakePresentingViewController: UIViewController {
    var capturedPresented: UIViewController?
    override func present(_ viewControllerToPresent: UIViewController, animated flag: Bool, completion: (() -> Void)? = nil) {
        capturedPresented = viewControllerToPresent
        completion?()
    }
}
private final class FolderImportSceneDelegate: UIResponder, UIWindowSceneDelegate {
    var window: UIWindow?
    private static var ran = false
    func scene(_ scene: UIScene, willConnectTo session: UISceneSession, options: UIScene.ConnectionOptions) {
        guard let windowScene = scene as? UIWindowScene else { return }
        let w = UIWindow(windowScene: windowScene)
        w.frame = CGRect(x: 0, y: 0, width: 390, height: 844)
        window = w
        if !Self.ran {
            Self.ran = true
            RunLoop.main.perform {
                FolderImportCatalystMain.runChecks(window: w)
                exit(EXIT_SUCCESS)
            }
        }
    }
}
private final class FolderImportAppDelegate: UIResponder, UIApplicationDelegate {
    func application(_ application: UIApplication, configurationForConnecting session: UISceneSession, options: UIScene.ConnectionOptions) -> UISceneConfiguration {
        let config = UISceneConfiguration(name: "Default", sessionRole: session.role)
        config.delegateClass = FolderImportSceneDelegate.self
        return config
    }
}
@main
enum FolderImportCatalystMain {
    static func main() { UIApplicationMain(CommandLine.argc, CommandLine.unsafeArgv, nil, NSStringFromClass(FolderImportAppDelegate.self)) }
    static func runChecks(window: UIWindow) {
        let args = CommandLine.arguments
        expect(args.count >= 4, "expected flatDir, recDir, scratchRoot args")
        let flatDir = URL(fileURLWithPath: args[1], isDirectory: true)
        let recDir = URL(fileURLWithPath: args[2], isDirectory: true)
        let pipe = WirePipe()
        let streams = makePipeFileStreams(pipe)
        let vc = UIViewController()
        vc.loadViewIfNeeded()
        window.rootViewController = vc
        window.makeKeyAndVisible()
        let scopeSpy = CatalystScopeSpy()
        let presenter = StubFolderPickerPresenter()
        let foreground = MobileForegroundCoordinator()
        foreground.folderPickerPresenter = presenter
        foreground.folderScopeAccess = scopeSpy.access
        let host = MobileHost(makeBackend(pipe, streams: streams), foreground: foreground)
        let helloResult: Result<MobileReply, Error> = runOnMain { done in host.connect(completion: done) }
        guard case .success(let helloReply) = helloResult, helloReply.error == nil else {
            expect(false, "modern UIKit hello failed: \(helloResult)")
            return
        }
        expect(host.supportsFolderImport, "modern UIKit host supportsFolderImport == true")
        expect(host.supportsBookmarks, "modern UIKit host supportsBookmarks == true")
        let opened = sendCommand(host, ["kind": "open", "route": "/files"])
        guard let instance = opened.instance else {
            expect(false, "open /files missing instance")
            return
        }
        func runFolderAction(actionID: String, reqID: String, dir: URL) {
            let act = sendCommand(host, ["kind": "action", "instance": instance, "requestId": reqID, "action": actionID])
            expect(act.error == nil, "action \(actionID) error: \(String(describing: act.error))")
            let comp = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": reqID])
            guard comp.error == nil, let fileID = comp.fileId, let filesModel = comp.response?.files else {
                expect(false, "complete \(actionID) missing fileId/files: \(comp)")
                return
            }
            presenter.behavior = .select(dir)
            let result: MobileFileResult = runOnMain { done in
                let shown = host.foreground.show(filesModel, identifier: fileID, from: vc,
                    fileStreams: host.backend.fileStreams, bookmarkStore: host.bookmarkStore, bookmarksSupported: host.supportsBookmarks, mediaPickSupported: host.supportsMediaPick,
                    folderImportSupported: host.supportsFolderImport
                ) { res, _ in done(res) }
                expect(shown, "foreground showed folder import for \(actionID)")
            }
            expect(result.status == .completed, "folder import \(actionID) status=\(result.status)")
            let settled = sendCommand(host, ["kind": "file-result", "instance": instance, "requestId": reqID + "-res", "fileId": fileID, "fileResult": result.wire, ])
            expect(settled.error == nil, "file-result \(actionID) error: \(String(describing: settled.error))")
            let doneRes = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": reqID + "-res"])
            expect(doneRes.error == nil, "complete file-result \(actionID) error: \(String(describing: doneRes.error))")
            let _: Void = runOnMain { done in
                host.foreground.finish(fileID, restoreFocus: true) { done(()) }
            }
        }
        runFolderAction(actionID: "pick-flat", reqID: "flat-req", dir: flatDir)
        runFolderAction(actionID: "pick-rec", reqID: "rec-req", dir: recDir)
        scopeSpy.assertBalanced("catalyst-flat-and-rec")
        do {
            let act = sendCommand(host, ["kind": "action", "instance": instance, "requestId": "cancel-req", "action": "pick-flat"])
            expect(act.error == nil, "cancel action ok")
            let comp = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "cancel-req"])
            let fileID = comp.fileId!
            let filesModel = comp.response!.files!
            presenter.behavior = .cancel
            let res: MobileFileResult = runOnMain { done in
                expect(host.foreground.show(filesModel, identifier: fileID, from: vc, fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                            bookmarksSupported: true, folderImportSupported: true) { r, _ in done(r) }, "show cancel folder picker")
            }
            expect(res.status == .cancelled, "user cancel settled as .cancelled")
            let settled = sendCommand(host, ["kind": "file-result", "instance": instance, "requestId": "cancel-res", "fileId": fileID, "fileResult": res.wire, ])
            expect(settled.error == nil, "cancel file-result settled")
            let doneRes = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "cancel-res"])
            expect(doneRes.error == nil, "cancel complete settled")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
        }
        do {
            let fakeSource = FakePresentingViewController()
            let sysPresenter = MobileSystemFolderPickerPresenter()
            var cancelCalls = 0
            var selectCalls = 0
            let picker = sysPresenter.presentFolderPicker(request: MobileFolderPick(title: "Swipe", maxFiles: 2, maxBytes: 1024, maxTotalBytes: 2048), from: fakeSource, onSelect: { _ in selectCalls += 1 },
                onCancel: { cancelCalls += 1 }
            ) as! UIDocumentPickerViewController
            expect(fakeSource.capturedPresented === picker, "system presenter invoked source.present")
            expect(picker.allowsMultipleSelection == false, "system folder picker disallows multi-selection")
            expect(picker.title == "Swipe", "system folder picker title set")
            expect(picker.view.accessibilityIdentifier == "native.folder-picker", "accessibility ID set")
            let pc = UIPresentationController(presentedViewController: picker, presenting: fakeSource)
            expect(sysPresenter.presentationControllerShouldDismiss(pc) == true, "dismiss allowed before delivery")
            sysPresenter.presentationControllerDidDismiss(pc)
            expect(sysPresenter.presentationControllerShouldDismiss(pc) == false, "dismiss blocked after delivery")
            sysPresenter.documentPicker(picker, didPickDocumentsAt: [flatDir])
            sysPresenter.documentPickerWasCancelled(picker)
            sysPresenter.presentationControllerDidDismiss(pc)
            expect(cancelCalls == 1 && selectCalls == 0, "swipe-to-dismiss settled once: cancel=\(cancelCalls) select=\(selectCalls)")
        }
        do {
            let act = sendCommand(host, ["kind": "action", "instance": instance, "requestId": "bg-req", "action": "pick-flat"])
            expect(act.error == nil, "bg action ok")
            let comp = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "bg-req"])
            let fileID = comp.fileId!
            let filesModel = comp.response!.files!
            presenter.behavior = .hold
            var bgResult: MobileFileResult?
            expect(host.foreground.show(filesModel, identifier: fileID, from: vc, fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                        bookmarksSupported: true, folderImportSupported: true) { r, _ in bgResult = r }, "held folder picker presented")
            expect(!host.foreground.show(filesModel, identifier: "concurrent-second", from: vc, fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                         bookmarksSupported: true, folderImportSupported: true) { _, _ in }, "concurrent second folder picker refused")
            host.foreground.suspendFileStreams()
            expect(bgResult?.status == .cancelled, "backgrounding cancelled active folder picker")
            presenter.pendingSelect?(flatDir)
            RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.05))
            let settled = sendCommand(host, ["kind": "file-result", "instance": instance, "requestId": "bg-res", "fileId": fileID, "fileResult": bgResult!.wire, ])
            expect(settled.error == nil, "background cancel file-result settled")
            let doneRes = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "bg-res"])
            expect(doneRes.error == nil, "background cancel complete settled")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
        }
        do {
            let act = sendCommand(host, ["kind": "action", "instance": instance, "requestId": "owner-req", "action": "pick-flat"])
            expect(act.error == nil, "owner action ok")
            let comp = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "owner-req"])
            let fileID = comp.fileId!
            let filesModel = comp.response!.files!
            presenter.behavior = .hold
            var ownerResult: MobileFileResult?
            expect(host.foreground.show(filesModel, identifier: fileID, from: vc, fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                        bookmarksSupported: true, folderImportSupported: true) { r, _ in ownerResult = r }, "owner-loss picker presented")
            host.foreground.cancelFileStream(ownedBy: vc)
            expect(ownerResult?.status == .cancelled, "owner departure cancelled folder picker")
            let settled = sendCommand(host, ["kind": "file-result", "instance": instance, "requestId": "owner-res", "fileId": fileID, "fileResult": ownerResult!.wire, ])
            expect(settled.error == nil, "owner-loss file-result settled")
            let doneRes = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "owner-res"])
            expect(doneRes.error == nil, "owner-loss complete settled")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
        }
        do {
            let protOpen = sendCommand(host, ["kind": "open", "route": "/protected"])
            let protInstance = protOpen.instance!
            let act = sendCommand(host, ["kind": "action", "instance": protInstance, "requestId": "lock-req", "action": "pick-flat"])
            expect(act.error == nil, "protected action ok")
            let comp = sendCommand(host, ["kind": "complete", "instance": protInstance, "requestId": "lock-req"])
            let fileID = comp.fileId!
            let filesModel = comp.response!.files!
            presenter.behavior = .hold
            var lockResult: MobileFileResult?
            expect(host.foreground.show(filesModel, identifier: fileID, from: vc, fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                        bookmarksSupported: true, folderImportSupported: true) { r, _ in lockResult = r }, "protected picker presented")
            host.privacyShielded = true
            host.foreground.suspendFileStreams()
            let lockReply = sendCommand(host, ["kind": "lock"])
            expect(lockReply.error == nil, "lock command succeeded")
            expect(lockResult?.status == .cancelled, "privacy lock cancelled active folder picker")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
            host.privacyShielded = false
        }
        let legacyPresenter = StubFolderPickerPresenter()
        let legacyFG = MobileForegroundCoordinator()
        legacyFG.folderPickerPresenter = legacyPresenter
        let legacyHost = MobileHost(makeBackend(pipe, prefix: "LEGACY:", streams: streams), foreground: legacyFG)
        let legacyHello: Result<MobileReply, Error> = runOnMain { done in legacyHost.connect(completion: done) }
        guard case .success(let legacyReply) = legacyHello, legacyReply.error == nil else {
            expect(false, "legacy UIKit hello downgrade failed: \(legacyHello)")
            return
        }
        expect(!legacyHost.supportsFolderImport, "legacy downgraded host has supportsFolderImport == false")
        expect(legacyHost.supportsBookmarks, "legacy downgraded host preserves supportsBookmarks == true")
        let fakeReq = MobileFiles(id: "f", folderPick: MobileFolderPick(title: "Legacy", maxFiles: 2, maxBytes: 1024, maxTotalBytes: 2048))
        var legacyStatus: MobileFileStatus?
        expect(legacyHost.foreground.show(fakeReq, identifier: "legacy-id", from: vc, fileStreams: streams, bookmarkStore: legacyHost.bookmarkStore,
                                          bookmarksSupported: legacyHost.supportsBookmarks, folderImportSupported: legacyHost.supportsFolderImport) { r, _ in legacyStatus = r.status }, "legacy refusal handled")
        expect(legacyStatus == .unsupported && legacyPresenter.presentCount == 0, "legacy downgraded host refused folderPick as .unsupported without presenting picker")
    }
}
`

const fileStreamsChecks = `
private final class StreamBox<Value> {
    var value: Value?
}
private final class MockStreamBridge {
    struct ImportedFile: Equatable {
        let name: String
        let mediaType: String
        let data: Data
    }
    private let lock = NSLock()
    let chunkSize: Int
    var openFile: (name: String, mediaType: String, data: Data)?
    var finishedFiles: [ImportedFile] = []
    var multiFinished = false
    var cancelledIDs: [String] = []
    var releasedIDs: [String] = []
    var beginCalls = 0
    var writeCalls = 0
    var finishImportCalls = 0
    var finishMultiCalls = 0
    var onWrite: ((Int) -> Void)?
    var exportChunks: [Data] = []
    var onReadExport: ((Int) -> Void)?
    var onCheck: (() -> Void)?
    private(set) var readExportCalls = 0
    init(chunkSize: Int = 16) { self.chunkSize = chunkSize }
    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(chunkSize: chunkSize, beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil else { throw MobileFileAccess.Failure.invalid }
                    beginCalls += 1
                    openFile = (name, mediaType, Data())
                }
            }, writeImport: { [self] id, data in
                let callIndex: Int = try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard var current = openFile else { throw MobileFileAccess.Failure.invalid }
                    guard !data.isEmpty, data.count <= chunkSize else { throw MobileFileAccess.Failure.invalid }
                    current.data.append(data)
                    openFile = current
                    writeCalls += 1
                    return writeCalls
                }
                onWrite?(callIndex)
            }, finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard let current = openFile else { throw MobileFileAccess.Failure.invalid }
                    finishImportCalls += 1
                    finishedFiles.append(ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data))
                    openFile = nil
                }
            }, finishMultiImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil, !finishedFiles.isEmpty, !multiFinished else { throw MobileFileAccess.Failure.invalid }
                    finishMultiCalls += 1
                    multiFinished = true
                }
            }, readExport: { [self] id in
                let (callIndex, chunk): (Int, Data) = try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    readExportCalls += 1
                    let next = exportChunks.isEmpty ? Data() : exportChunks.removeFirst()
                    return (readExportCalls, next)
                }
                onReadExport?(callIndex)
                return chunk
            }, check: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                }
                onCheck?()
            }, cancel: { [self] id in
                lock.withLock { cancelledIDs.append(id) }
            }, release: { [self] id in
                lock.withLock {
                    releasedIDs.append(id)
                    openFile = nil
                    if !multiFinished { finishedFiles.removeAll() }
                }
            })
    }
}
@main
enum FileStreamsChecks {
    static func background<Value>(_ work: @escaping () -> Value) -> Value {
        let box = StreamBox<Value>()
        let done = DispatchSemaphore(value: 0)
        DispatchQueue(label: "file-streams.checks").async {
            box.value = work()
            done.signal()
        }
        done.wait()
        return box.value!
    }
    static func testHelloNegotiation() {
        let baseCaps = ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "lifecycle/v1": "available"]
        let baseOps = ["files/v1": ["stream", "multi-import"], "network/v1": ["status"]]
        do {
            var capabilities = baseCaps
            for capability in MobileHelloNegotiation.downgradableCapabilities { capabilities[capability] = "available" }
            capabilities["clipboard/v1"] = "available"
            var operations = baseOps
            operations["clipboard/v1"] = ["write", "read-image", "write-image"]
            operations["print/v1"] = ["pdf"]
            operations["store-review/v1"] = ["request"]
            var offer = MobileHelloNegotiation(capabilities: capabilities, operations: operations)
            for rejection in [#"nativeui: invalid operation for capability "files/v1""#, #"nativeui: invalid capability "table/v1""#, #"nativeui: invalid operation for capability "clipboard/v1""#,
                #"nativeui: invalid capability "store-review/v1""#, #"nativeui: invalid capability "progress/v1""#, #"nativeui: invalid capability "list-reorder/v1""#
            ] {
                offer = offer.retry(protocolError: rejection)!
                precondition(offer.retry(protocolError: rejection) == nil)
            }
            precondition(offer.operations["files/v1"] == ["stream"] && offer.operations["clipboard/v1"] == ["write"])
            precondition(offer.operations["store-review/v1"] == nil && offer.operations["print/v1"] == ["pdf"])
            precondition(offer.availableCapabilities.isSuperset(of: ["number-field/v1", "grid/v1", "sectioned-list/v1", "pdf-preview/v1"]))
            let legacy = offer.retry(transportError: "nativeui: invalid command")!
            precondition(legacy.operations.isEmpty && legacy.availableCapabilities.isDisjoint(with: MobileHelloNegotiation.downgradableCapabilities))
        }
        do {
            var sent: [[String: Any]] = []
            var settled: MobileReply?
            MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps).connect(send: { payload, cb in
                sent.append(payload)
                cb(.success(MobileReply(version: 1, connection: "conn-1", contract: nil, instance: nil, revision: nil, screen: nil, response: nil, editor: nil, error: nil, effectIds: nil, presentationId: nil, fileId: nil, serviceId: nil, dataVersion: nil, changed: nil, appEvents: true, draftNumbers: nil)))
            }) { _, result in
                if case .success(let reply) = result { settled = reply }
            }
            precondition(sent.count == 1 && settled?.connection == "conn-1")
            let hello = sent[0]["hello"] as! [String: Any]
            let ops = hello["operations"] as! [String: [String]]
            precondition(ops["files/v1"] == ["stream", "multi-import"])
        }
        for rejectMessage in ["nativeui: invalid operation for capability \"files/v1\"", "nativeui: invalid operations for capability \"files/v1\"", "nativeui: multi-file import requires streamed files"
        ] {
            var sent: [[String: Any]] = []
            var settled: MobileReply?
            MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps).connect(send: { payload, cb in
                sent.append(payload)
                let hello = payload["hello"] as! [String: Any]
                let ops = hello["operations"] as! [String: [String]]
                if ops["files/v1"]?.contains("multi-import") == true {
                    cb(.success(MobileReply(version: 1, connection: nil, contract: nil, instance: nil, revision: nil, screen: nil, response: nil, editor: nil, error: MobileFailure(code: "protocol", message: rejectMessage, fields: nil), effectIds: nil, presentationId: nil, fileId: nil, serviceId: nil, dataVersion: nil, changed: nil, appEvents: nil, draftNumbers: nil)))
                } else {
                    cb(.success(MobileReply(version: 1, connection: "conn-stream", contract: nil, instance: nil, revision: nil, screen: nil, response: nil, editor: nil, error: nil, effectIds: nil, presentationId: nil, fileId: nil, serviceId: nil, dataVersion: nil, changed: nil, appEvents: true, draftNumbers: nil)))
                }
            }) { _, result in
                if case .success(let reply) = result { settled = reply }
            }
            precondition(sent.count == 2 && settled?.connection == "conn-stream")
            let secondHello = sent[1]["hello"] as! [String: Any]
            let secondCaps = secondHello["capabilities"] as! [String: String]
            let secondOps = secondHello["operations"] as! [String: [String]]
            precondition(secondCaps["lifecycle/v1"] == "available", "selective downgrade must keep lifecycle/v1")
            precondition(secondOps["files/v1"] == ["stream"], "selective downgrade must keep stream")
            precondition(secondOps["network/v1"] == ["status"], "selective downgrade must keep unrelated operations")
        }
        do {
            var sent: [[String: Any]] = []
            var settled: MobileReply?
            MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps).connect(send: { payload, cb in
                sent.append(payload)
                let hello = payload["hello"] as! [String: Any]
                let caps = hello["capabilities"] as! [String: String]
                let ops = hello["operations"] as! [String: [String]]
                if caps["lifecycle/v1"] != nil {
                    cb(.success(MobileReply(version: 1, connection: nil, contract: nil, instance: nil, revision: nil, screen: nil, response: nil, editor: nil, error: MobileFailure(code: "protocol", message: "nativeui: invalid capability \"lifecycle/v1\"", fields: nil), effectIds: nil, presentationId: nil, fileId: nil, serviceId: nil, dataVersion: nil, changed: nil, appEvents: nil, draftNumbers: nil)))
                } else if ops["files/v1"]?.contains("multi-import") == true {
                    cb(.success(MobileReply(version: 1, connection: nil, contract: nil, instance: nil, revision: nil, screen: nil, response: nil, editor: nil, error: MobileFailure(code: "protocol", message: "nativeui: invalid operation for capability \"files/v1\"", fields: nil), effectIds: nil, presentationId: nil, fileId: nil, serviceId: nil, dataVersion: nil, changed: nil, appEvents: nil, draftNumbers: nil)))
                } else {
                    cb(.success(MobileReply(version: 1, connection: "conn-chained", contract: nil, instance: nil, revision: nil, screen: nil, response: nil, editor: nil, error: nil, effectIds: nil, presentationId: nil, fileId: nil, serviceId: nil, dataVersion: nil, changed: nil, appEvents: nil, draftNumbers: nil)))
                }
            }) { _, result in
                if case .success(let reply) = result { settled = reply }
            }
            precondition(sent.count == 3 && settled?.connection == "conn-chained")
            let finalHello = sent[2]["hello"] as! [String: Any]
            let finalOps = finalHello["operations"] as! [String: [String]]
            precondition(finalOps["files/v1"] == ["stream"])
        }
        do {
            var sent: [[String: Any]] = []
            var settled: MobileReply?
            MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps).connect(send: { payload, cb in
                sent.append(payload)
                let hello = payload["hello"] as! [String: Any]
                if hello["operations"] != nil { cb(.failure(NSError(domain: "GoFastr", code: 1, userInfo: [NSLocalizedDescriptionKey: "nativeui: invalid command"]))) } else {
                    cb(.success(MobileReply(version: 1, connection: "conn-legacy", contract: nil, instance: nil, revision: nil, screen: nil, response: nil, editor: nil, error: nil, effectIds: nil, presentationId: nil, fileId: nil, serviceId: nil, dataVersion: nil, changed: nil, appEvents: nil, draftNumbers: nil)))
                }
            }) { _, result in
                if case .success(let reply) = result { settled = reply }
            }
            precondition(sent.count == 2 && settled?.connection == "conn-legacy")
            let legacyHello = sent[1]["hello"] as! [String: Any]
            precondition(legacyHello["operations"] == nil)
            precondition((legacyHello["capabilities"] as! [String: String])["lifecycle/v1"] == nil)
        }
    }
    static func testWireValidation() throws {
        let decoder = JSONDecoder()
        let multi = try decoder.decode(MobileFiles.self, from: Data(#"{"id":"imp","multiPick":{"title":"Choose files","extensions":[".txt",".MD"],"maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096}}"#.utf8))
        precondition(multi.isValid && multi.isStream && multi.multiPick?.maxFiles == 4)
        let types = try MobileFileAccess.contentTypes(forExtensions: multi.multiPick?.extensions)
        precondition(types.count == 2)
        let defaultTypes = try MobileFileAccess.contentTypes(forExtensions: nil)
        precondition(defaultTypes == [.data])
        let streamPick = try decoder.decode(MobileFiles.self, from: Data(#"{"id":"sp","streamPick":{"title":"Open","extensions":[".txt"],"maxBytes":128}}"#.utf8))
        precondition(streamPick.isValid && streamPick.isStream)
        let streamExport = try decoder.decode(MobileFiles.self, from: Data(#"{"id":"se","streamExport":{"name":"report.txt","mediaType":"text/plain"}}"#.utf8))
        precondition(streamExport.isValid && streamExport.isStream)
        for invalidJSON in [#"{"id":"both","multiPick":{"title":"A","maxFiles":2,"maxBytes":10,"maxTotalBytes":20},"streamPick":{"title":"B","maxBytes":10}}"#,
            #"{"id":"zero-files","multiPick":{"title":"A","maxFiles":0,"maxBytes":10,"maxTotalBytes":20}}"#, #"{"id":"too-many","multiPick":{"title":"A","maxFiles":33,"maxBytes":10,"maxTotalBytes":20}}"#,
            #"{"id":"zero-bytes","multiPick":{"title":"A","maxFiles":2,"maxBytes":0,"maxTotalBytes":20}}"#, #"{"id":"zero-total","multiPick":{"title":"A","maxFiles":2,"maxBytes":10,"maxTotalBytes":0}}"#,
            #"{"id":"bad-ext","multiPick":{"title":"A","extensions":["txt"],"maxFiles":2,"maxBytes":10,"maxTotalBytes":20}}"#,
            #"{"id":"bad-title","multiPick":{"title":"","maxFiles":2,"maxBytes":10,"maxTotalBytes":20}}"#, #"{"id":"bad-export","streamExport":{"name":"../secret.txt","mediaType":"text/plain"}}"#
        ] {
            let decoded = try decoder.decode(MobileFiles.self, from: Data(invalidJSON.utf8))
            precondition(!decoded.isValid, "expected invalid: \(invalidJSON)")
        }
    }
    static func main() throws {
        testHelloNegotiation()
        try testWireValidation()
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("ios-multi-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: false, attributes: [.posixPermissions: 0o700])
        defer { try? FileManager.default.removeItem(at: dir) }
        let secondURL = dir.appendingPathComponent("second.TXT")
        let emptyURL = dir.appendingPathComponent("empty.txt")
        let firstURL = dir.appendingPathComponent("first.md")
        let wrongExtURL = dir.appendingPathComponent("archive.bin")
        let largeURL = dir.appendingPathComponent("large.txt")
        let symlinkURL = dir.appendingPathComponent("alias.txt")
        let subdirURL = dir.appendingPathComponent("folder.txt", isDirectory: true)
        let secondData = Data("0123456789abcdefghijklmnopqrstuvwxyzABCD".utf8) // 40 bytes (> 16-byte chunk)
        let firstData = Data("# Heading\nBody text here!".utf8)              // 25 bytes
        try secondData.write(to: secondURL)
        try Data().write(to: emptyURL)
        try firstData.write(to: firstURL)
        try Data("binary".utf8).write(to: wrongExtURL)
        try Data(repeating: 65, count: 60).write(to: largeURL)
        try FileManager.default.createSymbolicLink(at: symlinkURL, withDestinationURL: secondURL)
        try FileManager.default.createDirectory(at: subdirURL, withIntermediateDirectories: false)
        let pick = MobileMultiPick(title: "Choose files", extensions: [".txt", ".md"], maxFiles: 3, maxBytes: 50, maxTotalBytes: 65)
        do {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-ok", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([secondURL, emptyURL, firstURL], pick: pick) }
            precondition(status == .completed)
            precondition(mock.multiFinished && mock.finishMultiCalls == 1 && mock.releasedIDs.isEmpty)
            precondition(mock.finishedFiles.map(\.name) == ["second.TXT", "empty.txt", "first.md"])
            precondition(mock.finishedFiles[0].data == secondData)
            precondition(mock.finishedFiles[1].data.isEmpty)
            precondition(mock.finishedFiles[2].data == firstData)
            precondition(spy.started == ["second.TXT", "empty.txt", "first.md"])
            spy.assertBalanced("happy multi-import")
            let wire = MobileFileResult(status: status).wire
            let json = String(decoding: try JSONSerialization.data(withJSONObject: wire), as: UTF8.self)
            precondition(wire.count == 1 && wire["status"] as? String == "completed")
            precondition(!json.contains(dir.path) && !json.contains("second.TXT"))
        }
        for urls in [[URL](), [secondURL, emptyURL, firstURL, secondURL]] {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-count", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport(urls, pick: pick) }
            precondition(status == .failed)
            precondition(!mock.multiFinished && mock.beginCalls == 0 && mock.releasedIDs == ["t-count"])
            spy.assertBalanced("count rejection")
        }
        do {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-ext", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([secondURL, wrongExtURL], pick: pick) }
            precondition(status == .unsupported)
            precondition(!mock.multiFinished && mock.finishMultiCalls == 0)
            precondition(mock.releasedIDs == ["t-ext"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced("extension mismatch")
        }
        do {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-maxbytes", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([emptyURL, largeURL], pick: pick) }
            precondition(status == .failed)
            precondition(!mock.multiFinished && mock.releasedIDs == ["t-maxbytes"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced("per-file maxBytes")
        }
        do {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-total", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([secondURL, secondURL], pick: pick) }
            precondition(status == .failed)
            precondition(!mock.multiFinished && mock.releasedIDs == ["t-total"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced("combined maxTotalBytes")
        }
        for (label, badURL, expected) in [("symlink", symlinkURL, MobileFileStatus.unsupported),
            ("directory", subdirURL, MobileFileStatus.unsupported), ("remote URL", URL(string: "https://example.invalid/doc.txt")!, MobileFileStatus.failed)
        ] {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-\(label)", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([firstURL, badURL], pick: pick) }
            precondition(status == expected, "\(label): got \(status), want \(expected)")
            precondition(!mock.multiFinished && mock.releasedIDs == ["t-\(label)"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced(label)
        }
        do {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-cancel", directory: dir.path, scopeAccess: spy.access)
            mock.onWrite = { call in
                if call == 2 { _ = stream.cancel() }
            }
            let status = background { stream.runMultiImport([secondURL, firstURL], pick: pick) }
            precondition(status == .cancelled)
            precondition(!mock.multiFinished && mock.finishMultiCalls == 0)
            precondition(mock.cancelledIDs == ["t-cancel"] && mock.releasedIDs == ["t-cancel"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced("mid-stream cancel")
            precondition(!stream.cancel())
            stream.discard()
            precondition(mock.releasedIDs == ["t-cancel"])
        }
        do {
            let destination = dir.appendingPathComponent("destination", isDirectory: true)
            try FileManager.default.createDirectory(at: destination, withIntermediateDirectories: false)
            let export = MobileStreamExport(name: "out.txt", mediaType: "text/plain")
            let mock = MockStreamBridge(chunkSize: 8)
            mock.exportChunks = [Data("hello ".utf8), Data("world".utf8)]
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-exp", directory: dir.path, scopeAccess: spy.access)
            let written = background { Result { try stream.writeExport(export, to: destination) } }
            try written.get()
            let url = destination.appendingPathComponent(export.name)
            let exportedBytes = try Data(contentsOf: url)
            precondition(exportedBytes == Data("hello world".utf8))
            spy.assertBalanced("export destination")
            let conflict = MockStreamBridge(chunkSize: 8)
            let duplicate = MobileFileStream(conflict.bridge, id: "t-exp-conflict", directory: dir.path)
            let replaced = background { try? duplicate.writeExport(export, to: destination) }
            let retained = try Data(contentsOf: url)
            precondition(replaced == nil && conflict.readExportCalls == 0 && retained == exportedBytes)
            try FileManager.default.removeItem(at: url)
            let cancelMock = MockStreamBridge(chunkSize: 8)
            cancelMock.exportChunks = [Data("part1".utf8), Data("part2".utf8)]
            let cancelStream = MobileFileStream(cancelMock.bridge, id: "t-exp-cancel", directory: dir.path, scopeAccess: spy.access)
            cancelMock.onReadExport = { call in
                if call == 2 { _ = cancelStream.cancel() }
            }
            let cancelled = background { try? cancelStream.writeExport(export, to: destination) }
            let entries = try FileManager.default.contentsOfDirectory(atPath: destination.path)
            precondition(cancelled == nil && cancelStream.isCancelled && entries.isEmpty)
            spy.assertBalanced("cancelled export destination")
            let before = MockStreamBridge(chunkSize: 8)
            before.exportChunks = [Data("copied".utf8)]
            let beforeStream = MobileFileStream(before.bridge, id: "before-move", directory: dir.path)
            before.onReadExport = { read in
                if read == 2 {
                    before.onCheck = { precondition(beforeStream.cancel()) }
                }
            }
            let suppressed = background { try? beforeStream.writeExport(export, to: destination) }
            precondition(suppressed == nil && !FileManager.default.fileExists(atPath: url.path))
            let during = MockStreamBridge(chunkSize: 8)
            during.exportChunks = [Data("finished".utf8)]
            let duringStream = MobileFileStream(during.bridge, id: "during-move", directory: dir.path)
            let published = background {
                Result {
                    try duringStream.writeExport(export, to: destination) { temporary, final in
                        precondition(!duringStream.cancel(), "publication owns the outcome before the provider moves the file")
                        try FileManager.default.moveItem(at: temporary, to: final)
                    }
                }
            }
            precondition(!duringStream.cancel(), "suspension cannot cancel an already published export")
            try published.get()
            let finalBytes = try Data(contentsOf: url)
            precondition(finalBytes == Data("finished".utf8) && during.cancelledIDs.isEmpty)
        }
    }
}
`

const filePickerLifecycleChecks = `
final class FileTicket {
    private let lock = NSLock()
    private var reads = 0
    private var events: [String] = []
    var readCount: Int { lock.withLock { reads } }
    var lifecycle: [String] { lock.withLock { events } }
    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(chunkSize: 16, beginImport: { _, _, _, _ in }, writeImport: { _, _ in }, finishImport: { _ in }, finishMultiImport: { _ in }, readExport: { _ in
                self.lock.withLock {
                    self.reads += 1
                    return self.reads == 1 ? Data("exported".utf8) : Data()
                }
            }, check: { _ in }, cancel: { _ in self.lock.withLock { self.events.append("cancel") } }, release: { _ in self.lock.withLock { self.events.append("release") } })
    }
}
enum ExportMoveGate {
    static let entered = DispatchSemaphore(value: 0)
    static let resume = DispatchSemaphore(value: 0)
    static func move(_ from: URL, _ to: URL) throws {
        if to.lastPathComponent == "blocked-export.txt" {
            entered.signal()
            precondition(resume.wait(timeout: .now() + 10) == .success, "export provider remained blocked")
        }
        try FileManager.default.moveItem(at: from, to: to)
    }
}
@main
enum FilePickerLifecycleChecks {
    static func waitFor(_ condition: () -> Bool) {
        let deadline = Date().addingTimeInterval(5)
        while !condition() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
        precondition(condition(), "missing picker callback")
    }
    static func export(to folder: URL, cancelled: Bool) throws {
        let ticket = FileTicket()
        let source = UIViewController()
        let queue = DispatchQueue(label: "files.export.check")
        let export = MobileStreamExport(name: "saved.txt", mediaType: "text/plain")
        var statuses: [MobileFileStatus] = []
        let task = MobileFileTask(MobileFiles(id: "export", streamExport: export), identifier: "export-ticket", source: source, focus: MobileForegroundFocus(source), queue: queue,
                                  fileStreams: ticket.bridge) { statuses.append($0.status) }
        task.show()
        queue.sync {}
        precondition(ticket.readCount == 0, "the source opened before a destination was chosen")
        guard let picker = source.presentedViewController as? UIDocumentPickerViewController else { preconditionFailure("missing export folder picker") }
        precondition(picker.contentTypes == [.folder])
        if cancelled { task.documentPickerWasCancelled(picker) }
        else { task.documentPicker(picker, didPickDocumentsAt: [folder]) }
        waitFor { !statuses.isEmpty }
        let saved = folder.appendingPathComponent(export.name)
        if cancelled {
            precondition(statuses == [.cancelled] && ticket.readCount == 0)
            precondition(!FileManager.default.fileExists(atPath: saved.path))
        } else {
            precondition(statuses == [.completed] && ticket.readCount == 2)
            let content = try Data(contentsOf: saved)
            precondition(content == Data("exported".utf8))
        }
        task.finish(restoreFocus: false) {}
    }
    enum OwnerChange: String { case remove, lockOther, lockOwner }
    static func publishedExport(to folder: URL, change: OwnerChange) {
        let ticket = FileTicket()
        let foreground = MobileForegroundCoordinator()
        var source: UIViewController? = UIViewController()
        let export = MobileStreamExport(name: change.rawValue + ".txt", mediaType: "text/plain")
        let saved = folder.appendingPathComponent(export.name)
        var statuses: [MobileFileStatus] = []
        let identifier = "publish-ticket"
        precondition(foreground.show(MobileFiles(id: "export", streamExport: export), identifier: identifier, from: source!, fileStreams: ticket.bridge) { [weak owner = source] result in
            precondition(owner != nil, "Removed owner died before it could settle the published export")
            statuses.append(result.status)
            foreground.finish(identifier, restoreFocus: false) {}
        })
        let picker = source!.presentedViewController as! UIDocumentPickerViewController
        let task = picker.delegate as! MobileFileTask
        task.documentPicker(picker, didPickDocumentsAt: [folder])
        let deadline = Date().addingTimeInterval(5)
        while !FileManager.default.fileExists(atPath: saved.path) && Date() < deadline { Thread.sleep(forTimeInterval: 0.01) }
        precondition(FileManager.default.fileExists(atPath: saved.path) && statuses.isEmpty)
        switch change {
        case .remove:
            foreground.cancelFileStream(ownedBy: source!)
            source = nil
        case .lockOther:
            foreground.suspendFileStreams()
            foreground.cancel(ownedBy: UIViewController())
        case .lockOwner:
            foreground.suspendFileStreams()
            foreground.cancel(ownedBy: source!)
            source = nil
        }
        precondition(statuses.isEmpty && ticket.lifecycle.isEmpty, "Retirement suppressed the worker outcome or released its ticket")
        let nextSource = UIViewController()
        let nextIdentifier = "next-task"
        if change == .lockOwner {
            precondition(!foreground.isActive, "A retired exporter still owns the foreground slot")
            precondition(foreground.show(MobilePresentation(kind: "alert"), identifier: nextIdentifier, from: nextSource) { _, _ in })
        } else { precondition(foreground.isActive) }
        waitFor { statuses == [.completed] }
        if change == .lockOwner {
            precondition(foreground.isActive, "The old result closed the new owner's task")
            foreground.finish(nextIdentifier, restoreFocus: false) {}
        }
        precondition(!foreground.isActive && statuses.count == 1)
    }
    static func importBatch(_ file: URL, loseOwner: Bool) {
        let source = UIViewController()
        let foreground = MobileForegroundCoordinator()
        let ticket = FileTicket()
        let request = MobileFiles(id: "import", multiPick: MobileMultiPick(title: "Pick", extensions: [".txt"], maxFiles: 2, maxBytes: 16, maxTotalBytes: 32))
        var statuses: [MobileFileStatus] = []
        precondition(foreground.show(request, identifier: "import-ticket", from: source, fileStreams: ticket.bridge) { statuses.append($0.status) })
        let picker = source.presentedViewController as! UIDocumentPickerViewController
        let task = picker.delegate as! MobileFileTask
        if loseOwner {
            precondition(foreground.isActive)
            foreground.cancelFileStream(ownedBy: source)
            task.documentPicker(picker, didPickDocumentsAt: [file])
            precondition(statuses == [.cancelled], "owner loss suppressed the terminal result")
            precondition(ticket.lifecycle == ["cancel", "release"])
        } else {
            task.documentPicker(picker, didPickDocumentsAt: [file])
            waitFor { statuses == [.completed] }
            foreground.suspendFileStreams()
            precondition(ticket.lifecycle.isEmpty, "suspension revoked a submitted successful import")
            precondition(statuses == [.completed])
        }
        foreground.finish("import-ticket") {}
        precondition(!foreground.isActive)
        precondition(ticket.lifecycle == ["cancel", "release"])
    }
    static func importWhileRetiredExportIsBlocked(_ file: URL, folder: URL) throws {
        let destination = folder.appendingPathComponent("destination", isDirectory: true)
        try FileManager.default.createDirectory(at: destination, withIntermediateDirectories: false)
        let foreground = MobileForegroundCoordinator()
        let exporter = UIViewController()
        let exportTicket = FileTicket()
        var exportStatuses: [MobileFileStatus] = []
        let export = MobileStreamExport(name: "blocked-export.txt", mediaType: "text/plain")
        precondition(foreground.show(MobileFiles(id: "export", streamExport: export), identifier: "old", from: exporter, fileStreams: exportTicket.bridge) {
            exportStatuses.append($0.status)
            foreground.finish("old", restoreFocus: false) {}
        })
        let exportPicker = exporter.presentedViewController as! UIDocumentPickerViewController
        (exportPicker.delegate as! MobileFileTask).documentPicker(exportPicker, didPickDocumentsAt: [destination])
        precondition(ExportMoveGate.entered.wait(timeout: .now() + 5) == .success, "export never reached the provider move")
        foreground.suspendFileStreams()
        foreground.cancel(ownedBy: exporter)
        precondition(!foreground.isActive)
        let importer = UIViewController()
        let importTicket = FileTicket()
        let request = MobileFiles(id: "import", multiPick: MobileMultiPick(title: "Pick", extensions: [".txt"], maxFiles: 2, maxBytes: 16, maxTotalBytes: 32))
        var importStatuses: [MobileFileStatus] = []
        precondition(foreground.show(request, identifier: "new", from: importer, fileStreams: importTicket.bridge) { importStatuses.append($0.status) })
        let importPicker = importer.presentedViewController as! UIDocumentPickerViewController
        (importPicker.delegate as! MobileFileTask).documentPicker(importPicker, didPickDocumentsAt: [file])
        waitFor { importStatuses == [.completed] }
        precondition(exportStatuses.isEmpty, "the new import waited for the retired provider")
        ExportMoveGate.resume.signal()
        waitFor { exportStatuses == [.completed] }
        precondition(foreground.isActive, "the retired export finished the new Files task")
        foreground.finish("new", restoreFocus: false) {}
        precondition(!foreground.isActive)
    }
    static func main() throws {
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        let input = directory.appendingPathComponent("import.txt")
        try Data("imported".utf8).write(to: input)
        switch CommandLine.arguments[1] {
        case "suspend": importBatch(input, loseOwner: false)
        case "owner": importBatch(input, loseOwner: true)
        case "export":
            try export(to: directory, cancelled: true)
            try export(to: directory, cancelled: false)
        case "published-export":
            publishedExport(to: directory, change: .lockOther)
            publishedExport(to: directory, change: .remove)
        case "locked-export":
            publishedExport(to: directory, change: .lockOwner)
        case "blocked-export":
            try importWhileRetiredExportIsBlocked(input, folder: directory)
        default: preconditionFailure("unknown file lifecycle case")
        }
    }
}
`

const filesChecks = `
private final class BackgroundResult<Value> {
    var result: Result<Value, Error>?
}
@main
enum FilesChecks {
    static func background<Value>(_ work: @escaping () throws -> Value) throws -> Value {
        let state = BackgroundResult<Value>()
        let finished = DispatchSemaphore(value: 0)
        DispatchQueue(label: "files.checks").async {
            state.result = Result { try work() }
            finished.signal()
        }
        finished.wait()
        return try state.result!.get()
    }
    static func expectFailure(_ status: MobileFileStatus, _ work: () throws -> Void) {
        do { try work(); preconditionFailure("operation unexpectedly succeeded") }
        catch { precondition(MobileFileAccess.status(for: error) == status) }
    }
    static func main() throws {
        let decoder = JSONDecoder()
        let withFile = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"screen":{"route":"/notes/1","title":"Note","text":"Content","attachments":[{"id":"opaque","name":"brief.txt","mediaType":"text/plain","size":18,"destination":"/notes/1/files/opaque"}]}}"#.utf8))
        precondition(withFile.screen?.attachments?.first?.name == "brief.txt")
        precondition(withFile.screen?.attachments?.first?.detail == "File · 18 B")
        precondition(withFile.screen?.filePreview == nil)
        let preview = try decoder.decode(MobileReply.self, from: Data(##"{"version":1,"screen":{"route":"/notes/1/files/opaque","title":"Attachment","filePreview":{"file":{"id":"opaque","name":"Thoughts.md","mediaType":"text/markdown","size":18,"destination":"/notes/1/files/opaque","detail":"Markdown · 18 B","icon":"file"},"caption":"Private attachment","previewTitle":"Text preview","text":"# Thoughts"}}}"##.utf8))
        precondition(preview.screen?.filePreview?.file.name == "Thoughts.md")
        precondition(preview.screen?.filePreview?.file.detail == "Markdown · 18 B")
        precondition(preview.screen?.filePreview?.text == "# Thoughts")
        let actions = try decoder.decode([MobileAction].self, from: Data(#"[{"id":"save","label":"Done","primary":true},{"id":"share","label":"Share note","icon":"share"},{"id":"export","label":"Export"},{"id":"attachments","label":"Attachments"}]"#.utf8))
        let toolbar = MobileToolbarPlan(actions)
        precondition(toolbar.primary?.id == "save", "Done must never be hidden in automatic overflow")
        precondition(toolbar.overflow.map(\.id) == ["share", "export", "attachments"])
        let filesActions = try decoder.decode([MobileAction].self, from: Data(#"[{"id":"attach","label":"Add file","primary":true},{"id":"photo","label":"Choose photo"},{"id":"camera","label":"Take photo"}]"#.utf8))
        let filesToolbar = MobileToolbarPlan(filesActions)
        precondition(filesToolbar.primary?.id == "attach")
        precondition(filesToolbar.overflow.map(\.id) == ["photo", "camera"])
        let fallback = MobileToolbarPlan(Array(actions.dropFirst()))
        precondition(fallback.primary?.id == "share" && fallback.overflow.map(\.id) == ["export", "attachments"])
        precondition(MobileToolbarPlan([]).primary == nil)
        let old = try decoder.decode(MobileReply.self, from: Data(#"{"version":1,"response":{"version":1}}"#.utf8))
        precondition(old.fileId == nil && old.presentationId == nil && old.response?.files == nil)
        let pickJSON = #"{"id":"app-continuation","pick":{"title":"Import","extensions":["txt",".MD"],"maxBytes":1048576}}"#
        let request = try decoder.decode(MobileFiles.self, from: Data(pickJSON.utf8))
        precondition(request.isValid && request.export == nil)
        let normalizedExtensions = try MobileFileAccess.extensions(request.pick!)
        precondition(normalizedExtensions == ["txt", "md"])
        let replyJSON = #"{"version":1,"fileId":"opaque-runtime-task","response":{"version":1,"files":${files}}}"#.replacingOccurrences(of: "${files}", with: pickJSON)
        let reply = try decoder.decode(MobileReply.self, from: Data(replyJSON.utf8))
        precondition(reply.fileId == "opaque-runtime-task" && reply.fileId != reply.response?.files?.id)
        for json in [#"{"id":"none"}"#,
            #"{"id":"both","pick":{"title":"Import","maxBytes":1},"export":{"name":"a","mediaType":"text/plain","data":""}}"#, #"{"id":"oversized","pick":{"title":"Import","maxBytes":1048577}}"#,
            #"{"id":"negative","pick":{"title":"Import","maxBytes":-1}}"#, #"{"id":"","pick":{"title":"Import","maxBytes":1}}"#
        ] {
            let invalid = try decoder.decode(MobileFiles.self, from: Data(json.utf8))
            precondition(!invalid.isValid)
        }
        let export = try decoder.decode(MobileFiles.self, from: Data(#"{"id":"export","export":{"name":"report.txt","mediaType":"text/plain","data":"aGVsbG8="}}"#.utf8))
        precondition(export.isValid && export.pick == nil)
        precondition(MobileFileResult(status: .completed).wire["file"] == nil)
        let unexpected = MobileFilePayload(name: "ignored", mediaType: "text/plain", data: "")
        for status in [MobileFileStatus.cancelled, .denied, .unsupported, .failed] {
            let wire = MobileFileResult(status: status, file: unexpected).wire
            precondition(wire.count == 1 && wire["status"] as? String == status.rawValue)
        }
        var state = MobileFileTaskState()
        precondition(!state.receive() && state.present() && !state.present())
        precondition(state.receive() && !state.receive())
        precondition(state.report() && !state.report())
        state.finish()
        precondition(!state.receive() && !state.report() && !state.present())
        var preparation = MobileFileTaskState()
        precondition(preparation.report() && !preparation.report())
        var abandoned = MobileFileTaskState()
        abandoned.finish()
        precondition(!abandoned.report() && !abandoned.present())
        precondition(MobileFileAccess.sanitizedName("../../report.txt") == "report.txt")
        precondition(MobileFileAccess.sanitizedName(#"C:\private\report.txt"#) == "report.txt")
        precondition(MobileFileAccess.sanitizedName("bad\u{0000}:name.txt") == "badname.txt")
        for name in ["", ".", "..", "/"] { precondition(MobileFileAccess.sanitizedName(name) == "document") }
        precondition(MobileFileAccess.sanitizedName(String(repeating: "é", count: 300)).utf8.count <= 200)
        for suffix in ["", ".", "../txt", "bad/name", "bad\\name", "bad:extension", "bad\u{0000}"] {
            expectFailure(.failed) { _ = try MobileFileAccess.extensions(MobileFilePick(title: "", extensions: [suffix], maxBytes: 1)) }
        }
        let defaults = MobileFilePick(title: "Import", extensions: nil, maxBytes: MobileFileAccess.maximumBytes)
        let defaultTypes = try MobileFileAccess.contentTypes(defaults)
        precondition(!defaultTypes.isEmpty)
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: false)
        defer { try? FileManager.default.removeItem(at: directory) }
        let url = directory.appendingPathComponent("Chosen.TXT")
        let bytes = Data(repeating: 65, count: MobileFileAccess.maximumBytes)
        try bytes.write(to: url)
        let picked = try background { try MobileFileAccess.read(url, pick: request.pick!) }
        precondition(picked.name == "Chosen.TXT" && !picked.mediaType.isEmpty)
        precondition(Data(base64Encoded: picked.data) == bytes)
        let wire = MobileFileResult(status: .completed, file: picked).wire
        let encoded = try JSONSerialization.data(withJSONObject: wire)
        precondition(!String(decoding: encoded, as: UTF8.self).contains(directory.path))
        let payload = wire["file"] as! [String: String]
        precondition(Set(payload.keys) == Set(["name", "mediaType", "data"]))
        try (bytes + Data([66])).write(to: url)
        expectFailure(.failed) { _ = try background { try MobileFileAccess.read(url, pick: defaults) } }
        try Data([65, 66]).write(to: url)
        expectFailure(.failed) { _ = try background { try MobileFileAccess.read(url, pick: MobileFilePick(title: "", extensions: nil, maxBytes: 1)) } }
        expectFailure(.unsupported) { _ = try background { try MobileFileAccess.read(url, pick: MobileFilePick(title: "", extensions: ["md"], maxBytes: 100)) } }
        try Data().write(to: url)
        let empty = try background { try MobileFileAccess.read(url, pick: MobileFilePick(title: "", extensions: [], maxBytes: 0)) }
        precondition(empty.data.isEmpty)
        let link = directory.appendingPathComponent("link.txt")
        try FileManager.default.createSymbolicLink(at: link, withDestinationURL: url)
        expectFailure(.unsupported) { _ = try background { try MobileFileAccess.read(link, pick: defaults) } }
        expectFailure(.unsupported) { _ = try background { try MobileFileAccess.read(directory, pick: defaults) } }
        expectFailure(.failed) { _ = try background { try MobileFileAccess.read(URL(string: "https://example.invalid/file")!, pick: defaults) } }
        let exported = try background { try MobileFileAccess.prepareExport(MobileFileExport(name: "../../report.txt", mediaType: "text/plain", data: bytes.base64EncodedString())) }
        defer { try? FileManager.default.removeItem(at: exported.deletingLastPathComponent()) }
        precondition(exported.lastPathComponent == "report.txt")
        precondition(exported.deletingLastPathComponent().lastPathComponent.hasPrefix("gofastr-file-export-"))
        let exportedBytes = try Data(contentsOf: exported)
        precondition(exportedBytes == bytes)
        for data in ["%%%", (bytes + Data([66])).base64EncodedString(), String(repeating: "A", count: 1_398_108)] {
            expectFailure(.failed) { _ = try background { try MobileFileAccess.prepareExport(MobileFileExport(name: "report.txt", mediaType: "text/plain", data: data)) } }
        }
        precondition(MobileFileAccess.status(for: NSError(domain: NSCocoaErrorDomain, code: CocoaError.fileReadNoPermission.rawValue)) == .denied)
        precondition(MobileFileAccess.status(for: NSError(domain: NSPOSIXErrorDomain, code: 13)) == .denied)
        precondition(MobileFileAccess.status(for: NSError(domain: "provider", code: 1, userInfo: [NSUnderlyingErrorKey: NSError(domain: NSPOSIXErrorDomain, code: 1)])) == .denied)
    }
}
`

const incomingShareChecks = `
import Foundation
@main struct IncomingShareChecks {
 static func rejects(_ action: () throws -> Void) { do { try action(); fatalError("unsafe input accepted") } catch {} }
 static func check(_ value: @autoclosure () throws -> Bool, file: StaticString = #filePath, line: UInt = #line) rethrows { let checked = try value(); precondition(checked, file: file, line: line) }
 static func main() throws {
  let directory = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
  let inbox = try MobileIncomingShareInbox(directory: directory)
  try check(try inbox.next() == nil)
  let id = String(repeating: "a", count: 32)
  let item = MobileIncomingShareItem(identifier: id, title: "Shared", text: "one", files: nil)
  try inbox.append(item)
  try check(try inbox.next()?.text == "one")
  try check(try inbox.next()?.identifier == id)
  try inbox.append(MobileIncomingShareItem(identifier: id, title: nil, text: "must not replace", files: nil))
  try check(try inbox.next()?.text == "one")
  try inbox.acknowledge(id)
  try inbox.acknowledge(id)
  try inbox.append(item)
  try check(try inbox.next() == nil)
  rejects { try inbox.acknowledge("../outside") }
  rejects { try MobileIncomingShareRequest(operation: "next", identifier: id).validate() }
  rejects { try MobileIncomingShareItem(identifier: id, title: nil, text: String(repeating: "x", count: 65_537), files: nil).validate() }
  rejects { try MobileIncomingShareItem(identifier: id, title: nil, text: nil, files: nil).validate() }
  rejects { _ = try MobileIncomingShareFile(name: "../private", mediaType: "text/plain", data: "").bytes() }
  for n in 0..<16 {
   let identifier = String(format: "%032x", n)
   try inbox.append(MobileIncomingShareItem(identifier: identifier, title: nil, text: "bounded", files: nil))
  }
  rejects { try inbox.append(MobileIncomingShareItem(identifier: String(repeating: "b", count: 32), title: nil, text: "overflow", files: nil)) }
  let first = directory.appendingPathComponent(String(format: "%032x", 0) + ".json")
  try FileManager.default.setAttributes([.modificationDate: Date().addingTimeInterval(-8 * 24 * 60 * 60)], ofItemAtPath: first.path)
  try inbox.append(MobileIncomingShareItem(identifier: String(repeating: "b", count: 32), title: nil, text: "after expiry", files: nil))
  precondition(!FileManager.default.fileExists(atPath: first.path))
 }
}
`
