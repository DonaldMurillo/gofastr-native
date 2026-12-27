package macos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/macos/macfilebind"
)

func TestFileSettlementWiring(t *testing.T) {
	text := readMacSrc(t, "GofastrMac.swift")
	assertMacGuards(t, "AppKit file settlement", []macGuard{
		{"rejected import releases its admission", text, `if effectiveOutcome.isImport, error.code == "validation" {
                    // Go rejected the bytes or inputs before invoking the
                    // continuation. Release this admission with no payload.
                    return self.fileResult(.failed, id: id, session: session, column: column, values: values)
                }`},
		{"transfer blocks navigation from a clean screen", text, `private func leave(_ session: MacSession?, _ proceed: @escaping () -> Void,
                       cancelled: @escaping () -> Void, deferDiscard: (() -> Void)? = nil) {
        guard !busy else { return cancelled() }
        guard let top = session, top.dirty else { return proceed() }`},
	})
}

func TestFileStreamChecksCopyLengthAndCommitState(t *testing.T) {
	source, filesSource := readMacSrc(t, "GofastrMacFileStreams.swift"), readMacSrc(t, "GofastrMacFiles.swift")
	assertMacGuards(t, "AppKit stream", []macGuard{
		{"cancel only while copying a live stream and honor claim checks", source, "guard state == .copying, !released, claimed || !onlyIfClaimed else { return false }"},
		{"enter commit before rename", source, "state = .committing\n            }\n            guard rename(temporary, destination.path) == 0"},
		{"use the actual cancellation state at settlement", source, "let outcome = stream.isCancelled ? .cancelled : outcome"},
		{"reject a larger source before forwarding the chunk", source, "guard data.count <= remaining else { throw MacFileAccess.Failure.invalid }\n                try bridge.writeImport"},
		{"require the original size before finishing the import", source, "guard remaining == 0 else { throw MacFileAccess.Failure.invalid }\n        }\n        try check()\n        try bridge.finishImport"},
		{"finish multi-import only after every file copies", source, "try check()\n        try finishMultiImport(id)"},
		{"watch owner loss after copy until settlement", source, "final class MacFileSettlement"},
	})
	if !strings.Contains(filesSource, "picker.allowsMultipleSelection = multiple") {
		t.Fatal("missing AppKit multi-selection panel guard")
	}
}

func TestMacFileBindMultiImportEndToEnd(t *testing.T) {
	openMulti := func(t *testing.T, pick files.MultiPick, respond nativeui.FileRespond) (*nativeui.Runtime, string, string, string) {
		t.Helper()
		app := mustVal(nativeui.New("/edit", nativeui.Route{
			Path: "/edit",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				if c, ok := nativeui.RendererContract(ctx); !ok || c.Renderer != "appkit" || c.OperationSupport(nativeui.CapabilityFiles, nativeui.FileMultiImportOperation) != nativeui.SupportAvailable {
					t.Error("appkit contract did not advertise multi-import")
				}
				return nativeui.Screen{
					Title: "Editor", Form: &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "baseline"}}},
					Actions: []nativeui.Action{{ID: "import", Label: "Import"}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", MultiPick: &pick}}, nil
			}},
			Files: map[string]nativeui.FileRespond{"import": respond},
		}))(t)
		rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
		conn := helloAppKit(t, rt, []nativeui.Capability{nativeui.CapabilityDrafts, nativeui.CapabilityFiles},
			map[nativeui.Capability][]string{nativeui.CapabilityFiles: {nativeui.FileStreamOperation, nativeui.FileMultiImportOperation}})
		_, opened := sendMacOK(t, rt, nativeui.Command{Kind: "open", Connection: conn, Route: "/edit"})
		issued := runAppKitAction(t, rt, conn, opened.Instance, "act-1", "import", map[string]string{"body": "unsaved draft"})
		if issued.FileID == "" {
			t.Fatalf("multi-import admission failed: %+v", issued)
		}
		t.Cleanup(func() { macfilebind.Release(issued.FileID) })
		return rt, conn, opened.Instance, issued.FileID
	}

	t.Run("ordered import survives source removal and cleans scratch", func(t *testing.T) {
		input, scratch := t.TempDir(), t.TempDir()
		names, bodies := []string{"second.txt", "first.txt", "empty.txt"}, []string{"two-bytes", "one", ""}
		paths := make([]string, len(names))
		for i, name := range names {
			paths[i] = filepath.Join(input, name)
			must(t, os.WriteFile(paths[i], []byte(bodies[i]), 0o600))
		}
		var handles []*files.Handle
		var draft string
		defer func() {
			for _, h := range handles {
				h.Close()
			}
		}()
		pick := files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 3, MaxBytes: 16, MaxTotalBytes: 12}
		rt, conn, inst, id := openMulti(t, pick, func(_ context.Context, req nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
			handles, draft = slices.Clone(res.Handles), req.Values["body"]
			return nativeui.Result{Announcement: "Imported 3 files"}, nil
		})
		for i, path := range paths {
			data := mustVal(os.ReadFile(path))(t)
			must(t, macfilebind.BeginImport(id, scratch, names[i], "text/plain"))
			if len(data) > 0 {
				must(t, macfilebind.WriteImport(id, data))
			}
			must(t, macfilebind.FinishImport(id))
		}
		must(t, macfilebind.FinishMultiImport(id))
		sendMacOK(t, rt, nativeui.Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "res-1",
			FileID: id, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted}, Values: map[string]string{"body": "unsaved draft"}})
		macfilebind.Release(id)
		if draft != "unsaved draft" || len(handles) != len(names) {
			t.Fatalf("draft %q, handles %d", draft, len(handles))
		}
		for _, path := range paths {
			must(t, os.Remove(path))
		}
		for i, handle := range handles {
			info := handle.Info()
			if info.Name != names[i] || info.Size != int64(len(bodies[i])) {
				t.Fatalf("handle %d metadata = %+v", i, info)
			}
			r := mustVal(handle.Open())(t)
			got, err := io.ReadAll(r)
			r.Close()
			handle.Close()
			if err != nil || string(got) != bodies[i] {
				t.Fatalf("handle %d bytes = %q, want %q: %v", i, got, bodies[i], err)
			}
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived handle Close: %v, %v", entries, err)
		}
	})

	t.Run("rejected later file and limits clean up earlier snapshots", func(t *testing.T) {
		for _, mode := range []string{"over-count", "per-file", "total-bytes", "bad-extension"} {
			t.Run(mode, func(t *testing.T) {
				scratch := t.TempDir()
				pick := files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 6}
				_, _, _, id := openMulti(t, pick, func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
					t.Error("rejected multi-import invoked continuation")
					return nativeui.Result{}, nil
				})
				must(t, macfilebind.BeginImport(id, scratch, "first.txt", "text/plain"))
				must(t, macfilebind.WriteImport(id, []byte("1234")))
				must(t, macfilebind.FinishImport(id))
				switch mode {
				case "over-count":
					must(t, macfilebind.BeginImport(id, scratch, "second.txt", "text/plain"))
					must(t, macfilebind.FinishImport(id))
					if macfilebind.BeginImport(id, scratch, "third.txt", "text/plain") == nil {
						t.Fatal("over-count file accepted")
					}
				case "per-file":
					must(t, macfilebind.BeginImport(id, scratch, "second.txt", "text/plain"))
					if macfilebind.WriteImport(id, []byte("12345")) == nil {
						t.Fatal("oversized per-file write accepted")
					}
				case "total-bytes":
					must(t, macfilebind.BeginImport(id, scratch, "second.txt", "text/plain"))
					if macfilebind.WriteImport(id, []byte("123")) == nil {
						t.Fatal("combined total overflow accepted")
					}
				case "bad-extension":
					if macfilebind.BeginImport(id, scratch, "second.bin", "application/octet-stream") == nil {
						t.Fatal("disallowed extension accepted")
					}
				}
				if macfilebind.FinishMultiImport(id) == nil {
					t.Fatal("failed multi-import finished")
				}
				macfilebind.Release(id)
				if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
					t.Fatalf("scratch files survived release: %v, %v", entries, err)
				}
			})
		}
	})

	t.Run("revocation after copy before settlement cancels without invoking continuation", func(t *testing.T) {
		scratch := t.TempDir()
		var calls int
		rt, conn, inst, id := openMulti(t, files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 4, MaxTotalBytes: 8},
			func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				calls++
				return nativeui.Result{}, nil
			})
		for _, name := range []string{"first.txt", "second.txt"} {
			must(t, macfilebind.BeginImport(id, scratch, name, "text/plain"))
			must(t, macfilebind.WriteImport(id, []byte("ok")))
			must(t, macfilebind.FinishImport(id))
		}
		must(t, macfilebind.FinishMultiImport(id))
		macfilebind.Release(id)
		if macfilebind.Check(id) == nil {
			t.Fatal("released transfer passed Check")
		}
		_, res := sendMacCmd(t, rt, nativeui.Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "res-revoked",
			FileID: id, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted}})
		if res.Error != nil || res.Response == nil || res.Response.Announcement != "File task cancelled" || calls != 0 {
			t.Fatalf("revoked multi-import: %+v, calls %d", res, calls)
		}
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived revocation: %v, %v", entries, err)
		}
	})

	t.Run("finishing multi-import while a file is still open fails and rejects settlement", func(t *testing.T) {
		scratch := t.TempDir()
		var calls int
		rt, conn, inst, id := openMulti(t, files.MultiPick{Title: "Choose Files", Extensions: []string{".txt"}, MaxFiles: 2, MaxBytes: 8, MaxTotalBytes: 16},
			func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
				calls++
				return nativeui.Result{}, nil
			})
		must(t, macfilebind.BeginImport(id, scratch, "a.txt", "text/plain"))
		must(t, macfilebind.WriteImport(id, []byte("first")))
		must(t, macfilebind.FinishImport(id))
		must(t, macfilebind.BeginImport(id, scratch, "b.txt", "text/plain"))
		must(t, macfilebind.WriteImport(id, []byte("part")))
		if macfilebind.FinishMultiImport(id) == nil {
			t.Fatal("FinishMultiImport succeeded before FinishImport")
		}
		_, res := sendMacCmd(t, rt, nativeui.Command{Kind: "file-result", Connection: conn, Instance: inst, RequestID: "res-unfinished",
			FileID: id, FileResult: &nativeui.FileResult{Status: nativeui.EffectCompleted}})
		if res.Error == nil || res.Error.Code != "validation" || calls != 0 {
			t.Fatalf("unfinished multi-import settled: %+v, calls %d", res, calls)
		}
		macfilebind.Release(id)
		if entries, err := os.ReadDir(scratch); err != nil || len(entries) != 0 {
			t.Fatalf("scratch files survived unfinished release: %v, %v", entries, err)
		}
	})
}

func TestFileDropWiringGuards(t *testing.T) {
	dropSource, macSource := readMacSrc(t, "GofastrMacDrop.swift"), readMacSrc(t, "GofastrMac.swift")
	assertMacGuards(t, "AppKit file drop", []macGuard{
		{"inspects paths with lstat without following symlinks", dropSource, "guard lstat(url.path, &info) == 0"},
		{"rejects Finder aliases and packages", dropSource, "values.isAliasFile != true"},
		{"requires exactly one pasteboard item", dropSource, "guard let items = pasteboard.pasteboardItems, items.count == 1"},
		{"advertises stream, drop, and bookmarks with file streams", macSource, `if backend.fileStreams != nil { operations["files/v1"] = ["stream", "drop", "bookmarks"] }`},
		{"downgrades drop on older runtimes", macSource, `fallbackOperations["files/v1"] = ["stream"]`},
		{"marks drop action on wire", macSource, `"fileDrop": true`},
		{"cancels active transfers on stop", macSource, "filePanel.cancelAll()"},
	})
}

func TestFileDropRoundTripWithRuntime(t *testing.T) {
	t.Parallel()
	exe := compileMacSwift(t, runtimeDropDriver)
	for _, scenario := range []string{"round-trip", "missing-contract", "hover", "modal", "stop-admission", "stop-copy"} {
		t.Run(scenario, func(t *testing.T) { testFileDropWithRuntime(t, exe, scenario) })
	}
}

func testFileDropWithRuntime(t *testing.T, exe, scenario string) {
	t.Helper()
	workDir := t.TempDir()
	dataDir := filepath.Join(workDir, "data")
	must(t, os.MkdirAll(dataDir, 0o700))
	payload := make([]byte, 80<<10)
	for i := range payload {
		payload[i] = byte('a' + (i % 26))
	}
	wantDigest := sha256.Sum256(payload)
	validPath, badExtPath, oversizedPath := filepath.Join(workDir, "dropped.txt"), filepath.Join(workDir, "wrong.bin"), filepath.Join(workDir, "too-big.txt")
	must(t, os.WriteFile(validPath, payload, 0o600))
	must(t, os.WriteFile(badExtPath, []byte("binary"), 0o600))
	must(t, os.WriteFile(oversizedPath, bytes.Repeat([]byte("x"), 200<<10), 0o600))

	var mu sync.Mutex
	var importedCount, beginImportCnt int
	var importedName, importedType, importedDigest, importedDraft string
	var legacyDowngrade bool
	app := mustVal(nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Drop Form", FileDropAction: "import",
				Actions: []nativeui.Action{{ID: "import", Label: "Import File", Primary: true}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "text", Value: ""}}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{"import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "import", StreamPick: &files.StreamPick{Title: "Import Text", Extensions: []string{".txt"}, MaxBytes: 128 << 10}}}, nil
		}},
		Files: map[string]nativeui.FileRespond{"import": func(_ context.Context, req nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
			defer result.Handle.Close()
			info := result.Handle.Info()
			reader, err := result.Handle.Open()
			if err != nil {
				return nativeui.Result{}, err
			}
			defer reader.Close()
			got, err := io.ReadAll(reader)
			if err != nil {
				return nativeui.Result{}, err
			}
			sum := sha256.Sum256(got)
			mu.Lock()
			importedCount++
			importedName, importedType, importedDigest, importedDraft = info.Name, info.MediaType, hex.EncodeToString(sum[:]), req.Values["body"]
			mu.Unlock()
			return nativeui.Result{Announcement: fmt.Sprintf("Imported %s (%d bytes)", info.Name, info.Size)}, nil
		}},
	}))(t)
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)

	stopped := false
	tickets := make(map[string]int)
	var actions, results, cancels, finishes, stops int
	runMacRPC(t, exe, []string{dataDir, validPath, badExtPath, oversizedPath, scenario}, func(ctx context.Context, req map[string]any) (map[string]any, bool) {
		op, _ := req["op"].(string)
		switch op {
		case "command":
			rawPayload, _ := req["payload"].(string)
			var parsed nativeui.Command
			must(t, json.Unmarshal([]byte(rawPayload), &parsed))
			if scenario != "round-trip" && stopped {
				t.Errorf("command %q reached stopped backend", parsed.Kind)
			}
			if parsed.Kind == "action" {
				actions++
			} else if parsed.Kind == "file-result" {
				results++
			}
			if legacyReject, _ := req["legacyRejectDrop"].(bool); legacyReject && parsed.Kind == "hello" && parsed.Hello != nil && slices.Contains(parsed.Hello.Operations[nativeui.CapabilityFiles], nativeui.FileDropOperation) {
				mu.Lock()
				legacyDowngrade = true
				mu.Unlock()
				return map[string]any{"ok": true, "reply": `{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}`}, false
			}
			reply, err := rt.CommandJSON(ctx, rawPayload)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, false
			}
			var decoded nativeui.Reply
			must(t, json.Unmarshal([]byte(reply), &decoded))
			if decoded.FileID != "" {
				if _, exists := tickets[decoded.FileID]; !exists {
					tickets[decoded.FileID] = 0
					fid := decoded.FileID
					t.Cleanup(func() { macfilebind.Release(fid) })
				}
			}
			if scenario == "missing-contract" && parsed.Kind == "hello" {
				decoded.Contract = nil
				reply = string(mustVal(json.Marshal(decoded))(t))
			}
			return map[string]any{"ok": true, "reply": reply}, false
		case "beginImport":
			mu.Lock()
			beginImportCnt++
			mu.Unlock()
		case "finishImport":
			finishes++
		case "cancel":
			cancels++
		case "release":
			id, _ := req["id"].(string)
			if _, exists := tickets[id]; !exists {
				t.Errorf("release for an unknown ticket")
			}
			if scenario != "round-trip" && stopped {
				t.Error("ticket released after backend stop")
			}
			tickets[id]++
		case "stop":
			stops++
			stopped = true
			return map[string]any{"ok": true}, false
		case "done":
			return map[string]any{"ok": true}, true
		}
		if resp, handled := handleMacFileBindOp(op, req, true); handled {
			return resp, false
		}
		t.Fatalf("unexpected RPC op %q", op)
		return nil, true
	})

	for id, releases := range tickets {
		if releases != 1 {
			t.Errorf("ticket %s released %d times, want one", id, releases)
		}
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("temporary files left in dataDir: %v, %v", entries, err)
	}
	if scenario != "round-trip" {
		wantActions, wantTickets, wantResults, wantBegin, wantCancel := 0, 0, 0, 0, 0
		switch scenario {
		case "hover":
			wantActions, wantTickets, wantResults = 1, 1, 1
		case "stop-admission":
			wantActions, wantTickets = 1, 1
		case "stop-copy":
			wantActions, wantTickets, wantBegin, wantCancel = 1, 1, 1, 1
		}
		if actions != wantActions || len(tickets) != wantTickets || results != wantResults ||
			beginImportCnt != wantBegin || cancels != wantCancel || finishes != 0 || importedCount != 0 || stops != 1 {
			t.Fatalf("%s: counts %d/%d/%d/%d/%d/%d/%d/%d != %d/%d/%d/%d/%d/0/0/1",
				scenario, actions, len(tickets), results, beginImportCnt, cancels, finishes, importedCount, stops,
				wantActions, wantTickets, wantResults, wantBegin, wantCancel)
		}
		return
	}
	mu.Lock()
	defer mu.Unlock()
	if importedCount != 1 || importedName != "dropped.txt" || importedType != "text/plain" ||
		importedDigest != hex.EncodeToString(wantDigest[:]) || importedDraft != "draft survives drop" ||
		beginImportCnt != 1 || !legacyDowngrade {
		t.Fatalf("round-trip mismatch: count=%d name=%q type=%q draft=%q begins=%d legacy=%t",
			importedCount, importedName, importedType, importedDraft, beginImportCnt, legacyDowngrade)
	}
}

func TestBookmarkWiringGuards(t *testing.T) {
	bookmarksSource, macSource := readMacSrc(t, "GofastrMacBookmarks.swift"), readMacSrc(t, "GofastrMac.swift")
	streamsSource, filesSource := readMacSrc(t, "GofastrMacFileStreams.swift"), readMacSrc(t, "GofastrMacFiles.swift")
	assertMacGuards(t, "AppKit document bookmark", []macGuard{
		{"uses O_SEARCH for root directory traversal", bookmarksSource, `Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)`},
		{"uses component-wise O_SEARCH | O_DIRECTORY | O_NOFOLLOW traversal", bookmarksSource, "Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)"},
		{"opens regular files with O_RDONLY | O_NOFOLLOW | O_NONBLOCK", bookmarksSource, "Darwin.openat(parentFD, leaf, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)"},
		{"verifies S_IFREG and inode on opened fd", bookmarksSource, "(st.st_mode & S_IFMT) == S_IFREG"},
		{"verifies canonical path with F_GETPATH", bookmarksSource, "fcntl(fd, F_GETPATH, &pathBuf)"},
		{"coordinates bookmarked reads with NSFileCoordinator", bookmarksSource, "stream.coordinateRead(at: resolvedURL)"},
		{"tracks pendingRollback synchronously for immediate cancel", bookmarksSource, "private var pendingRollback: MacBookmarkRollbackGuard?"},
		{"drains in-flight bookmark persistence on cancelAll", filesSource, "bookmarkPersistGroup.wait()"},
		{"writes store atomically with 0600, fsync, and renameat", bookmarksSource, "Darwin.renameat(dirFD, tempName, dirFD, Self.storeFileName)"},
		{"excludes store from backups", bookmarksSource, "rv.isExcludedFromBackup = true"},
		{"enforces 32-entry and 256 KiB store caps", bookmarksSource, "static let maxBookmarks = 32\n    static let maxStoreBytes = 256 << 10"},
		{"streams directly from validated file descriptor", streamsSource, "func importValidatedDescriptor("},
		{"advertises bookmarks under files/v1", macSource, `if backend.fileStreams != nil { operations["files/v1"] = ["stream", "drop", "bookmarks"] }`},
		{"selectively downgrades only bookmarks on legacy hello", macSource, "Self.downgradeBookmarkHelloOperations(currentOperations, for: result)"},
		{"tracks negotiated bookmarks support from hello contract", macSource, "self.bookmarksEnabled = macContractSupportsBookmarks(reply.contract, advertised: bookmarks)"},
		{"gates showFile bookmarks on negotiated capability", macSource, "bookmarksSupported: bookmarksEnabled && backend.fileStreams != nil"},
		{"checks effectiveOutcome.isImport on validation error", macSource, `if effectiveOutcome.isImport, error.code == "validation"`},
		{"rolls back newly picked bookmarks when delivery is cancelled or rejected", macSource, "bookmarkRollback?.rollbackAfterRejection()"},
	})
}

func TestMacBookmarksSwiftZeroWarnings(t *testing.T) {
	t.Parallel()
	requireMacSwiftZeroWarnings(t)
}

func TestMacBookmarksStoreAndAdapter(t *testing.T) {
	t.Parallel()
	exe := compileMacSwift(t, bookmarkAdapterChecks)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, t.TempDir()).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("bookmark adapter checks failed: %v\n%s", err, out)
	}
}

func TestMacBookmarksRoundTripWithRuntime(t *testing.T) {
	t.Parallel()
	exe := compileMacSwift(t, runtimeBookmarkDriver)
	workDir := t.TempDir()
	dataDir, storeDir, docsDir := filepath.Join(workDir, "data"), filepath.Join(workDir, "bookmarks"), filepath.Join(workDir, "docs")
	for _, d := range []string{dataDir, docsDir} {
		must(t, os.MkdirAll(d, 0o700))
	}
	payload1, payload2 := make([]byte, (80<<10)+17), make([]byte, (96<<10)+17)
	for i := range payload1 {
		payload1[i] = byte('a' + (i % 26))
	}
	for i := range payload2 {
		payload2[i] = byte('A' + (i % 26))
	}
	wantDigest1, wantDigest2 := sha256.Sum256(payload1), sha256.Sum256(payload2)
	docPath := filepath.Join(docsDir, "memo.txt")
	must(t, os.WriteFile(docPath, payload1, 0o600))

	var mu sync.Mutex
	var savedID, leakedPathSeen string
	var reopenDigests []string
	var reopenSizes []int64
	var expiredSeen, forgottenSeen bool
	buildRT := func() *nativeui.Runtime {
		getID := func() string { mu.Lock(); defer mu.Unlock(); return savedID }
		app := mustVal(nativeui.New("/docs", nativeui.Route{
			Path: "/docs",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				if c, ok := nativeui.RendererContract(ctx); !ok || c.Renderer != "appkit" || c.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) != nativeui.SupportAvailable {
					t.Error("appkit contract did not negotiate files/v1 bookmarks")
				}
				return nativeui.Screen{
					Title: "Documents", Text: "Persistent bookmarks",
					Actions: []nativeui.Action{{ID: "pick", Label: "Pin", Primary: true}, {ID: "list", Label: "List"}, {ID: "reopen", Label: "Reopen"}, {ID: "reopen-small", Label: "Reopen Small"}, {ID: "forget", Label: "Forget"}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "pick", PickBookmark: &files.PickBookmark{Title: "Pin memo", Extensions: []string{".txt"}, MaxBytes: 1 << 20}}}, nil
				},
				"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "list", ListBookmarks: &files.ListBookmarks{}}}, nil
				},
				"reopen": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "reopen", ReopenBookmark: &files.ReopenBookmark{BookmarkID: getID(), MaxBytes: 1 << 20}}}, nil
				},
				"reopen-small": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "reopen-small", ReopenBookmark: &files.ReopenBookmark{BookmarkID: getID(), MaxBytes: 16}}}, nil
				},
				"forget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{ID: "forget", ForgetBookmark: &files.ForgetBookmark{BookmarkID: getID()}}}, nil
				},
			},
			Files: map[string]nativeui.FileRespond{
				"pick": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
					mu.Lock()
					savedID = res.Bookmark.ID
					mu.Unlock()
					return nativeui.Result{Announcement: "Pinned " + res.Bookmark.Name}, nil
				},
				"list": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
					active := 0
					for _, b := range res.Bookmarks {
						if b.Status == files.BookmarkActive {
							active++
						}
					}
					return nativeui.Result{Announcement: fmt.Sprintf("Listed %d active", active)}, nil
				},
				"reopen": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
					if res.Status != nativeui.EffectCompleted {
						if res.GrantStatus == files.BookmarkExpired {
							mu.Lock()
							expiredSeen = true
							mu.Unlock()
							return nativeui.Result{Announcement: "Grant expired"}, nil
						}
						return nativeui.Result{Announcement: "Grant " + string(res.GrantStatus)}, nil
					}
					defer res.Handle.Close()
					info := res.Handle.Info()
					r, err := res.Handle.Open()
					if err != nil {
						return nativeui.Result{}, err
					}
					defer r.Close()
					got, err := io.ReadAll(r)
					if err != nil {
						return nativeui.Result{}, err
					}
					sum := sha256.Sum256(got)
					mu.Lock()
					reopenDigests = append(reopenDigests, hex.EncodeToString(sum[:]))
					reopenSizes = append(reopenSizes, info.Size)
					mu.Unlock()
					return nativeui.Result{Announcement: fmt.Sprintf("Reopened %s (%d bytes)", info.Name, info.Size)}, nil
				},
				"reopen-small": func(context.Context, nativeui.Request, nativeui.FileResult) (nativeui.Result, error) {
					t.Error("oversized reopen should not invoke continuation")
					return nativeui.Result{}, nil
				},
				"forget": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
					if res.GrantStatus == files.BookmarkRevoked {
						mu.Lock()
						forgottenSeen = true
						mu.Unlock()
					}
					return nativeui.Result{Announcement: "Forgotten"}, nil
				},
			},
		}))(t)
		return mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)
	}
	runtimes := map[string]*nativeui.Runtime{"s1": buildRT(), "s2": buildRT()}
	runMacRPC(t, exe, []string{dataDir, storeDir, docPath}, func(ctx context.Context, req map[string]any) (map[string]any, bool) {
		op, _ := req["op"].(string)
		switch op {
		case "command":
			payload, _ := req["payload"].(string)
			for _, forbidden := range []string{workDir, docsDir, storeDir, docPath, "file://", "/private/", "/var/"} {
				if strings.Contains(payload, forbidden) {
					mu.Lock()
					leakedPathSeen = payload
					mu.Unlock()
				}
			}
			sess, _ := req["session"].(string)
			reply, err := runtimes[sess].CommandJSON(ctx, payload)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, false
			}
			var decoded nativeui.Reply
			if json.Unmarshal([]byte(reply), &decoded) == nil && decoded.FileID != "" {
				fid := decoded.FileID
				t.Cleanup(func() { macfilebind.Release(fid) })
			}
			return map[string]any{"ok": true, "reply": reply}, false
		case "editInPlace":
			f, err := os.OpenFile(docPath, os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return map[string]any{"ok": false, "error": err.Error()}, false
			}
			_, werr := f.Write(payload2)
			cerr := f.Close()
			if werr != nil || cerr != nil {
				return map[string]any{"ok": false, "error": fmt.Sprintf("%v / %v", werr, cerr)}, false
			}
			return map[string]any{"ok": true}, false
		case "stop":
			return map[string]any{"ok": true}, false
		case "done":
			return map[string]any{"ok": true}, true
		}
		if resp, handled := handleMacFileBindOp(op, req, true); handled {
			return resp, false
		}
		t.Fatalf("unexpected RPC op %q", op)
		return nil, true
	})
	mu.Lock()
	defer mu.Unlock()
	if leakedPathSeen != "" || !strings.HasPrefix(savedID, "bm-") || len(savedID) != 35 ||
		!slices.Equal(reopenDigests, []string{hex.EncodeToString(wantDigest1[:]), hex.EncodeToString(wantDigest2[:])}) ||
		!slices.Equal(reopenSizes, []int64{int64(len(payload1)), int64(len(payload2))}) ||
		!forgottenSeen || !expiredSeen {
		t.Fatalf("bookmark round-trip mismatch: leak=%q id=%q digests=%v sizes=%v forgot=%t expired=%t",
			leakedPathSeen, savedID, reopenDigests, reopenSizes, forgottenSeen, expiredSeen)
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived handle close: %v, %v", entries, err)
	}
}

func TestFolderImportWiringGuards(t *testing.T) {
	folderSource, filesSource := readMacSrc(t, "GofastrMacFolderImport.swift"), readMacSrc(t, "GofastrMacFiles.swift")
	streamsSource, macSource := readMacSrc(t, "GofastrMacFileStreams.swift"), readMacSrc(t, "GofastrMac.swift")
	assertMacGuards(t, "AppKit folder-import", []macGuard{
		{"uses O_SEARCH for root traversal", folderSource, `Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)`},
		{"uses component-wise O_SEARCH | O_DIRECTORY | O_NOFOLLOW traversal", folderSource, "Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)"},
		{"opens subdirectories with O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC", folderSource, "Darwin.openat(dirFD, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)"},
		{"enumerates via fdopendir", folderSource, "fdopendir(dupFD)"},
		{"opens regular files with O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC", folderSource, "Darwin.openat(leafDirFD, entry.leafName, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)"},
		{"coordinates folder-file reads with NSFileCoordinator", folderSource, "stream.coordinateRead(at: targetURL)"},
		{"re-verifies opened descriptor for Finder alias xattr", folderSource, `fgetxattr(fd, "com.apple.FinderInfo",`},
		{"entryResourceFlags fails closed on metadata errors", folderSource, "func entryResourceFlags(path: String, isDirectory: Bool) throws"},
		{"captures and re-verifies descriptor mtime and ctime across copy", streamsSource, "st.st_mtimespec.tv_sec"},
		{"configures NSOpenPanel for directories without treating packages as folders", filesSource, "picker.canChooseFiles = false\n        picker.canChooseDirectories = true\n        picker.allowsMultipleSelection = false\n        picker.resolvesAliases = false\n        picker.treatsFilePackagesAsDirectories = false"},
		{"exposes checkTransferActive and finishMultiImport on MacFileStream", streamsSource, "func finishMultiImport() throws"},
		{"advertises folder-import when finishMultiImport is bound", macSource, `operations["files/v1"]?.append("folder-import")`},
		{"selectively downgrades only folder-import on legacy hello", macSource, "Self.downgradeFolderImportHelloOperations(currentOperations, for: result)"},
		{"tracks negotiated folder-import support from hello contract", macSource, "self.folderImportEnabled = macContractSupportsFolderImport(reply.contract, advertised: folderImport)"},
		{"gates showFile folder-import on negotiated capability", macSource, "folderImportSupported: folderImportEnabled && backend.fileStreams?.finishMultiImport != nil"},
	})
}

func TestMacFolderImportSwiftZeroWarnings(t *testing.T) {
	t.Parallel()
	requireMacSwiftZeroWarnings(t)
}

func TestMacFolderImportAdapter(t *testing.T) {
	t.Parallel()
	exe := compileMacSwift(t, folderImportAdapterChecks)
	dir := t.TempDir()
	t.Cleanup(func() {
		for _, p := range []string{"security/exec-only-ancestor", "exec-only-ancestor"} {
			_ = os.Chmod(filepath.Join(dir, filepath.FromSlash(p)), 0o700)
		}
		for _, p := range []string{"security/denied-root/b.txt", "denied-root/b.txt"} {
			_ = os.Chmod(filepath.Join(dir, filepath.FromSlash(p)), 0o600)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(ctx, exe, dir).CombinedOutput(); err != nil {
		t.Fatalf("macOS folder-import adapter checks failed: %v\n%s", err, out)
	}
}

func TestMacFolderImportRoundTripWithRuntime(t *testing.T) {
	t.Parallel()
	exe := compileMacSwift(t, runtimeFolderImportDriver)
	workDir := t.TempDir()
	dataDir, validDir, symlinkDir, outsideDir := filepath.Join(workDir, "data"), filepath.Join(workDir, "project"), filepath.Join(workDir, "symlink-project"), filepath.Join(workDir, "outside")
	for _, d := range []string{dataDir, validDir, symlinkDir, outsideDir} {
		must(t, os.MkdirAll(d, 0o700))
	}
	largePayload := make([]byte, (80<<10)+13)
	for i := range largePayload {
		largePayload[i] = byte('a' + (i % 26))
	}
	tree := map[string][]byte{
		"root.txt": []byte("root-body"), "nested/deep/a.txt": []byte("nested-a"), "a/b/c/d/leaf.txt": []byte("depth-4"),
		"a/b/c/d/e/too_deep.txt": []byte("depth-5-excluded"), "large.txt": largePayload, "empty.txt": {},
		"ignored.bin": bytes.Repeat([]byte("z"), 200_000), "Bundle.app/Contents/Info.plist": []byte("<plist/>"), "Bundle.app/inside.txt": []byte("must-not-import"),
	}
	for rel, body := range tree {
		full := filepath.Join(validDir, filepath.FromSlash(rel))
		must(t, os.MkdirAll(filepath.Dir(full), 0o700))
		must(t, os.WriteFile(full, body, 0o600))
	}
	must(t, os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("secret"), 0o600))
	must(t, os.WriteFile(filepath.Join(symlinkDir, "ok.txt"), []byte("ok"), 0o600))
	must(t, os.Symlink(filepath.Join(outsideDir, "secret.txt"), filepath.Join(symlinkDir, "escape.txt")))

	var mu sync.Mutex
	var continuationCalls int
	var importedNames []string
	var importedHashes map[string]string
	var leakedPath string
	app := mustVal(nativeui.New("/files", nativeui.Route{
		Path: "/files",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if c, ok := nativeui.RendererContract(ctx); !ok || c.Renderer != "appkit" || c.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) != nativeui.SupportAvailable {
				t.Error("appkit contract did not negotiate files/v1 folder-import")
			}
			return nativeui.Screen{Title: "Folder Import", Text: "Ready", Actions: []nativeui.Action{{ID: "import-folder", Label: "Import Folder", Primary: true}}}, nil
		},
		Actions: map[string]nativeui.Handle{"import-folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			return nativeui.Result{Files: &nativeui.FileRequest{ID: "import-folder", FolderPick: &files.FolderPick{
				Title: "Choose Project Folder", Extensions: []string{".txt"}, MaxFiles: 16, MaxBytes: 1 << 20, MaxTotalBytes: 2 << 20, Recursive: true,
			}}}, nil
		}},
		Files: map[string]nativeui.FileRespond{"import-folder": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
			_ = os.RemoveAll(validDir)
			names := make([]string, 0, len(res.Handles))
			hashes := make(map[string]string, len(res.Handles))
			for _, h := range res.Handles {
				info := h.Info()
				names = append(names, info.Name)
				r, err := h.Open()
				if err != nil {
					h.Close()
					return nativeui.Result{}, err
				}
				raw, err := io.ReadAll(r)
				r.Close()
				h.Close()
				if err != nil {
					return nativeui.Result{}, err
				}
				if int64(len(raw)) != info.Size {
					return nativeui.Result{}, fmt.Errorf("size mismatch for %s: %d vs %d", info.Name, len(raw), info.Size)
				}
				sum := sha256.Sum256(raw)
				hashes[info.Name] = hex.EncodeToString(sum[:])
			}
			mu.Lock()
			continuationCalls++
			importedNames, importedHashes = names, hashes
			mu.Unlock()
			return nativeui.Result{Announcement: fmt.Sprintf("Imported %d files", len(names))}, nil
		}},
	}))(t)
	rt := mustVal(nativeui.NewRuntime(app, nativeui.RuntimeOptions{}))(t)

	runMacRPC(t, exe, []string{dataDir, validDir, symlinkDir}, func(ctx context.Context, req map[string]any) (map[string]any, bool) {
		op, _ := req["op"].(string)
		switch op {
		case "command":
			raw, _ := req["raw"].(string)
			if strings.Contains(raw, workDir) || strings.Contains(raw, validDir) || strings.Contains(raw, symlinkDir) {
				mu.Lock()
				leakedPath = raw
				mu.Unlock()
			}
			reply, err := rt.CommandJSON(ctx, raw)
			if err != nil {
				return map[string]any{"error": err.Error()}, false
			}
			return map[string]any{"reply": reply}, false
		case "done":
			return map[string]any{}, true
		}
		if resp, handled := handleMacFileBindOp(op, req, false); handled {
			return resp, false
		}
		return map[string]any{}, false
	})

	wantNames := []string{"a/b/c/d/leaf.txt", "empty.txt", "large.txt", "nested/deep/a.txt", "root.txt"}
	if leakedPath != "" || continuationCalls != 1 || !slices.Equal(importedNames, wantNames) {
		t.Fatalf("folder import mismatch: leak=%q calls=%d names=%v", leakedPath, continuationCalls, importedNames)
	}
	for _, name := range wantNames {
		sum := sha256.Sum256(tree[name])
		if importedHashes[name] != hex.EncodeToString(sum[:]) {
			t.Errorf("hash mismatch for %s", name)
		}
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch directory retained files: %v, %v", entries, err)
	}
}

const fileChecks = `
func fileDefinition(_ json: String) throws -> MacFiles { try response(#"{"version":1,"files":"# + json + "}").files! }
func checkFileError(_ outcome: MacFileOutcome, _ body: () throws -> Void) {
    do {
        try body()
        expect(false, "file operation should fail")
    } catch { expect(MacFileAccess.outcome(for: error) == outcome, "file failure maps to the expected status") }
}
func checkFilePolicy(in dir: URL) throws {
    let limit = 1_048_576
    let url = dir.appendingPathComponent("Note.TXT")
    let contents = Data(repeating: 0x61, count: limit)
    try contents.write(to: url)
    let picked = try MacFileAccess.read(url, suffixes: [".txt"], limit: limit)
    let payload = picked.wire["file"] as! [String: String]
    expect(payload["name"] == "Note.TXT" && payload["mediaType"] == "text/plain", "pick returns plain filename and MIME type")
    expect(Data(base64Encoded: payload["data"]!) == contents, "pick reads exactly 1 MiB")
    checkFileError(.failed) { _ = try MacFileAccess.read(url, suffixes: [], limit: limit - 1) }
    checkFileError(.failed) { _ = try MacFileAccess.read(url, suffixes: [], limit: limit + 1) }
    checkFileError(.unsupported) { _ = try MacFileAccess.read(url, suffixes: [".md"], limit: limit) }
    checkFileError(.unsupported) { _ = try MacFileAccess.read(dir, suffixes: [], limit: limit) }
    let link = dir.appendingPathComponent("Link.txt")
    try FileManager.default.createSymbolicLink(at: link, withDestinationURL: url)
    checkFileError(.unsupported) { _ = try MacFileAccess.read(link, suffixes: [], limit: limit) }
    let fifo = dir.appendingPathComponent("pipe.txt")
    expect(mkfifo(fifo.path, 0o600) == 0, "create a FIFO fixture")
    checkFileError(.unsupported) { _ = try MacFileAccess.read(fifo, suffixes: [], limit: limit) }
    let empty = dir.appendingPathComponent("Empty.txt")
    try Data().write(to: empty)
    let emptyResult = try MacFileAccess.read(empty, suffixes: [], limit: limit)
    expect(emptyResult == .picked(name: "Empty.txt", mediaType: "text/plain", data: ""), "empty files use empty base64")
    try MacFileAccess.write(.init(name: "Note.TXT", data: contents.base64EncodedString()), to: empty)
    expect(try Data(contentsOf: empty) == contents, "atomic export replaces a file at the limit")
    checkFileError(.failed) { try MacFileAccess.write(.init(name: "Note.TXT", data: Data(count: limit + 1).base64EncodedString()), to: empty) }
    checkFileError(.failed) { try MacFileAccess.write(.init(name: "Note.TXT", data: "%%"), to: empty) }
    checkFileError(.failed) { try MacFileAccess.write(.init(name: "../Note.TXT", data: ""), to: empty) }
    expect(try Data(contentsOf: empty) == contents, "invalid exports leave the destination intact")
    let noAccess = NSError(domain: NSPOSIXErrorDomain, code: Int(EACCES))
    let provider = NSError(domain: "provider", code: 1, userInfo: [NSUnderlyingErrorKey: noAccess])
    expect(MacFileAccess.outcome(for: provider) == .denied, "provider permission errors are denied")
    expect(MacFileAccess.outcome(for: CocoaError(.userCancelled)) == .cancelled, "provider cancellation is normalized")
    for outcome in [MacFileOutcome.saved, .cancelled, .denied, .unsupported, .failed] {
        expect(outcome.wire["file"] == nil, "only a successful pick carries content")
    }
}
final class FileWireLog {
    private let lock = NSLock()
    private var commands: [[String: Any]] = []
    func record(_ command: [String: Any]) {
        lock.lock()
        defer { lock.unlock() }
        commands.append(command)
    }
    func matching(_ kind: String) -> [[String: Any]] {
        lock.lock()
        defer { lock.unlock() }
        return commands.filter { $0["kind"] as? String == kind }
    }
}
func awaitUI(_ message: String, _ condition: () -> Bool) {
    let deadline = Date().addingTimeInterval(5)
    while !condition() && Date() < deadline { RunLoop.current.run(until: Date().addingTimeInterval(0.01)) }
    expect(condition(), message)
}
func checkFileWiring(in dir: URL) throws {
    let log = FileWireLog()
    let source = dir.appendingPathComponent("Import.txt")
    let dest = dir.appendingPathComponent("Export.txt")
    try Data("picked content".utf8).write(to: source)
    let picker = #"{"id":"definition-import","pick":{"title":"Open a note","extensions":[".txt"],"maxBytes":256}}"#
    let exporter = #"{"id":"definition-export","export":{"name":"Export.txt","data":"ZHJhZnQgYnl0ZXM=","mediaType":"text/plain"}}"#
    let rootScreen = #"{"route":"/","title":"File Fixture","actions":[{"id":"export","label":"Save As","primary":true},{"id":"show","label":"Show Sheet","icon":"info"}],"form":{"fields":[{"key":"body","label":"Body","kind":"text","value":""}]}}"#
    let sheetScreen = #"{"route":"/sheet","title":"Sheet Fixture","actions":[{"id":"import","label":"Open","primary":true}],"text":"Choose a document."}"#
    let editor = #"{"baseline":{"body":""},"values":{"body":"draft bytes"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        let kind = input["kind"] as? String
        switch kind {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let capabilities = hello?["capabilities"] as? [String: String]
            let operations = hello?["operations"] as? [String: [String]]
            expect(capabilities?["files/v1"] == "available" && operations?["files/v1"] == nil, "hello advertises bounded files only")
            return reply(#""connection":"appkit-fixture""#)
        case "open":
            if input["route"] as? String == "/sheet" { return reply(#""instance":"sheet","screen":"# + sheetScreen) }
            return reply(#""instance":"root","editor":"# + editor + #","screen":"# + rootScreen)
        case "action":
            return reply(#""response":{"version":1,"files":"# + exporter + "}")
        case "complete":
            let request = input["requestId"] as? String
            if let action = log.matching("action").first(where: { $0["requestId"] as? String == request })?["action"] as? String {
                if action == "show" { return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}"#) }
                if action == "export" { return reply(#""fileId":"opaque-export","response":{"version":1,"files":"# + exporter + "}") }
                let pickNumber = log.matching("action").filter { $0["action"] as? String == "import" }.count
                if pickNumber == 3 {
                    expect(log.matching("file-result").contains {
                        $0["fileId"] as? String == "opaque-import-2" && ($0["fileResult"] as? [String: String]) == ["status": "failed"]
                    }, "a new Open is admitted only after the rejected import releases its admission")
                }
                return reply(#""fileId":"opaque-import-\#(pickNumber)","response":{"version":1,"files":"# + picker + "}")
            }
            let submitted = log.matching("file-result").first { $0["requestId"] as? String == request }
            expect(submitted != nil, "complete reads the result's identity")
            if input["instance"] as? String == "sheet" {
                if (submitted?["fileResult"] as? [String: String])?["status"] == "cancelled" { return reply(#""response":{"version":1,"announcement":"File task cancelled"}"#) }
                if (submitted?["fileResult"] as? [String: String])?["status"] == "failed" { return reply(#""response":{"version":1,"announcement":"File access failed"}"#) }
                return reply(#""response":{"version":1,"navigation":{"kind":"dismiss"}}"#)
            }
            return reply(#""editor":"# + editor + #","response":{"version":1}"#)
        case "file-result":
            if input["fileId"] as? String == "opaque-export" { throw MacFailure(message: "missing acknowledgement") }
            if input["fileId"] as? String == "opaque-import-2", (input["fileResult"] as? [String: Any])?["status"] as? String == "completed" {
                return reply(#""error":{"code":"validation","message":"Go rejected the selected file"}"#)
            }
            return reply(#""response":{"version":1}"#)
        default: return #"{"version":1}"#
        }
    })
    var answer: MacFilePanel.Selection?
    var panelCount = 0
    let panel = MacFilePanel { panel, owner, callback in
        panelCount += 1
        if let picker = panel as? NSOpenPanel {
            expect(owner.title == "Sheet Fixture" && owner.sheetParent != nil, "Open belongs to the current app sheet")
            expect(picker.title == "Open a note" && picker.canChooseFiles && !picker.canChooseDirectories && !picker.allowsMultipleSelection && !picker.allowedContentTypes.isEmpty, "native Open panel policy")
        } else {
            expect(owner.attachedSheet == nil && owner.sheetParent == nil, "Save As belongs to the main window")
            expect(panel.nameFieldStringValue == "Export.txt", "Save As offers the suggested leaf name")
        }
        answer = callback
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, statusBarHost: FakeStatusBarHost())
    renderer.start(directory: dir.path, title: "Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    func toolbarAction(_ label: String) -> NSToolbarItem? {
        host.toolbar?.items.first { $0.label == label }
    }
    func click(_ item: NSToolbarItem) { expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch toolbar action") }
    func shows(_ text: String, in view: NSView) -> Bool {
        if let label = view as? NSTextField, !label.isHidden, label.stringValue == text { return true }
        return view.subviews.contains { shows(text, in: $0) }
    }
    awaitUI("root actions are drawn") { toolbarAction("Save As") != nil }
    click(toolbarAction("Save As")!)
    awaitUI("Save As is admitted") { panelCount == 1 }
    expect(renderer.shouldTerminate() == .terminateCancel && !renderer.windowShouldClose(host), "a pending file task keeps its owner alive")
    answer?(.OK, dest)
    answer?(.OK, dest)
    awaitUI("Save As settles with complete") { shows("File saved", in: host.contentView!) }
    let saved = log.matching("file-result")[0]
    expect(saved["fileId"] as? String == "opaque-export" && saved["instance"] as? String == "root", "export returns to the issuing screen")
    expect(saved["values"] as? [String: String] == ["body": "draft bytes"], "export result preserves the draft buffer")
    expect(saved["fileResult"] as? [String: String] == ["status": "completed"], "export sends status only")
    expect(try String(contentsOf: dest, encoding: .utf8) == "draft bytes", "Save As writes the submitted bytes")
    click(toolbarAction("Show Sheet")!)
    awaitUI("export releases its owner and the next action opens a sheet") { host.attachedSheet != nil }
    let sheetController = host.attachedSheet!.contentViewController as! MacSheetController
    sheetController.onAction?("import")
    awaitUI("Open is admitted in the sheet") { panelCount == 2 }
    answer?(.cancel, nil)
    awaitUI("the cancelled Open keeps its sheet and becomes ready again") { shows("File task cancelled", in: sheetController.view) }
    sheetController.onAction?("import")
    awaitUI("Open after cancellation is admitted") { panelCount == 3 }
    answer?(.OK, source)
    awaitUI("a rejected pick settles as failed and keeps the sheet open") { shows("File access failed", in: sheetController.view) }
    let rejected = log.matching("file-result")
    expect(rejected.count == 4 && rejected[2]["fileId"] as? String == "opaque-import-2" && rejected[3]["fileId"] as? String == "opaque-import-2", "rejected pick retries only its original admission")
    expect(rejected[2]["requestId"] as? String != nil && rejected[3]["requestId"] as? String != nil &&
        rejected[2]["requestId"] as? String != rejected[3]["requestId"] as? String, "failure settlement uses a new request identity")
    expect(rejected[3]["fileResult"] as? [String: String] == ["status": "failed"], "failure settlement carries no file payload")
    sheetController.onAction?("import")
    awaitUI("Open after a rejected import is admitted") { panelCount == 4 }
    answer?(.OK, source)
    answer?(.cancel, nil)
    awaitUI("the import continuation closes its sheet") { host.attachedSheet == nil }
    let outcomes = log.matching("file-result")
    expect(outcomes.count == 5 && panelCount == 4, "duplicate callbacks and a lost acknowledgement do not repeat work")
    expect(outcomes[1]["fileId"] as? String == "opaque-import-1", "cancel resolves the first admission")
    expect(outcomes[1]["fileResult"] as? [String: String] == ["status": "cancelled"], "cancellation carries no payload")
    let imported = outcomes[4]
    expect(imported["fileId"] as? String == "opaque-import-3" && imported["instance"] as? String == "sheet", "import uses the sheet's new admission")
    let fileResult = imported["fileResult"] as! [String: Any]
    let file = fileResult["file"] as! [String: String]
    expect(file == ["name": "Import.txt", "mediaType": "text/plain", "data": Data("picked content".utf8).base64EncodedString()], "result contains bounded content and metadata with no path")
    host.orderOut(nil)
    renderer.stop()
}
func checkFileTransferBlocksNavigation(in dir: URL) {
    let log = FileWireLog()
    let releaseResult = DispatchSemaphore(value: 0)
    let picker = #"{"id":"definition-import","pick":{"title":"Open a note","extensions":[".txt"],"maxBytes":256}}"#
    let rootScreen = #"{"route":"/","title":"Files","text":"Ready to import.","tabs":[{"id":"files","label":"Files","route":"/"},{"id":"other","label":"Other","route":"/other"}],"activeTab":"files","actions":[{"id":"import","label":"Open","primary":true}]}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello": return #"{"version":1,"connection":"file-transfer-fixture"}"#
        case "open":
            switch input["route"] as? String {
            case "/": return #"{"version":1,"instance":"files","screen":"# + rootScreen + "}"
            case "/imported": return #"{"version":1,"instance":"imported","screen":{"route":"/imported","title":"Imported","text":"The import continuation ran."}}"#
            default: return #"{"version":1,"instance":"other","screen":{"route":"/other","title":"Other","text":"The other tab opened."}}"#
            }
        case "action": return #"{"version":1,"response":{"version":1}}"#
        case "complete":
            let request = input["requestId"] as? String
            if log.matching("action").contains(where: { $0["requestId"] as? String == request }) { return #"{"version":1,"fileId":"pending-import","response":{"version":1,"files":"# + picker + "}}" }
            expect(log.matching("file-result").contains { $0["requestId"] as? String == request }, "complete settles the blocked import")
            return #"{"version":1,"response":{"version":1,"navigation":{"kind":"sheet","route":"/imported"}}}"#
        case "file-result":
            expect(input["instance"] as? String == "files" && input["fileId"] as? String == "pending-import" &&
                (input["fileResult"] as? [String: Any])?["status"] as? String == "completed", "the original screen submits the pick")
            expect(releaseResult.wait(timeout: .now() + 10) == .success, "the fixture released the pending file result")
            return #"{"version":1,"response":{"version":1}}"#
        default: return #"{"version":1}"#
        }
    })
    var answer: MacFilePanel.Selection?
    let panel = MacFilePanel { _, _, callback in answer = callback }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, statusBarHost: FakeStatusBarHost())
    renderer.start(directory: dir.path, title: "Transfer fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        releaseResult.signal()
        if let sheet = host.attachedSheet { host.endSheet(sheet) }
        host.orderOut(nil)
        renderer.stop()
    }
    awaitUI("the clean screen is shown") { host.toolbar?.items.contains { $0.label == "Open" } == true }
    let split = host.contentViewController as! NSSplitViewController
    let sidebar = split.splitViewItems[0].viewController as! MacSidebarController
    let tabs = (sidebar.view as! NSScrollView).documentView as! NSTableView
    let content = split.splitViewItems[1].viewController as! MacPaneController
    expect(tabs.selectedRow == 0 && content.screen?.route == "/", "the main tab owns the import")
    let open = host.toolbar!.items.first { $0.label == "Open" }!
    expect(NSApp.sendAction(open.action!, to: open.target, from: open), "dispatch Open on the clean screen")
    awaitUI("Open is admitted on the clean screen") { answer != nil }
    answer?(.OK, dir.appendingPathComponent("Import.txt"))
    awaitUI("the file result reached the backend") { log.matching("file-result").count == 1 }
    tabs.selectRowIndexes(IndexSet(integer: 1), byExtendingSelection: false)
    expect(tabs.selectedRow == 0 && content.screen?.route == "/" && host.attachedSheet == nil, "tab selection is reverted while the file result is pending")
    releaseResult.signal()
    awaitUI("the import continuation opens its sheet") { host.attachedSheet?.title == "Imported" }
    expect(content.screen?.route == "/" && log.matching("open").compactMap { $0["route"] as? String } == ["/", "/imported"], "settling the file does not replay the rejected tab switch")
}
`

const fileChecksRun = `
try FileManager.default.createDirectory(at: filesTemp, withIntermediateDirectories: false)
defer { try? FileManager.default.removeItem(at: filesTemp) }
try checkFilePolicy(in: filesTemp)
if case .streamPick = try fileDefinition(#"{"id":"stream","streamPick":{"title":"Stream","maxBytes":3145728}}"#) {} else { expect(false, "stream picks can exceed the small-file limit") }
if case .invalid = try fileDefinition(#"{"id":"bad","pick":{},"export":{}}"#) {} else { expect(false, "ambiguous requests cannot open a panel") }
try checkFileWiring(in: filesTemp)
checkFileTransferBlocksNavigation(in: filesTemp)
`

const streamFileChecks = `
func checkFileStreams(in dir: URL, helloFile: URL) throws {
    let log = FileWireLog()
    let destination = dir.appendingPathComponent("Stream.bin")
    let previous = Data("keep the existing export".utf8)
    let bytes = Data((0..<((2 << 20) + 17)).map { UInt8(truncatingIfNeeded: $0) })
    let chunkSize = 32 << 10
    let interrupted = DispatchSemaphore(value: 0)
    var positions: [String: Int] = [:]
    var imported = Data()
    let streams = GofastrMacFileStreams(chunkSize: chunkSize, beginImport: { id, directory, name, mediaType in
            expect(!Thread.isMainThread && id.hasPrefix("opaque-open-"), "import starts on a worker with the admitted ID")
            expect(directory == dir.path && name == "Stream.bin" && mediaType == MacFileAccess.mediaType(of: destination), "the bridge receives the app directory and leaf metadata")
            imported = Data()
        }, writeImport: { id, data in
            expect(!Thread.isMainThread && (1...chunkSize).contains(data.count), "import uses bounded binary chunks off the UI thread")
            imported.append(data)
            if id == "opaque-open-2" {
                log.record(["kind": "blocked", "id": id])
                expect(interrupted.wait(timeout: .now() + 5) == .success, "owner loss cancels the import worker")
            }
            if imported.count == data.count && (id == "opaque-open-4" || id == "opaque-open-5") {
                let source = try FileHandle(forWritingTo: destination)
                defer { try? source.close() }
                if id == "opaque-open-4" { try source.truncate(atOffset: UInt64(chunkSize)) } else {
                    try source.seekToEnd()
                    try source.write(contentsOf: Data([42]))
                }
            }
        }, finishImport: { id in
            log.record(["kind": "finishedImport", "id": id])
            expect(id == "opaque-open-1" && imported == bytes, "the imported snapshot matches every exported byte")
        }, readExport: { id in
            expect(!Thread.isMainThread && id.hasPrefix("opaque-save-"), "export opens on a worker with the admitted ID")
            let offset = positions[id, default: 0]
            if offset != 0 && id != "opaque-save-1" && id != "opaque-save-after-commit" {
                if id == "opaque-save-2" {
                    log.record(["kind": "blocked", "id": id])
                    expect(interrupted.wait(timeout: .now() + 5) == .success, "Cancel unblocks the export source")
                }
                throw CocoaError(.fileReadUnknown)
            }
            let end = min(bytes.count, offset + chunkSize)
            positions[id] = end
            return bytes.subdata(in: offset..<end)
        }, check: { _ in }, cancel: { id in log.record(["kind": "cancel", "id": id]); interrupted.signal() }, release: { id in log.record(["kind": "release", "id": id]) })
    let root = #"{"route":"/","title":"Streams","actions":[{"id":"save","label":"Save As","primary":true},{"id":"sheet","label":"Choose","icon":"file"}],"form":{"fields":[{"key":"body","label":"Body","kind":"text","value":""}]}}"#
    let draft = #"{"baseline":{"body":""},"values":{"body":"unsaved"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let sheet = #"{"route":"/sheet","title":"Stream Owner","actions":[{"id":"open","label":"Open","primary":true}]}"#
    let pick = #"{"id":"pick-definition","streamPick":{"title":"Open Large File","extensions":[".bin"],"maxBytes":3145728}}"#
    let save = #"{"id":"save-definition","streamExport":{"name":"Stream.bin","mediaType":"application/octet-stream"}}"#
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let operations = hello?["operations"] as? [String: [String]]
            try Data(raw.utf8).write(to: helloFile)
            expect(operations?["files/v1"] == ["stream", "drop", "bookmarks"], "the binary bridge enables stream, drop, and bookmarks negotiation")
            return reply(#""connection":"stream-fixture""#)
        case "open":
            if input["route"] as? String == "/sheet" { return reply(#""instance":"owner","screen":"# + sheet) }
            return reply(#""instance":"root","screen":"# + root + #","editor":"# + draft)
        case "complete":
            let request = input["requestId"] as? String
            let actions = log.matching("action")
            if let action = actions.first(where: { $0["requestId"] as? String == request })?["action"] as? String {
                if action == "sheet" { return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}"#) }
                let number = actions.filter { $0["action"] as? String == action }.count
                return reply(#""fileId":"opaque-\#(action)-\#(number)","response":{"version":1,"files":"# + (action == "open" ? pick : save) + "}")
            }
            let result = log.matching("file-result").first { $0["requestId"] as? String == request }!
            let id = result["fileId"] as! String
            if id == "opaque-open-1" { return reply(#""response":{"version":1,"navigation":{"kind":"dismiss"}}"#) }
            return reply(#""editor":"# + draft + #","response":{"version":1,"announcement":"\#(id) settled"}"#)
        case "file-result":
            return reply(#""response":{"version":1}"#)
        default: return #"{"version":1}"#
        }
    }, fileStreams: streams)
    var answer: MacFilePanel.Selection?
    var chooser: NSSavePanel?
    var owner: NSWindow?
    let panel = MacFilePanel { panel, window, callback in
        chooser = panel
        owner = window
        answer = callback
    }
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, statusBarHost: FakeStatusBarHost())
    renderer.start(directory: dir.path, title: "Stream Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    func click(_ label: String) {
        let item = host.toolbar!.items.first { $0.label == label }!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch " + label)
    }
    func contains(_ view: NSView, _ text: String) -> Bool {
        if let label = view as? NSTextField, label.stringValue == text { return true }
        return view.subviews.contains { contains($0, text) }
    }
    func button(in view: NSView) -> NSButton? {
        if let button = view as? NSButton, button.title == "Cancel" { return button }
        return view.subviews.lazy.compactMap { button(in: $0) }.first
    }
    func select(_ response: NSApplication.ModalResponse) {
        awaitUI("chooser supplied a callback") { answer != nil }
        let callback = answer!
        answer = nil
        callback(response, response == .OK ? destination : nil)
        callback(.OK, destination)
    }
    func outcome(_ id: String, _ status: String, _ instance: String) {
        let results = log.matching("file-result").filter { $0["fileId"] as? String == id }
        expect(results.count == 1 && results[0]["instance"] as? String == instance && results[0]["fileResult"] as? [String: String] == ["status": status], "one path-free result for " + id)
    }
    func saveAs(_ number: Int) {
        click("Save As")
        awaitUI("Save As is admitted") { answer != nil }
        expect(owner === host && chooser?.nameFieldStringValue == "Stream.bin", "Save As belongs to the root window")
        select(.OK)
        if number == 2 {
            awaitUI("the partial export waits in its owner's copy sheet") {
                host.attachedSheet != nil && log.matching("blocked").contains { $0["id"] as? String == "opaque-save-2" }
            }
            expect(!renderer.windowShouldClose(host) && renderer.shouldTerminate() == .terminateCancel, "the active copy keeps the owner busy")
            button(in: host.attachedSheet!.contentView!)!.performClick(nil)
        }
        awaitUI("Save As finishes its copy and settlement") { contains(host.contentView!, "opaque-save-\(number) settled") }
        expect(host.attachedSheet == nil, "the copy sheet has ended")
    }
    func open() -> NSWindow {
        click("Choose")
        awaitUI("the app sheet is open") { host.attachedSheet?.title == "Stream Owner" }
        let sheet = host.attachedSheet!
        (sheet.contentViewController as! MacSheetController).onAction?("open")
        awaitUI("Open is admitted") { answer != nil }
        let picker = chooser as! NSOpenPanel
        expect(owner === sheet && picker.canChooseFiles && !picker.canChooseDirectories && !picker.allowsMultipleSelection && !picker.allowedContentTypes.isEmpty, "Open is single-file and belongs to its app sheet")
        return sheet
    }
    awaitUI("the root can export") { host.toolbar?.items.contains { $0.label == "Save As" } == true }
    try previous.write(to: destination)
    saveAs(1)
    expect(try Data(contentsOf: destination) == bytes, "Save As atomically replaces the old file with the full stream")
    outcome("opaque-save-1", "completed", "root")
    expect(log.matching("file-result")[0]["values"] as? [String: String] == ["body": "unsaved"], "export retains the draft")
    _ = open()
    select(.OK)
    awaitUI("a streamed import can apply continuation navigation") { host.attachedSheet == nil }
    outcome("opaque-open-1", "completed", "owner")
    try previous.write(to: destination)
    saveAs(2)
    outcome("opaque-save-2", "cancelled", "root")
    expect(try Data(contentsOf: destination) == previous, "cancelling an export leaves the previous file intact")
    saveAs(3)
    outcome("opaque-save-3", "failed", "root")
    expect(try Data(contentsOf: destination) == previous, "a source failure leaves the previous file intact")
    expect(try !FileManager.default.contentsOfDirectory(atPath: dir.path).contains { $0.hasPrefix(".gofastr-export-") }, "no temporary export survives success, failure or cancellation")
    try bytes.write(to: destination)
    let lost = open()
    select(.OK)
    awaitUI("the nested copy sheet belongs to the app sheet") {
        lost.attachedSheet != nil && log.matching("blocked").contains { $0["id"] as? String == "opaque-open-2" }
    }
    host.endSheet(lost)
    awaitUI("ending the owner cancels and releases the transfer") {
        log.matching("release").contains { $0["id"] as? String == "opaque-open-2" } && log.matching("close").count == 2
    }
    outcome("opaque-open-2", "cancelled", "owner")
    let remaining = open()
    select(.cancel)
    awaitUI("chooser cancellation settles on its live owner") { contains(remaining.contentView!, "opaque-open-3 settled") }
    outcome("opaque-open-3", "cancelled", "owner")
    expect(log.matching("blocked").count == 2, "a cancelled chooser never starts copying")
    host.endSheet(remaining)
    for number in [4, 5] {
        try bytes.write(to: destination)
        let changing = open()
        select(.OK)
        let id = "opaque-open-\(number)"
        awaitUI("a changed source fails and releases its admission") {
            contains(changing.contentView!, id + " settled") && log.matching("release").contains { $0["id"] as? String == id }
        }
        outcome(id, "failed", "owner")
        expect(!log.matching("finishedImport").contains { $0["id"] as? String == id }, "a changed source never finishes the import")
        expect(imported.count <= bytes.count, "the import forwards no bytes beyond the original size")
        host.endSheet(changing)
    }
    try previous.write(to: destination)
    let id = "opaque-save-after-commit"
    let stream = MacFileStream(streams, id: id, directory: dir.path)
    let settle = DispatchSemaphore(value: 0)
    var lateOutcome: MacFileOutcome?
    let task = MacFileStreamTask(stream: stream, picker: NSSavePanel(), owner: host, worker: DispatchQueue(label: "test.file.commit"), title: "Export") { url in
        let result = try stream.write(to: url)
        log.record(["kind": "committed", "id": id])
        expect(settle.wait(timeout: .now() + 5) == .success, "the fixture clicks Cancel before settlement")
        return result
    } done: { outcome in
        stream.discard()
        lateOutcome = outcome
    }
    task.selected(.OK, destination)
    awaitUI("the rename succeeds while the copy sheet is still open") {
        host.attachedSheet != nil && log.matching("committed").contains { $0["id"] as? String == id }
    }
    button(in: host.attachedSheet!.contentView!)!.performClick(nil)
    settle.signal()
    awaitUI("the committed export reports its result") { lateOutcome != nil }
    expect(lateOutcome == .saved && !stream.isCancelled, "Cancel after commit reports the completed export")
    expect(try Data(contentsOf: destination) == bytes, "Cancel after commit leaves the replaced bytes in place")
    expect(!log.matching("cancel").contains { $0["id"] as? String == id } && log.matching("release").contains { $0["id"] as? String == id }, "the completed transfer is released without cancellation")
}
func checkMultiFileImports(in dir: URL) throws {
    if case .multiPick(let decoded) = try fileDefinition(#"{"id":"multi","multiPick":{"title":"Choose Files","extensions":[".txt"],"maxFiles":32,"maxBytes":4,"maxTotalBytes":128}}"#) {
        let suffixes = try decoded.suffixes()
        expect(decoded.maxFiles == 32 && decoded.maxBytes == 4 && decoded.maxTotalBytes == 128 && suffixes == [".txt"], "valid multiPick decodes and validates")
    } else { expect(false, "valid multiPick did not decode") }
    for invalid in [#"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":0,"maxBytes":4,"maxTotalBytes":8}}"#,
        #"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":33,"maxBytes":4,"maxTotalBytes":8}}"#, #"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":2,"maxBytes":0,"maxTotalBytes":8}}"#,
        #"{"id":"bad","multiPick":{"title":"Choose Files","maxFiles":2,"maxBytes":4,"maxTotalBytes":0}}"#, ] {
        if case .multiPick(let bad) = try fileDefinition(invalid) {
            checkFileError(.failed) { _ = try bad.suffixes() }
        } else { expect(false, "invalid bounds multiPick should decode before suffix check") }
    }
    if case .invalid = try fileDefinition(#"{"id":"bad","multiPick":{"title":"Choose","maxFiles":2,"maxBytes":4,"maxTotalBytes":8},"streamPick":{"title":"One","maxBytes":4}}"#) {} else {
        expect(false, "ambiguous multiPick + streamPick must be rejected")
    }
    let workDir = dir.appendingPathComponent("multi-\(UUID().uuidString)", isDirectory: true)
    try FileManager.default.createDirectory(at: workDir, withIntermediateDirectories: false)
    let second = workDir.appendingPathComponent("second.txt")
    let first = workDir.appendingPathComponent("first.txt")
    let fourA = workDir.appendingPathComponent("fourA.txt")
    let fourB = workDir.appendingPathComponent("fourB.txt")
    let empty = workDir.appendingPathComponent("empty.txt")
    let oversized = workDir.appendingPathComponent("oversized.txt")
    let wrongExt = workDir.appendingPathComponent("other.bin")
    let missing = workDir.appendingPathComponent("missing.txt")
    let subDir = workDir.appendingPathComponent("folder.txt")
    let symlink = workDir.appendingPathComponent("link.txt")
    let fifo = workDir.appendingPathComponent("pipe.txt")
    try Data("abc".utf8).write(to: second)
    try Data("wxyz".utf8).write(to: first)
    try Data("1234".utf8).write(to: fourA)
    try Data("5678".utf8).write(to: fourB)
    try Data().write(to: empty)
    try Data("12345".utf8).write(to: oversized)
    try Data("12".utf8).write(to: wrongExt)
    try FileManager.default.createDirectory(at: subDir, withIntermediateDirectories: false)
    try FileManager.default.createSymbolicLink(at: symlink, withDestinationURL: first)
    expect(mkfifo(fifo.path, 0o600) == 0, "create multi-import FIFO fixture")
    let log = FileWireLog()
    let stateLock = NSLock()
    var activeSnapshots: [String: [(name: String, data: Data)]] = [:]
    var currentFile: [String: (name: String, data: Data)] = [:]
    var completedBatches: [String: [(name: String, data: Data)]] = [:]
    var cancelledIDs: Set<String> = []
    var blockOnWriteID: String?
    var blockOnSettleID: String?
    let writeBlocked = DispatchSemaphore(value: 0)
    let releaseSettle = DispatchSemaphore(value: 0)
    let chunkSize = 32 << 10
    let streams = GofastrMacFileStreams(chunkSize: chunkSize, beginImport: { id, directory, name, mediaType in
            expect(!Thread.isMainThread && directory == workDir.path, "multi-import starts on a worker with app directory")
            expect(mediaType == "text/plain", "multi-import sends validated media type")
            stateLock.withLock { currentFile[id] = (name: name, data: Data()) }
            log.record(["kind": "beginImport", "id": id, "name": name])
        }, writeImport: { id, data in
            expect(!Thread.isMainThread && (1...chunkSize).contains(data.count), "multi-import chunks are bounded off main thread")
            let shouldBlock: Bool = stateLock.withLock {
                var entry = currentFile[id]!
                entry.data.append(data)
                currentFile[id] = entry
                return blockOnWriteID == id && (activeSnapshots[id]?.count ?? 0) == 1
            }
            if shouldBlock {
                log.record(["kind": "blocked", "id": id])
                expect(writeBlocked.wait(timeout: .now() + 5) == .success, "cancel unblocks multi-import worker")
            }
        }, finishImport: { id in
            stateLock.withLock {
                let entry = currentFile.removeValue(forKey: id)!
                activeSnapshots[id, default: []].append(entry)
            }
            log.record(["kind": "finishImport", "id": id])
        }, finishMultiImport: { id in
            stateLock.withLock {
                let batch = activeSnapshots[id] ?? []
                completedBatches[id] = batch
            }
            log.record(["kind": "finishMultiImport", "id": id])
        }, readExport: { _ in Data() }, check: { id in
            let stopped = stateLock.withLock { cancelledIDs.contains(id) }
            if stopped { throw CocoaError(.userCancelled) }
        }, cancel: { id in
            let shouldSignal = stateLock.withLock {
                _ = cancelledIDs.insert(id)
                return blockOnWriteID == id
            }
            log.record(["kind": "cancel", "id": id])
            if shouldSignal { writeBlocked.signal() }
        }, release: { id in
            stateLock.withLock {
                _ = cancelledIDs.insert(id)
                currentFile.removeValue(forKey: id)
                activeSnapshots.removeValue(forKey: id)
            }
            log.record(["kind": "release", "id": id])
        })
    let root = #"{"route":"/","title":"Multi Root","actions":[{"id":"sheet","label":"Open Sheet","primary":true}]}"#
    let sheet = #"{"route":"/edit","title":"Multi Owner","actions":[{"id":"import","label":"Import Files","primary":true}],"form":{"fields":[{"key":"body","label":"Body","kind":"multiline","value":"baseline"}]}}"#
    let draft = #"{"baseline":{"body":"baseline"},"values":{"body":"unsaved draft"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let multiPick = #"{"id":"multi-definition","multiPick":{"title":"Choose Files","extensions":[".txt"],"maxFiles":2,"maxBytes":4,"maxTotalBytes":7}}"#
    var sheetCounter = 0
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let operations = hello?["operations"] as? [String: [String]]
            expect(operations?["files/v1"] == ["stream", "drop", "bookmarks", "multi-import", "folder-import"], "hello advertises multi-import and folder-import alongside stream, drop, and bookmarks")
            return reply(#""connection":"multi-fixture""#)
        case "open":
            if input["route"] as? String == "/edit" {
                sheetCounter += 1
                return reply(#""instance":"sheet-\#(sheetCounter)","screen":"# + sheet + #","editor":"# + draft)
            }
            return reply(#""instance":"root","screen":"# + root)
        case "render-media":
            return reply(#""screen":"# + sheet)
        case "complete":
            let request = input["requestId"] as? String
            let actions = log.matching("action")
            if let action = actions.first(where: { $0["requestId"] as? String == request })?["action"] as? String {
                if action == "sheet" { return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/edit"}}"#) }
                let number = actions.filter { $0["action"] as? String == "import" }.count
                return reply(#""fileId":"opaque-multi-\#(number)","response":{"version":1,"files":"# + multiPick + "}")
            }
            let result = log.matching("file-result").first { $0["requestId"] as? String == request }!
            let id = result["fileId"] as! String
            return reply(#""editor":"# + draft + #","response":{"version":1,"announcement":"\#(id) settled"}"#)
        case "file-result":
            let id = input["fileId"] as? String ?? ""
            expect(!raw.contains(".txt") && !raw.contains(workDir.path), "file-result leaks no paths or filenames")
            let shouldBlockSettle = stateLock.withLock { blockOnSettleID == id }
            if shouldBlockSettle {
                log.record(["kind": "settling", "id": id])
                expect(releaseSettle.wait(timeout: .now() + 5) == .success, "fixture unblocked settling file-result")
                return reply(#""error":{"code":"expired","message":"The window closed before the file import finished."}"#)
            }
            return reply(#""response":{"version":1}"#)
        default: return #"{"version":1}"#
        }
    }, fileStreams: streams)
    var answer: MacFilePanel.MultiSelection?
    var chooser: NSSavePanel?
    var owner: NSWindow?
    let panel = MacFilePanel(presentMultiple: { panel, window, callback in
        chooser = panel
        owner = window
        answer = callback
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: panel)
    renderer.start(directory: workDir.path, title: "Multi Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        writeBlocked.signal()
        releaseSettle.signal()
        if let attached = host.attachedSheet { host.endSheet(attached) }
        host.orderOut(nil)
        renderer.stop()
    }
    func findTextView(in view: NSView) -> NSTextView? {
        if let text = view as? NSTextView, text.isEditable { return text }
        return view.subviews.lazy.compactMap { findTextView(in: $0) }.first
    }
    func contains(_ view: NSView, _ text: String) -> Bool {
        if let label = view as? NSTextField, label.stringValue == text { return true }
        return view.subviews.contains { contains($0, text) }
    }
    func cancelButton(in view: NSView) -> NSButton? {
        if let button = view as? NSButton, button.title == "Cancel" { return button }
        return view.subviews.lazy.compactMap { cancelButton(in: $0) }.first
    }
    func openSheet() -> (NSWindow, NSTextView) {
        let item = host.toolbar!.items.first { $0.label == "Open Sheet" }!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "open Multi Owner sheet")
        awaitUI("Multi Owner sheet opened") { host.attachedSheet?.title == "Multi Owner" }
        let sheetWindow = host.attachedSheet!
        let body = findTextView(in: sheetWindow.contentView!)!
        expect(body.string == "unsaved draft", "sheet restored unsaved draft")
        expect(sheetWindow.makeFirstResponder(body), "focus multiline body editor")
        body.setSelectedRange(NSRange(location: 2, length: 5))
        return (sheetWindow, body)
    }
    var importSeq = 0
    var expectedMediaRefreshes = 0
    func triggerImport(on sheetWindow: NSWindow) -> String {
        importSeq += 1
        answer = nil
        chooser = nil
        owner = nil
        (sheetWindow.contentViewController as! MacSheetController).onAction?("import")
        awaitUI("multi-file Open panel admitted (\(importSeq))") { answer != nil }
        let picker = chooser as! NSOpenPanel
        expect(owner === sheetWindow && picker.title == "Choose Files" && picker.canChooseFiles && !picker.canChooseDirectories &&
            picker.allowsMultipleSelection && !picker.resolvesAliases && picker.allowedContentTypes.count == 1, "Open panel configured for multi-file .txt selection on owning sheet")
        sheetWindow.makeFirstResponder(sheetWindow)
        return "opaque-multi-\(importSeq)"
    }
    func awaitSettled(on sheetWindow: NSWindow, id: String, reloads: Bool = false, _ message: String) {
        if reloads { expectedMediaRefreshes += 1 }
        let targetMedia = expectedMediaRefreshes
        awaitUI(message) { contains(sheetWindow.contentView!, id + " settled") && sheetWindow.attachedSheet == nil && log.matching("render-media").count >= targetMedia }
    }
    func assertDraftAndFocus(on sheetWindow: NSWindow, body: NSTextView, _ context: String) {
        expect(host.attachedSheet === sheetWindow, "sheet stayed open: " + context)
        expect(body.string == "unsaved draft", "unsaved draft text kept: " + context)
        expect(sheetWindow.firstResponder === body, "focus restored to body editor: " + context)
        expect(body.selectedRange() == NSRange(location: 2, length: 5), "selection range kept: " + context)
    }
    func assertResult(_ id: String, status: String) {
        let results = log.matching("file-result").filter { $0["fileId"] as? String == id }
        expect(results.count == 1 && results[0]["fileResult"] as? [String: String] == ["status": status], "exact status \(status) for \(id)")
        expect(results[0]["values"] as? [String: String] == ["body": "unsaved draft"], "draft values submitted for " + id)
    }
    awaitUI("root toolbar ready") { host.toolbar?.items.contains { $0.label == "Open Sheet" } == true }
    let (sheetWindow, body) = openSheet()
    let cancelOpenID = triggerImport(on: sheetWindow)
    answer?(.cancel, [])
    awaitSettled(on: sheetWindow, id: cancelOpenID, "dismissed Open settled")
    assertResult(cancelOpenID, status: "cancelled")
    expect(!log.matching("beginImport").contains { $0["id"] as? String == cancelOpenID }, "dismissed Open starts no copy")
    expect(log.matching("release").contains { $0["id"] as? String == cancelOpenID }, "dismissed Open releases transfer")
    assertDraftAndFocus(on: sheetWindow, body: body, "dismissed Open")
    let overCountID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, first, empty])
    awaitSettled(on: sheetWindow, id: overCountID, "over-count selection settled")
    assertResult(overCountID, status: "failed")
    expect(!log.matching("beginImport").contains { $0["id"] as? String == overCountID }, "over-count selection starts no copy")
    expect(log.matching("release").contains { $0["id"] as? String == overCountID }, "over-count selection releases transfer")
    assertDraftAndFocus(on: sheetWindow, body: body, "over-count")
    let emptySelID = triggerImport(on: sheetWindow)
    answer?(.OK, [])
    awaitSettled(on: sheetWindow, id: emptySelID, "empty selection settled")
    assertResult(emptySelID, status: "failed")
    expect(!log.matching("beginImport").contains { $0["id"] as? String == emptySelID }, "empty selection starts no copy")
    assertDraftAndFocus(on: sheetWindow, body: body, "empty selection")
    let missingID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, missing])
    awaitSettled(on: sheetWindow, id: missingID, "missing later file settled")
    assertResult(missingID, status: "failed")
    expect(log.matching("finishImport").contains { $0["id"] as? String == missingID }, "first file copied before missing second")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == missingID }, "missing second file never finishes multi-import")
    expect(log.matching("release").contains { $0["id"] as? String == missingID }, "missing second file releases earlier snapshot")
    expect(stateLock.withLock { activeSnapshots[missingID] == nil }, "earlier snapshot cleaned up")
    assertDraftAndFocus(on: sheetWindow, body: body, "missing later file")
    let perFileID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, oversized])
    awaitSettled(on: sheetWindow, id: perFileID, "oversized per-file settled")
    assertResult(perFileID, status: "failed")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == perFileID }, "oversized per-file never finishes")
    expect(log.matching("release").contains { $0["id"] as? String == perFileID }, "oversized per-file releases")
    let totalID = triggerImport(on: sheetWindow)
    answer?(.OK, [fourA, fourB])
    awaitSettled(on: sheetWindow, id: totalID, "oversized combined total settled")
    assertResult(totalID, status: "failed")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == totalID }, "combined overflow never finishes")
    expect(log.matching("release").contains { $0["id"] as? String == totalID }, "combined overflow releases")
    for (label, badURL) in [("directory", subDir), ("symlink", symlink), ("fifo", fifo), ("wrong extension", wrongExt)] {
        let badID = triggerImport(on: sheetWindow)
        answer?(.OK, [second, badURL])
        awaitSettled(on: sheetWindow, id: badID, "\(label) settled")
        assertResult(badID, status: "unsupported")
        expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == badID }, label + " never finishes")
        expect(log.matching("release").contains { $0["id"] as? String == badID }, label + " releases earlier snapshots")
    }
    let okID = triggerImport(on: sheetWindow)
    answer?(.OK, [second, first])
    awaitSettled(on: sheetWindow, id: okID, reloads: true, "ordered multi-import settled")
    assertResult(okID, status: "completed")
    expect(log.matching("finishMultiImport").contains { $0["id"] as? String == okID }, "completed multi-import calls finishMultiImport")
    let batch = stateLock.withLock { completedBatches[okID] }
    expect(batch?.map(\.name) == ["second.txt", "first.txt"] && batch?.map(\.data) == [Data("abc".utf8), Data("wxyz".utf8)], "snapshots preserve exact picker order and bytes")
    assertDraftAndFocus(on: sheetWindow, body: body, "completed multi-import")
    let emptyFitID = triggerImport(on: sheetWindow)
    answer?(.OK, [fourA, empty])
    awaitSettled(on: sheetWindow, id: emptyFitID, reloads: true, "empty file batch settled")
    assertResult(emptyFitID, status: "completed")
    let emptyBatch = stateLock.withLock { completedBatches[emptyFitID] }
    expect(emptyBatch?.map(\.name) == ["fourA.txt", "empty.txt"] && emptyBatch?.map(\.data) == [Data("1234".utf8), Data()], "empty file in batch copies cleanly")
    assertDraftAndFocus(on: sheetWindow, body: body, "empty file batch")
    let cancelCopyID = triggerImport(on: sheetWindow)
    stateLock.withLock { blockOnWriteID = cancelCopyID }
    answer?(.OK, [second, first])
    awaitUI("copy sheet shown while file 2 waits") {
        sheetWindow.attachedSheet?.title == "Importing Files…" && log.matching("blocked").contains { $0["id"] as? String == cancelCopyID }
    }
    cancelButton(in: sheetWindow.attachedSheet!.contentView!)!.performClick(nil)
    awaitSettled(on: sheetWindow, id: cancelCopyID, "cancelled copy settled")
    stateLock.withLock { blockOnWriteID = nil }
    assertResult(cancelCopyID, status: "cancelled")
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == cancelCopyID }, "cancelled copy never calls finishMultiImport")
    expect(log.matching("cancel").contains { $0["id"] as? String == cancelCopyID } && log.matching("release").contains { $0["id"] as? String == cancelCopyID }, "cancelled copy cancels and releases")
    assertDraftAndFocus(on: sheetWindow, body: body, "cancelled copy")
    func closed(_ instance: String) -> Bool {
        log.matching("close").contains { $0["instance"] as? String == instance }
    }
    host.endSheet(sheetWindow)
    awaitUI("first sheet closed") { host.attachedSheet == nil && closed("sheet-1") }
    let (lostOpenSheet, _) = openSheet()
    let lostOpenID = triggerImport(on: lostOpenSheet)
    host.endSheet(lostOpenSheet)
    awaitUI("owner loss during Open releases immediately") {
        log.matching("release").contains { $0["id"] as? String == lostOpenID } && log.matching("file-result").contains { $0["fileId"] as? String == lostOpenID } && closed("sheet-2")
    }
    expect(!log.matching("beginImport").contains { $0["id"] as? String == lostOpenID }, "owner loss during Open starts no copy")
    assertResult(lostOpenID, status: "cancelled")
    awaitUI("lostOpenSheet retired") { host.attachedSheet == nil }
    let (lostCopySheet, _) = openSheet()
    let lostCopyID = triggerImport(on: lostCopySheet)
    stateLock.withLock { blockOnWriteID = lostCopyID }
    answer?(.OK, [second, first])
    awaitUI("copy sheet active on lostCopySheet") {
        lostCopySheet.attachedSheet != nil && log.matching("blocked").contains { $0["id"] as? String == lostCopyID }
    }
    host.endSheet(lostCopySheet)
    awaitUI("owner loss during copy cancels and releases") {
        log.matching("release").contains { $0["id"] as? String == lostCopyID } && log.matching("file-result").contains { $0["fileId"] as? String == lostCopyID } && closed("sheet-3")
    }
    stateLock.withLock { blockOnWriteID = nil }
    expect(!log.matching("finishMultiImport").contains { $0["id"] as? String == lostCopyID }, "owner loss during copy never finishes")
    assertResult(lostCopyID, status: "cancelled")
    awaitUI("lostCopySheet retired") { host.attachedSheet == nil }
    let (lostSettleSheet, _) = openSheet()
    let lostSettleID = triggerImport(on: lostSettleSheet)
    stateLock.withLock { blockOnSettleID = lostSettleID }
    answer?(.OK, [second, first])
    awaitUI("completed multi-import reached file-result and is awaiting settlement") {
        log.matching("finishMultiImport").contains { $0["id"] as? String == lostSettleID } && log.matching("settling").contains { $0["id"] as? String == lostSettleID }
    }
    expect(!log.matching("release").contains { $0["id"] as? String == lostSettleID }, "transfer stays active until settlement or owner loss")
    host.endSheet(lostSettleSheet)
    awaitUI("owner loss after copy immediately revokes transfer before file-result returns") {
        log.matching("release").contains { $0["id"] as? String == lostSettleID }
    }
    releaseSettle.signal()
    awaitUI("lostSettleSheet retired after expired settlement") { host.attachedSheet == nil && closed("sheet-4") }
    stateLock.withLock { blockOnSettleID = nil }
}
`

const dropChecks = `
final class FakeDraggingInfo: NSObject, NSDraggingInfo {
    var draggingDestinationWindow: NSWindow?
    var draggingSourceOperationMask: NSDragOperation
    var draggingLocation: NSPoint = .zero
    var draggedImageLocation: NSPoint = .zero
    var draggedImage: NSImage? = nil
    var draggingPasteboard: NSPasteboard
    var draggingSource: Any? = nil
    var draggingSequenceNumber: Int = 1
    var draggingFormation: NSDraggingFormation = .default
    var animatesToDestination: Bool = false
    var numberOfValidItemsForDrop: Int = 1
    var springLoadingHighlight: NSSpringLoadingHighlight = .none
    init(pasteboard: NSPasteboard, window: NSWindow? = nil, mask: NSDragOperation = .copy) {
        self.draggingPasteboard = pasteboard
        self.draggingDestinationWindow = window
        self.draggingSourceOperationMask = mask
        super.init()
    }
    func slideDraggedImage(to screenPoint: NSPoint) {}
    func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions, for view: NSView?, classes classArray: [AnyClass], searchOptions: [NSPasteboard.ReadingOptionKey: Any],
                                using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {}
    func resetSpringLoading() {}
}
func dropPasteboard(items: [(NSPasteboard.PasteboardType, String)]) -> NSPasteboard {
    let pb = NSPasteboard.withUniqueName()
    let pbItems = items.map { pair -> NSPasteboardItem in
        let item = NSPasteboardItem()
        item.setString(pair.1, forType: pair.0)
        return item
    }
    pb.writeObjects(pbItems)
    return pb
}
func dropPasteboard(urls: [URL]) -> NSPasteboard {
    dropPasteboard(items: urls.map { (.fileURL, $0.absoluteString) })
}
func checkFileDropPolicy(in dir: URL) throws {
    let valid = dir.appendingPathComponent("Sample.txt")
    try Data("hello drop".utf8).write(to: valid)
    let subdir = dir.appendingPathComponent("Folder", isDirectory: true)
    try FileManager.default.createDirectory(at: subdir, withIntermediateDirectories: true)
    let link = dir.appendingPathComponent("Symlink.txt")
    try FileManager.default.createSymbolicLink(at: link, withDestinationURL: valid)
    let alias = dir.appendingPathComponent("Alias.txt")
    let bookmark = try valid.bookmarkData(options: .suitableForBookmarkFile, includingResourceValuesForKeys: nil, relativeTo: nil)
    try URL.writeBookmarkData(bookmark, to: alias)
    let pipe = dir.appendingPathComponent("DropPipe.txt")
    expect(mkfifo(pipe.path, 0o600) == 0, "create FIFO for drop check")
    let other = dir.appendingPathComponent("Other.bin")
    try Data("binary".utf8).write(to: other)
    let singlePB = dropPasteboard(urls: [valid])
    defer { singlePB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: singlePB)?.path == valid.path, "single regular file URL accepted")
    expect((try? MacFileDrop.validatedURL(valid, suffixes: [".txt"], maxBytes: 64)) == valid, "matching extension and size accepted")
    expect((try? MacFileDrop.validatedURL(valid, suffixes: [".md"], maxBytes: 64)) == nil, "disallowed extension rejected")
    expect((try? MacFileDrop.validatedURL(valid, suffixes: [".txt"], maxBytes: 4)) == nil, "oversized file rejected")
    if let refURL = (valid as NSURL).fileReferenceURL() {
        let refPB = dropPasteboard(items: [(.fileURL, refURL.absoluteString)])
        defer { refPB.releaseGlobally() }
        let source = MacFileDrop.singleFileURL(from: refPB)!
        expect(source.absoluteString == refURL.absoluteString, "hover keeps the Finder file reference unresolved")
        let resolved = try MacFileDrop.validatedURL(source, suffixes: [], maxBytes: 64)
        expect(resolved.resolvingSymlinksInPath() == valid.resolvingSymlinksInPath(), "file reference resolves during validation")
    }
    let multiPB = dropPasteboard(urls: [valid, other])
    defer { multiPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: multiPB) == nil, "multi-file drop rejected")
    let mixedPB = dropPasteboard(items: [(.fileURL, valid.absoluteString), (.string, "extra")])
    defer { mixedPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: mixedPB) == nil, "mixed file + text drag rejected")
    let webPB = dropPasteboard(items: [(.fileURL, "https://example.com/file.txt")])
    defer { webPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: webPB) == nil, "non-file URL rejected")
    let remoteFilePB = dropPasteboard(items: [(.fileURL, "file://remotehost/share/file.txt")])
    defer { remoteFilePB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: remoteFilePB) == nil, "non-local file URL host rejected")
    let emptyPB = NSPasteboard.withUniqueName()
    defer { emptyPB.releaseGlobally() }
    expect(MacFileDrop.singleFileURL(from: emptyPB) == nil, "empty pasteboard rejected")
    for (label, rejected) in [("directory", subdir), ("symlink", link), ("Finder alias", alias), ("FIFO", pipe)] {
        let pb = dropPasteboard(urls: [rejected])
        defer { pb.releaseGlobally() }
        let source = MacFileDrop.singleFileURL(from: pb)!
        expect((try? MacFileDrop.validatedURL(source, suffixes: [], maxBytes: 64)) == nil, label + " rejected by drop validation")
    }
    let validScreen = try decodeReply(#"{"version":1,"instance":"d1","screen":{"route":"/drop","title":"Drop","text":"Drop here","fileDropAction":"import","actions":[{"id":"import","label":"Import File"}]}}"#).screen!
    let validSession = MacSession(instance: "d1", screen: validScreen, editor: nil)
    let target = macFileDropTarget(for: validSession, in: .content)
    expect(target?.actionID == "import" && target?.actionLabel == "Import File" && target?.route == "/drop", "valid FileDropAction decoded")
    let commitScreen = try decodeReply(#"{"version":1,"instance":"d2","screen":{"route":"/drop","title":"Drop","text":"Drop here","fileDropAction":"import","actions":[{"id":"import","label":"Import File","commit":true}]}}"#).screen!
    expect(macFileDropTarget(for: MacSession(instance: "d2", screen: commitScreen, editor: nil), in: .content) == nil, "commit action rejected as drop target")
    let missingActionScreen = try decodeReply(#"{"version":1,"instance":"d3","screen":{"route":"/drop","title":"Drop","text":"Drop here","fileDropAction":"missing","actions":[{"id":"other","label":"Other"}]}}"#).screen!
    expect(macFileDropTarget(for: MacSession(instance: "d3", screen: missingActionScreen, editor: nil), in: .content) == nil, "undeclared drop action rejected")
}
func checkFileDropWiring(in dir: URL) throws {
    let log = FileWireLog()
    let validFile = dir.appendingPathComponent("DropPayload.txt")
    let payloadBytes = Data((0..<((48 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0 &* 7 &+ 3) })
    try payloadBytes.write(to: validFile)
    let badExtFile = dir.appendingPathComponent("Disallowed.bin")
    try Data("nope".utf8).write(to: badExtFile)
    let hugeFile = dir.appendingPathComponent("Oversized.txt")
    try Data(repeating: 0x41, count: 100 << 10).write(to: hugeFile)
    let chunkSize = 32 << 10
    let interrupted = DispatchSemaphore(value: 0)
    var importedByID: [String: Data] = [:]
    var beginCount = 0
    var blockImportID: String?
    let streamLock = NSLock()
    let streams = GofastrMacFileStreams(chunkSize: chunkSize, beginImport: { id, directory, name, mediaType in
            expect(!Thread.isMainThread, "drop import runs off main thread")
            expect(directory == dir.path && name == "DropPayload.txt" && mediaType == "text/plain", "drop import metadata")
            streamLock.withLock {
                beginCount += 1
                importedByID[id] = Data()
            }
        }, writeImport: { id, data in
            expect(!Thread.isMainThread && (1...chunkSize).contains(data.count), "drop import chunk bounded")
            let shouldBlock: Bool = streamLock.withLock {
                importedByID[id, default: Data()].append(data)
                return blockImportID == id
            }
            if shouldBlock {
                log.record(["kind": "drop-blocked", "id": id])
                expect(interrupted.wait(timeout: .now() + 5) == .success, "cancelled drop unblocks worker")
            }
        }, finishImport: { id in
            log.record(["kind": "drop-finished", "id": id])
        }, readExport: { _ in Data() }, check: { _ in }, cancel: { id in
            log.record(["kind": "drop-cancel", "id": id])
            interrupted.signal()
        }, release: { id in log.record(["kind": "drop-release", "id": id]) })
    let rootScreen = #"{"route":"/","title":"Drop Root","fileDropAction":"import","actions":[{"id":"import","label":"Import","primary":true},{"id":"sheet","label":"Open Sheet","icon":"file"},{"id":"detail","label":"Show Detail","icon":"info"}],"form":{"fields":[{"key":"body","label":"Body","kind":"text","value":""}]}}"#
    let detailScreen = #"{"route":"/detail","title":"Detail Without Drop","text":"No drop here.","actions":[{"id":"ok","label":"OK"}]}"#
    let sheetScreen = #"{"route":"/sheet","title":"Drop Sheet","fileDropAction":"sheet-import","actions":[{"id":"sheet-import","label":"Import Sheet","primary":true}],"text":"Drop on sheet."}"#
    let draft = #"{"baseline":{"body":""},"values":{"body":"keep draft"},"dirty":true,"pending":false,"unknown":false,"restored":true,"draftStored":true,"canLeave":false}"#
    let streamPick = #"{"id":"drop-pick","streamPick":{"title":"Import Text","extensions":[".txt"],"maxBytes":65536}}"#
    var delayComplete = false
    let releaseComplete = DispatchSemaphore(value: 0)
    var dropCounter = 0
    let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        log.record(input)
        switch input["kind"] as? String {
        case "hello":
            let hello = input["hello"] as? [String: Any]
            let ops = hello?["operations"] as? [String: [String]]
            expect(ops?["files/v1"] == ["stream", "drop", "bookmarks"], "AppKit advertises stream, drop, and bookmarks")
            return reply(#""connection":"drop-fixture","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available"},"operations":{"files/v1":["stream","drop"]}}"#)
        case "open":
            switch input["route"] as? String {
            case "/sheet": return reply(#""instance":"sheet-1","screen":"# + sheetScreen)
            case "/detail": return reply(#""instance":"detail-1","screen":"# + detailScreen)
            default: return reply(#""instance":"root-1","screen":"# + rootScreen + #","editor":"# + draft)
            }
        case "action":
            return reply(#""response":{"version":1}"#)
        case "complete":
            let request = input["requestId"] as? String
            if let actionCmd = log.matching("action").first(where: { $0["requestId"] as? String == request }) {
                let action = actionCmd["action"] as? String ?? ""
                if action == "sheet" { return reply(#""response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}"#) }
                if action == "detail" { return reply(#""response":{"version":1,"navigation":{"kind":"push","route":"/detail"}}"#) }
                expect(actionCmd["fileDrop"] as? Bool == true, "drop sets fileDrop flag on action command")
                if delayComplete {
                    delayComplete = false
                    log.record(["kind": "complete-waiting"])
                    expect(releaseComplete.wait(timeout: .now() + 5) == .success, "complete resumed")
                }
                dropCounter += 1
                return reply(#""fileId":"drop-\#(dropCounter)","response":{"version":1,"files":"# + streamPick + "}")
            }
            let fileRes = log.matching("file-result").first { $0["requestId"] as? String == request }!
            let id = fileRes["fileId"] as! String
            let status = (fileRes["fileResult"] as? [String: String])?["status"] ?? ""
            return reply(#""editor":"# + draft + #","response":{"version":1,"announcement":"\#(id):\#(status)"}"#)
        case "file-result":
            return reply(#""response":{"version":1}"#)
        default:
            return #"{"version":1}"#
        }
    }, fileStreams: streams)
    let validationStarted = DispatchGroup()
    validationStarted.enter()
    let resumeValidation = DispatchSemaphore(value: 0)
    var stallFirstLookup = true
    let filePanel = MacFilePanel(validateDrop: { url, suffixes, limit in
        expect(!Thread.isMainThread, "file metadata is checked on the worker")
        if stallFirstLookup {
            stallFirstLookup = false
            validationStarted.leave()
            expect(resumeValidation.wait(timeout: .now() + 5) == .success, "UI releases the stalled lookup")
        }
        return try MacFileDrop.validatedURL(url, suffixes: suffixes, maxBytes: limit)
    })
    let renderer = GofastrMacRenderer(backend: backend, filePanel: filePanel)
    renderer.start(directory: dir.path, title: "Drop Fixture")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer {
        if let s = host.attachedSheet { host.endSheet(s) }
        host.orderOut(nil)
        renderer.stop()
    }
    let split = host.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController
    let detailPane = split.splitViewItems[2].viewController as! MacPaneController
    func click(_ label: String) {
        let item = host.toolbar!.items.first { $0.label == label }!
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "dispatch " + label)
    }
    func cancelButton(in view: NSView) -> NSButton? {
        if let button = view as? NSButton, button.title == "Cancel" { return button }
        return view.subviews.lazy.compactMap { cancelButton(in: $0) }.first
    }
    awaitUI("root drop pane is registered") { contentPane.dropView.isDropRegistered }
    let validPB = dropPasteboard(urls: [validFile])
    defer { validPB.releaseGlobally() }
    let validDrag = FakeDraggingInfo(pasteboard: validPB, window: host)
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "valid drag enters with copy")
    expect(contentPane.dropView.isDropHighlighted, "highlight shown on draggingEntered")
    expect(contentPane.dropView.draggingUpdated(validDrag) == .copy, "valid drag updates with copy")
    contentPane.dropView.draggingExited(validDrag)
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on draggingExited")
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "highlight re-enters")
    contentPane.dropView.draggingEnded(validDrag)
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on draggingEnded")
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "highlight enters before screen change")
    contentPane.placeholder("Transitioning")
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on screen change")
    let restoredRoot = try decodeReply(#"{"version":1,"instance":"root-1","screen":"# + rootScreen + "}").screen!
    contentPane.show(MacSession(instance: "root-1", screen: restoredRoot, editor: nil))
    for (label, pb) in [("multi-file", dropPasteboard(urls: [validFile, badExtFile])), ("non-file URL", dropPasteboard(items: [(.fileURL, "https://example.com/a.txt")])), ] {
        defer { pb.releaseGlobally() }
        let info = FakeDraggingInfo(pasteboard: pb, window: host)
        expect(contentPane.dropView.draggingEntered(info) == [], label + " refused in draggingEntered")
        expect(!contentPane.dropView.isDropHighlighted, label + " does not highlight")
        expect(!contentPane.dropView.performDragOperation(info), label + " refused in performDragOperation")
    }
    expect(log.matching("action").isEmpty, "rejected drags dispatch no Go actions")
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "valid drag ready to drop")
    expect(contentPane.dropView.performDragOperation(validDrag), "valid drop accepted")
    expect(!contentPane.dropView.isDropHighlighted, "highlight cleared on performDragOperation")
    awaitUI("file metadata lookup is stalled") { validationStarted.wait(timeout: .now()) == .success }
    var uiUpdated = false
    DispatchQueue.main.async { uiUpdated = true }
    awaitUI("AppKit remains responsive while the file lookup is stalled") { uiUpdated }
    expect(host.attachedSheet != nil && !contentPane.dropView.isDropRegistered, "stalled lookup has a cancellable sheet")
    expect(streamLock.withLock { beginCount == 0 }, "metadata is checked before opening the transfer")
    resumeValidation.signal()
    awaitUI("drop-1 completed and settled") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-1" } && host.attachedSheet == nil && contentPane.dropView.isDropRegistered
    }
    let res1 = log.matching("file-result").first { $0["fileId"] as? String == "drop-1" }!
    expect((res1["fileResult"] as? [String: String]) == ["status": "completed"], "drop-1 settled completed")
    expect(res1["values"] as? [String: String] == ["body": "keep draft"], "drop-1 preserved draft values")
    expect(streamLock.withLock { importedByID["drop-1"] == payloadBytes }, "drop-1 streamed exact bytes")
    expect(log.matching("drop-finished").contains { $0["id"] as? String == "drop-1" }, "drop-1 finished import")
    expect(log.matching("drop-release").contains { $0["id"] as? String == "drop-1" }, "drop-1 released")
    let beginsAfterValid = streamLock.withLock { beginCount }
    let badExtPB = dropPasteboard(urls: [badExtFile])
    defer { badExtPB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(FakeDraggingInfo(pasteboard: badExtPB, window: host)), "disallowed extension admitted for stream check")
    awaitUI("drop-2 rejected before stream") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-2" } && contentPane.dropView.isDropRegistered
    }
    let res2 = log.matching("file-result").first { $0["fileId"] as? String == "drop-2" }!
    expect((res2["fileResult"] as? [String: String]) == ["status": "unsupported"], "disallowed extension settles unsupported")
    let hugePB = dropPasteboard(urls: [hugeFile])
    defer { hugePB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(FakeDraggingInfo(pasteboard: hugePB, window: host)), "oversized file admitted for stream check")
    awaitUI("drop-3 rejected before stream") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-3" } && contentPane.dropView.isDropRegistered
    }
    let res3 = log.matching("file-result").first { $0["fileId"] as? String == "drop-3" }!
    expect((res3["fileResult"] as? [String: String]) == ["status": "failed"], "oversized file settles failed")
    expect(streamLock.withLock { beginCount == beginsAfterValid }, "disallowed/oversized files never call beginImport")
    let alertSheet = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 200, height: 100), styleMask: [.titled], backing: .buffered, defer: false)
    host.beginSheet(alertSheet)
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "alert sheet blocks draggingEntered")
    expect(!contentPane.dropView.performDragOperation(validDrag), "alert sheet blocks performDragOperation")
    host.endSheet(alertSheet)
    awaitUI("alert sheet ended") { host.attachedSheet == nil }
    streamLock.withLock { blockImportID = "drop-4" }
    expect(contentPane.dropView.performDragOperation(validDrag), "drop-4 starts")
    awaitUI("drop-4 blocked in progress sheet") {
        host.attachedSheet != nil && log.matching("drop-blocked").contains { $0["id"] as? String == "drop-4" }
    }
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "busy transfer blocks second drag")
    expect(!contentPane.dropView.performDragOperation(validDrag), "busy transfer blocks second drop")
    cancelButton(in: host.attachedSheet!.contentView!)!.performClick(nil)
    awaitUI("drop-4 cancelled cleanly") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-4" } && host.attachedSheet == nil && contentPane.dropView.isDropRegistered
    }
    let res4 = log.matching("file-result").filter { $0["fileId"] as? String == "drop-4" }
    expect(res4.count == 1 && (res4[0]["fileResult"] as? [String: String]) == ["status": "cancelled"], "drop-4 settled once as cancelled")
    expect(res4[0]["values"] as? [String: String] == ["body": "keep draft"], "cancelled drop preserves draft")
    expect(log.matching("drop-cancel").contains { $0["id"] as? String == "drop-4" }, "drop-4 called cancel")
    expect(log.matching("drop-release").contains { $0["id"] as? String == "drop-4" }, "drop-4 called release")
    streamLock.withLock { blockImportID = nil }
    let beginsBeforeMismatch = streamLock.withLock { beginCount }
    delayComplete = true
    expect(contentPane.dropView.performDragOperation(validDrag), "drop-5 starts")
    awaitUI("drop-5 waiting in complete") { !log.matching("complete-waiting").isEmpty }
    contentPane.onFieldChange?("body", "edited during drop")
    releaseComplete.signal()
    awaitUI("drop-5 cancelled on revision mismatch") {
        log.matching("file-result").contains { $0["fileId"] as? String == "drop-5" } && contentPane.dropView.isDropRegistered
    }
    let res5 = log.matching("file-result").first { $0["fileId"] as? String == "drop-5" }!
    expect((res5["fileResult"] as? [String: String]) == ["status": "cancelled"], "revision mismatch cancels drop")
    expect(res5["values"] as? [String: String] == ["body": "edited during drop"], "newer edit preserved on mismatch")
    expect(streamLock.withLock { beginCount == beginsBeforeMismatch }, "mismatched drop never opens stream")
    click("Open Sheet")
    awaitUI("drop sheet is open") { host.attachedSheet?.title == "Drop Sheet" }
    let sheetWin = host.attachedSheet!
    let sheetController = sheetWin.contentViewController as! MacSheetController
    expect(!contentPane.dropView.isDropRegistered, "main window unregistered while sheet is open")
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "sheet blocks main window drop")
    expect(sheetController.pane.dropView.isDropRegistered, "opted-in sheet pane is registered")
    let sheetDrag = FakeDraggingInfo(pasteboard: validPB, window: sheetWin)
    streamLock.withLock { blockImportID = "drop-6" }
    expect(sheetController.pane.dropView.draggingEntered(sheetDrag) == .copy, "sheet accepts valid drag")
    expect(sheetController.pane.dropView.performDragOperation(sheetDrag), "sheet starts drop-6")
    awaitUI("drop-6 blocked in sheet progress") {
        sheetWin.attachedSheet != nil && log.matching("drop-blocked").contains { $0["id"] as? String == "drop-6" }
    }
    host.endSheet(sheetWin)
    awaitUI("closing sheet cancels and releases drop-6") {
        log.matching("drop-release").contains { $0["id"] as? String == "drop-6" } && log.matching("file-result").contains { $0["fileId"] as? String == "drop-6" }
    }
    let res6 = log.matching("file-result").filter { $0["fileId"] as? String == "drop-6" }
    expect(res6.count == 1 && (res6[0]["fileResult"] as? [String: String]) == ["status": "cancelled"], "owner loss settles once as cancelled")
    streamLock.withLock { blockImportID = nil }
    awaitUI("root ready after sheet close") { host.attachedSheet == nil && contentPane.dropView.isDropRegistered }
    click("Show Detail")
    awaitUI("detail pane shown") { detailPane.screen?.route == "/detail" }
    expect(!contentPane.dropView.isDropRegistered && !detailPane.dropView.isDropRegistered, "detail without FileDropAction disables drop on both panes")
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "background content pane refuses drag while detail is open")
    expect(detailPane.dropView.draggingEntered(validDrag) == [], "detail pane without FileDropAction refuses drag")
    let closeLog = FileWireLog()
    let closeUnblock = DispatchSemaphore(value: 0)
    let closeStreams = GofastrMacFileStreams(chunkSize: chunkSize, beginImport: { id, _, _, _ in closeLog.record(["kind": "begin", "id": id]) }, writeImport: { id, _ in
            closeLog.record(["kind": "blocked", "id": id])
            expect(closeUnblock.wait(timeout: .now() + 5) == .success, "window close unblocks worker")
        }, finishImport: { id in closeLog.record(["kind": "finish", "id": id]) }, readExport: { _ in Data() }, check: { _ in },
        cancel: { id in closeLog.record(["kind": "cancel", "id": id]); closeUnblock.signal() }, release: { id in closeLog.record(["kind": "release", "id": id]) })
    let closeBackend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
        let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
        closeLog.record(input)
        switch input["kind"] as? String {
        case "hello": return #"{"version":1,"connection":"close-drop","contract":{"capabilities":{"files/v1":"available"},"operations":{"files/v1":["stream","drop"]}}}"#
        case "open": return #"{"version":1,"instance":"close-root","screen":"# + rootScreen + #","editor":"# + draft + "}"
        case "action": return #"{"version":1,"response":{"version":1}}"#
        case "complete":
            let request = input["requestId"] as? String
            if closeLog.matching("action").contains(where: { $0["requestId"] as? String == request }) { return #"{"version":1,"fileId":"drop-close-1","response":{"version":1,"files":"# + streamPick + "}}" }
            return #"{"version":1,"response":{"version":1}}"#
        case "file-result": return #"{"version":1,"response":{"version":1}}"#
        default: return #"{"version":1}"#
        }
    }, fileStreams: closeStreams)
    let closeRenderer = GofastrMacRenderer(backend: closeBackend)
    closeRenderer.start(directory: dir.path, title: "Close Drop")
    let closeHost = NSApp.windows.first { $0.delegate === closeRenderer }!
    defer { closeHost.orderOut(nil); closeRenderer.stop() }
    let closeSplit = closeHost.contentViewController as! NSSplitViewController
    let closePane = closeSplit.splitViewItems[1].viewController as! MacPaneController
    awaitUI("close-drop root ready") { closePane.dropView.isDropRegistered }
    let closeDrag = FakeDraggingInfo(pasteboard: validPB, window: closeHost)
    expect(closePane.dropView.performDragOperation(closeDrag), "close-drop starts")
    awaitUI("close-drop blocked in worker") {
        closeHost.attachedSheet != nil && closeLog.matching("blocked").contains { $0["id"] as? String == "drop-close-1" }
    }
    closeHost.delegate = nil
    NotificationCenter.default.post(name: NSWindow.willCloseNotification, object: closeHost)
    awaitUI("window close cancels, releases, and settles once") {
        closeLog.matching("cancel").contains { $0["id"] as? String == "drop-close-1" } && closeLog.matching("release").contains { $0["id"] as? String == "drop-close-1" } &&
            closeLog.matching("file-result").contains { $0["fileId"] as? String == "drop-close-1" }
    }
    let closeResults = closeLog.matching("file-result").filter { $0["fileId"] as? String == "drop-close-1" }
    expect(closeResults.count == 1 && (closeResults[0]["fileResult"] as? [String: String]) == ["status": "cancelled"], "window close settles drop once as cancelled")
    expect(closeResults[0]["values"] as? [String: String] == ["body": "keep draft"], "window close preserves draft values")
    expect(closeLog.matching("finish").isEmpty, "window close never finishes import")
}
func checkFileDropLegacyDowngrade(in dir: URL) throws {
    let validFile = dir.appendingPathComponent("LegacyCheck.txt")
    try Data("legacy".utf8).write(to: validFile)
    let streams = GofastrMacFileStreams(chunkSize: 32 << 10,
        beginImport: { _, _, _, _ in }, writeImport: { _, _ in }, finishImport: { _ in }, readExport: { _ in Data() }, check: { _ in }, cancel: { _ in }, release: { _ in })
    let rootScreen = #"{"route":"/","title":"Legacy","fileDropAction":"import","actions":[{"id":"import","label":"Import"}],"text":"Legacy host."}"#
    for mode in ["protocol-error", "invalid-command", "stream-only", "contract-omitted", "windows-first", "drop-first"] {
        let log = FileWireLog()
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input)
            switch input["kind"] as? String {
            case "hello":
                let ops = ((input["hello"] as? [String: Any])?["operations"] as? [String: [String]])?["files/v1"]
                let caps = (input["hello"] as? [String: Any])?["capabilities"] as? [String: String]
                let both = mode == "windows-first" || mode == "drop-first"
                if both, caps?["secondary-windows/v1"] != nil, mode == "windows-first" || ops == ["stream"] {
                    return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid capability \"secondary-windows/v1\""}}"#
                }
                if mode == "protocol-error" || both, ops?.contains("drop") == true { return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}"# }
                if mode == "invalid-command", ops?.contains("drop") == true { throw MacFailure(message: "nativeui: invalid command") }
                if mode == "stream-only" { return #"{"version":1,"connection":"legacy-conn","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available"},"operations":{"files/v1":["stream"]}}}"# }
                if mode == "contract-omitted" { expect(ops == ["stream", "drop", "bookmarks"], "legacy peer accepted the original hello") } else {
                    expect(ops == ["stream"], "downgraded hello advertises stream only for " + mode)
                }
                return #"{"version":1,"connection":"legacy-conn"}"#
            case "open":
                return #"{"version":1,"instance":"legacy-1","screen":"# + rootScreen + "}"
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        let renderer = GofastrMacRenderer(backend: backend)
        renderer.start(directory: dir.path, title: "Legacy " + mode)
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        let split = host.contentViewController as! NSSplitViewController
        let contentPane = split.splitViewItems[1].viewController as! MacPaneController
        awaitUI("legacy root opened for " + mode) { contentPane.screen?.route == "/" }
        let both = mode == "windows-first" || mode == "drop-first"
        let expectedHellos = both ? 4 : (["stream-only", "contract-omitted"].contains(mode) ? 1 : 3)
        if both { expect(!renderer.secondaryWindowsEnabled, "secondary downgrade survives file fallback") }
        expect(log.matching("hello").count == expectedHellos, "hello count for " + mode)
        let pb = dropPasteboard(urls: [validFile])
        defer { pb.releaseGlobally() }
        let drag = FakeDraggingInfo(pasteboard: pb, window: host)
        expect(!contentPane.dropView.isDropRegistered, "drop disabled after downgrade for " + mode)
        expect(contentPane.dropView.draggingEntered(drag) == [], "drag rejected after downgrade for " + mode)
        expect(!contentPane.dropView.performDragOperation(drag), "performDragOperation rejected after downgrade for " + mode)
    }
}
`

const runtimeDropDriver = swiftMacExpectAwait + `
final class RuntimeRPC {
    private let lock = NSLock()
    func call(_ request: [String: Any]) throws -> [String: Any] {
        return try lock.withLock {
            let encoded = try JSONSerialization.data(withJSONObject: request)
            var line = encoded
            line.append(0x0A)
            FileHandle.standardOutput.write(line)
            guard let responseLine = readLine(strippingNewline: true) else { throw MacFailure(message: "RPC pipe closed") }
            let obj = try JSONSerialization.jsonObject(with: Data(responseLine.utf8)) as! [String: Any]
            if obj["ok"] as? Bool == true { return obj }
            throw MacFailure(message: obj["error"] as? String ?? "RPC failed")
        }
    }
}
final class DriverDraggingInfo: NSObject, NSDraggingInfo {
    var draggingDestinationWindow: NSWindow?
    var draggingSourceOperationMask: NSDragOperation = .copy
    var draggingLocation: NSPoint = .zero
    var draggedImageLocation: NSPoint = .zero
    var draggedImage: NSImage? = nil
    var draggingPasteboard: NSPasteboard
    var draggingSource: Any? = nil
    var draggingSequenceNumber: Int = 1
    var draggingFormation: NSDraggingFormation = .default
    var animatesToDestination: Bool = false
    var numberOfValidItemsForDrop: Int = 1
    var springLoadingHighlight: NSSpringLoadingHighlight = .none
    init(pasteboard: NSPasteboard, window: NSWindow) {
        self.draggingPasteboard = pasteboard
        self.draggingDestinationWindow = window
        super.init()
    }
    func slideDraggedImage(to screenPoint: NSPoint) {}
    func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions, for view: NSView?, classes classArray: [AnyClass], searchOptions: [NSPasteboard.ReadingOptionKey: Any],
                                using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {}
    func resetSpringLoading() {}
}
func makePB(_ url: URL) -> NSPasteboard {
    let pb = NSPasteboard.withUniqueName()
    let item = NSPasteboardItem()
    item.setString(url.absoluteString, forType: .fileURL)
    pb.writeObjects([item])
    return pb
}
func containsText(_ view: NSView, _ text: String) -> Bool {
    if let field = view as? NSTextField, !field.isHidden, field.stringValue == text { return true }
    return view.subviews.contains { containsText($0, text) }
}
let args = CommandLine.arguments
expect(args.count == 6, "expected dataDir, validPath, badExtPath, oversizedPath, scenario")
let dataDir = args[1]
let validURL = URL(fileURLWithPath: args[2])
let badExtURL = URL(fileURLWithPath: args[3])
let oversizedURL = URL(fileURLWithPath: args[4])
let scenario = args[5]
let admissionReplied = DispatchSemaphore(value: 0)
let resumeAdmission = DispatchSemaphore(value: 0)
let copyBlocked = DispatchSemaphore(value: 0)
let resumeCopy = DispatchSemaphore(value: 0)
let rpc = RuntimeRPC()
func makeBackend(legacyRejectDrop: Bool) -> GofastrMacBackend {
    let streams = GofastrMacFileStreams(chunkSize: 32 << 10, beginImport: { id, dir, name, mediaType in
            _ = try rpc.call(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        }, writeImport: { id, data in
            _ = try rpc.call(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
            if scenario == "stop-copy" {
                copyBlocked.signal()
                expect(resumeCopy.wait(timeout: .now() + 5) == .success, "stop unblocks the copy")
            }
        }, finishImport: { id in
            _ = try rpc.call(["op": "finishImport", "id": id])
        }, readExport: { _ in Data() }, check: { id in
            _ = try rpc.call(["op": "check", "id": id])
        }, cancel: { id in
            _ = try? rpc.call(["op": "cancel", "id": id])
            if scenario == "stop-copy" { resumeCopy.signal() }
        }, release: { id in _ = try? rpc.call(["op": "release", "id": id]) })
    return GofastrMacBackend(start: { _ in }, stop: { _ = try rpc.call(["op": "stop"]) }, root: { "/" }, command: { payload in
            let res = try rpc.call(["op": "command", "payload": payload, "legacyRejectDrop": legacyRejectDrop])
            let reply = res["reply"] as! String
            if scenario == "stop-admission", try decodeReply(reply).fileId != nil {
                admissionReplied.signal()
                expect(resumeAdmission.wait(timeout: .now() + 5) == .success, "stop drains the admission reply")
            }
            return reply
        }, fileStreams: streams)
}
if scenario == "round-trip" {
    try checkRoundTrip()
    try checkLegacyRuntime()
} else { try checkAdmissionAndStop() }
_ = try rpc.call(["op": "done"])
func checkRoundTrip() throws {
    let renderer = GofastrMacRenderer(backend: makeBackend(legacyRejectDrop: false))
    renderer.start(directory: dataDir, title: "Runtime Drop")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController
    awaitUI("runtime root opened with drop enabled") { contentPane.dropView.isDropRegistered }
    contentPane.onFieldChange?("body", "draft survives drop")
    let validPB = makePB(validURL)
    defer { validPB.releaseGlobally() }
    let validDrag = DriverDraggingInfo(pasteboard: validPB, window: host)
    expect(contentPane.dropView.draggingEntered(validDrag) == .copy, "runtime accepts valid drag")
    expect(contentPane.dropView.performDragOperation(validDrag), "runtime starts valid drop")
    awaitUI("valid drop continuation announcement rendered") { containsText(host.contentView!, "Imported dropped.txt (81920 bytes)") && contentPane.dropView.isDropRegistered }
    let badExtPB = makePB(badExtURL)
    defer { badExtPB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(DriverDraggingInfo(pasteboard: badExtPB, window: host)), "badExt enters stream check")
    awaitUI("badExt settles unsupported") { containsText(host.contentView!, "File access is unavailable") && contentPane.dropView.isDropRegistered }
    let hugePB = makePB(oversizedURL)
    defer { hugePB.releaseGlobally() }
    expect(contentPane.dropView.performDragOperation(DriverDraggingInfo(pasteboard: hugePB, window: host)), "oversized enters stream check")
    awaitUI("oversized settles failed") { containsText(host.contentView!, "File access failed") && contentPane.dropView.isDropRegistered }
}
func checkLegacyRuntime() throws {
    let renderer = GofastrMacRenderer(backend: makeBackend(legacyRejectDrop: true))
    renderer.start(directory: dataDir, title: "Legacy Runtime Drop")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let contentPane = split.splitViewItems[1].viewController as! MacPaneController
    awaitUI("legacy runtime root opened") { contentPane.screen?.route == "/" }
    let validPB = makePB(validURL)
    defer { validPB.releaseGlobally() }
    let validDrag = DriverDraggingInfo(pasteboard: validPB, window: host)
    expect(!contentPane.dropView.isDropRegistered, "legacy downgrade disables drop registration")
    expect(contentPane.dropView.draggingEntered(validDrag) == [], "legacy downgrade rejects drag")
    expect(!contentPane.dropView.performDragOperation(validDrag), "legacy downgrade rejects drop")
}
func checkAdmissionAndStop() throws {
    let filePanel = MacFilePanel()
    let renderer = GofastrMacRenderer(backend: makeBackend(legacyRejectDrop: false), filePanel: filePanel)
    renderer.start(directory: dataDir, title: "Drop Admission")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    let split = host.contentViewController as! NSSplitViewController
    let pane = split.splitViewItems[1].viewController as! MacPaneController
    let view = pane.dropView
    awaitUI("root opened") { pane.screen?.route == "/" }
    let pb = makePB(validURL)
    defer { pb.releaseGlobally() }
    let drag = DriverDraggingInfo(pasteboard: pb, window: host)
    switch scenario {
    case "missing-contract":
        expect(!view.isDropRegistered, "hello without a contract leaves drops unregistered")
        expect(view.draggingEntered(drag) == [], "hello without a contract refuses hover")
        expect(!view.performDragOperation(drag), "hello without a contract refuses drop")
    case "hover":
        let unavailablePB = makePB(validURL.deletingLastPathComponent().appendingPathComponent("unavailable.txt"))
        defer { unavailablePB.releaseGlobally() }
        let unavailableDrag = DriverDraggingInfo(pasteboard: unavailablePB, window: host)
        expect(view.draggingEntered(unavailableDrag) == .copy, "hover admits a local file URL without checking its path")
        expect(view.draggingUpdated(unavailableDrag) == .copy, "drag update leaves path lookup to the worker")
        expect(view.prepareForDragOperation(unavailableDrag), "drag preparation leaves path lookup to the worker")
        expect(view.performDragOperation(unavailableDrag), "drop starts asynchronous path validation")
        awaitUI("unavailable path settles without opening a stream") { containsText(host.contentView!, "File access is unavailable") && view.isDropRegistered }
    case "modal":
        let modal = NSPanel(contentRect: NSRect(x: 0, y: 0, width: 200, height: 100), styleMask: [.titled], backing: .buffered, defer: false)
        let session = NSApp.beginModalSession(for: modal)
        expect(NSApp.modalWindow === modal && host.attachedSheet == nil, "standalone application-modal window is active")
        expect(view.draggingEntered(drag) == [], "application-modal window refuses hover")
        expect(!view.prepareForDragOperation(drag), "application-modal window refuses preparation")
        expect(!view.performDragOperation(drag), "application-modal window refuses final admission")
        NSApp.updateWindows()
        awaitUI("application-modal window unregisters the pane") { !view.isDropRegistered }
        NSApp.endModalSession(session)
        modal.orderOut(nil)
        host.makeKeyAndOrderFront(nil)
        NSApp.updateWindows()
        awaitUI("dismissing the modal restores registration") { view.isDropRegistered }
        renderer.stop()
        expect(!view.isDropRegistered, "stop unregisters an idle pane")
    case "stop-admission":
        expect(view.performDragOperation(drag), "admission starts")
        var replied = false
        awaitUI("Go issued a transfer ticket") {
            if !replied { replied = admissionReplied.wait(timeout: .now()) == .success }
            return replied
        }
        resumeAdmission.signal()
        renderer.stop()
        var drained = false
        DispatchQueue.main.async { drained = true }
        awaitUI("main queue drained the admission reply") { drained }
        expect(host.attachedSheet == nil, "late admission reply cannot open a copy sheet")
        expect(!view.isDropRegistered && !view.performDragOperation(drag), "stopped renderer refuses further drops")
    case "stop-copy":
        expect(view.performDragOperation(drag), "copy starts")
        var blocked = false
        awaitUI("a chunk was written to the Go ticket") {
            if !blocked { blocked = copyBlocked.wait(timeout: .now()) == .success }
            return blocked
        }
        expect(host.attachedSheet != nil, "copy sheet is attached before stop")
        let stopped = DispatchGroup()
        stopped.enter()
        DispatchQueue.global().async { renderer.stop(); stopped.leave() }
        awaitUI("off-main stop returns") { stopped.wait(timeout: .now()) == .success }
        awaitUI("off-main stop dismisses the copy sheet") { host.attachedSheet == nil }
        awaitUI("cancel unblocks the worker and clears the transfer") { !filePanel.isBusy }
        expect(!view.isDropRegistered && !view.performDragOperation(drag), "stopped renderer refuses further drops")
    default:
        expect(false, "unknown admission scenario")
    }
}
`

const bookmarkAdapterChecks = swiftMacExpectAwait + `
final class BookmarkWireLog {
    private let lock = NSLock()
    private var commands: [[String: Any]] = []
    private var rawCommands: [String] = []
    func record(_ command: [String: Any], raw: String = "") {
        lock.withLock {
            commands.append(command)
            if !raw.isEmpty { rawCommands.append(raw) }
        }
    }
    func matching(_ kind: String) -> [[String: Any]] {
        lock.withLock { commands.filter { $0["kind"] as? String == kind } }
    }
    func allRaw() -> [String] {
        lock.withLock { rawCommands }
    }
}
func makeMemoryStreams(chunkSize: Int = 32 << 10, onWrite: ((String, Data) -> Void)? = nil, onCancel: ((String) -> Void)? = nil, onRelease: ((String) -> Void)? = nil, includeMultiImport: Bool = false
) -> (GofastrMacFileStreams, () -> [String: (name: String, mediaType: String, data: Data)], () -> Set<String>) {
    let lock = NSLock()
    var staging: [String: (name: String, mediaType: String, data: Data)] = [:]
    var finished: [String: (name: String, mediaType: String, data: Data)] = [:]
    var cancelled: Set<String> = []
    let streams = GofastrMacFileStreams(chunkSize: chunkSize, beginImport: { id, _, name, mediaType in
            lock.withLock { staging[id] = (name, mediaType, Data()) }
        }, writeImport: { id, data in
            lock.withLock {
                var entry = staging[id]!
                entry.data.append(data)
                staging[id] = entry
            }
            onWrite?(id, data)
        }, finishImport: { id in
            lock.withLock { finished[id] = staging.removeValue(forKey: id) }
        }, finishMultiImport: includeMultiImport ? { _ in } : nil, readExport: { _ in Data() }, check: { id in
            if lock.withLock({ cancelled.contains(id) }) { throw CocoaError(.userCancelled) }
        }, cancel: { id in
            lock.withLock { _ = cancelled.insert(id) }
            onCancel?(id)
        }, release: { id in
            lock.withLock {
                _ = cancelled.insert(id)
                staging.removeValue(forKey: id)
            }
            onRelease?(id)
        })
    return (streams, { lock.withLock { finished } }, { lock.withLock { cancelled } })
}
func checkBookmarkStoreSemantics(in root: URL) throws {
    let docsDir = root.appendingPathComponent("docs", isDirectory: true)
    let storeDir = root.appendingPathComponent("private-store", isDirectory: true)
    try FileManager.default.createDirectory(at: docsDir, withIntermediateDirectories: true)
    let docURL = docsDir.appendingPathComponent("report.txt")
    let initialBytes = Data((0..<((48 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0 &* 13 &+ 5) })
    try initialBytes.write(to: docURL)
    let store = MacBookmarkStore(baseDirectory: storeDir)
    expect(store.canAddBookmark(), "fresh store can add bookmarks")
    let pick = MacFiles.PickBookmark(title: "Pin report", extensions: [".txt"], maxBytes: 1 << 20)
    let created = store.createBookmark(for: docURL, pick: pick)
    guard case .bookmarkPicked(let pickedInfo) = created.outcome, let createdGuard = created.rollback else {
        expect(false, "pick valid file succeeded")
        return
    }
    createdGuard.commit()
    expect(pickedInfo.id.hasPrefix("bm-") && pickedInfo.id.count == 35, "opaque bm-<32 hex> ID")
    expect(pickedInfo.name == "report.txt" && pickedInfo.mediaType == "text/plain" && pickedInfo.size == Int64(initialBytes.count) && pickedInfo.status == "active", "picked metadata matches file")
    var dirStat = stat()
    expect(lstat(storeDir.path, &dirStat) == 0 && (dirStat.st_mode & 0o777) == 0o700, "store dir mode is 0700")
    var fileStat = stat()
    expect(lstat(store.storeURL.path, &fileStat) == 0 && (fileStat.st_mode & 0o777) == 0o600, "store file mode is 0600")
    let rv = try store.storeURL.resourceValues(forKeys: [.isExcludedFromBackupKey])
    expect(rv.isExcludedFromBackup == true, "store file is excluded from backups")
    let leftoverTmps = try FileManager.default.contentsOfDirectory(atPath: storeDir.path).filter { $0.hasPrefix(".document-bookmarks-") }
    expect(leftoverTmps.isEmpty, "no temporary store files left behind")
    let reloaded = MacBookmarkStore(baseDirectory: storeDir)
    guard case .bookmarkListed(let listed1) = reloaded.listBookmarks(), listed1.count == 1, listed1[0] == pickedInfo else {
        expect(false, "reloaded store lists persisted bookmark as active")
        return
    }
    let (bridge, getFinished, _) = makeMemoryStreams()
    let reopenStream1 = MacFileStream(bridge, id: "reopen-1", directory: root.path)
    let reopen1 = reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: reopenStream1)
    guard case .bookmarkReopened(let reopenedInfo1) = reopen1 else {
        expect(false, "reopen after reload succeeded")
        return
    }
    expect(reopenedInfo1 == pickedInfo && getFinished()["reopen-1"]?.data == initialBytes, "reopen streamed exact multi-chunk bytes")
    let updatedBytes = Data("updated in-place content with different length!".utf8)
    let writeHandle = try FileHandle(forWritingTo: docURL)
    try writeHandle.truncate(atOffset: 0)
    try writeHandle.write(contentsOf: updatedBytes)
    try writeHandle.close()
    let reopenStream2 = MacFileStream(bridge, id: "reopen-2", directory: root.path)
    let reopen2 = reloaded.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: reopenStream2)
    guard case .bookmarkReopened(let reopenedInfo2) = reopen2 else {
        expect(false, "reopen after in-place edit succeeded")
        return
    }
    expect(reopenedInfo2.size == Int64(updatedBytes.count) && getFinished()["reopen-2"]?.data == updatedBytes, "in-place edit streams new bytes and reports updated size")
    let storeAfterEdit = MacBookmarkStore(baseDirectory: storeDir)
    guard case .bookmarkListed(let listedAfterEdit) = storeAfterEdit.listBookmarks(), listedAfterEdit.count == 1 && listedAfterEdit[0].size == Int64(updatedBytes.count) else {
        expect(false, "updated size persisted on disk")
        return
    }
    let smallStream = MacFileStream(bridge, id: "reopen-small", directory: root.path)
    let smallOutcome = storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 4), stream: smallStream)
    expect(smallOutcome == .failed, "MaxBytes overflow returns plain failed without grantStatus")
    let wrongExtStream = MacFileStream(bridge, id: "reopen-ext", directory: root.path)
    let wrongExtOutcome = storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20, extensions: [".pdf"]), stream: wrongExtStream)
    expect(wrongExtOutcome == .failed, "extension mismatch on reopen returns plain failed without grantStatus")
    let verifyStream = MacFileStream(bridge, id: "reopen-preserved", directory: root.path)
    guard case .bookmarkReopened(let preserved) = storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: verifyStream),
          preserved.id == pickedInfo.id && getFinished()["reopen-preserved"]?.data == updatedBytes else {
        expect(false, "valid bookmark preserved after MaxBytes and extension failures")
        return
    }
    let unknownStream = MacFileStream(bridge, id: "reopen-unknown", directory: root.path)
    expect(storeAfterEdit.reopenBookmark(.init(bookmarkId: "bm-ffffffffffffffffffffffffffffffff", maxBytes: 1024), stream: unknownStream) == .bookmarkFailed(.expired), "unknown valid-format bookmark ID reports expired")
    for badID in ["", "../etc/passwd", "file:///etc/passwd", "UPPERCASE", "bm-123/456"] {
        let badStream = MacFileStream(bridge, id: "reopen-bad-\(badID.count)", directory: root.path)
        expect(storeAfterEdit.reopenBookmark(.init(bookmarkId: badID, maxBytes: 1024), stream: badStream) == .failed, "malformed bookmark ID rejected")
        expect(storeAfterEdit.forgetBookmark(.init(bookmarkId: badID)) == .failed, "malformed forget ID rejected")
    }
    expect(chmod(docURL.path, 0o000) == 0, "chmod 000 fixture")
    defer { _ = chmod(docURL.path, 0o600) }
    guard case .bookmarkListed(let revokedList) = storeAfterEdit.listBookmarks(), revokedList.count == 1 && revokedList[0].status == "revoked" else {
        expect(false, "chmod 000 bookmark lists as revoked")
        return
    }
    let revokedStream = MacFileStream(bridge, id: "reopen-revoked", directory: root.path)
    expect(storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: revokedStream) == .bookmarkDenied(.revoked), "chmod 000 reopen returns denied + revoked")
    guard case .bookmarkListed(let afterRevokePrune) = storeAfterEdit.listBookmarks(), afterRevokePrune.isEmpty else {
        expect(false, "revoked bookmark pruned from store on reopen")
        return
    }
    expect(chmod(docURL.path, 0o600) == 0, "restore permissions")
    let delURL = docsDir.appendingPathComponent("delete-me.txt")
    try Data("gone soon".utf8).write(to: delURL)
    let delCreated = store.createBookmark(for: delURL, pick: pick)
    guard case .bookmarkPicked(let delInfo) = delCreated.outcome else { expect(false, "pick delete-me"); return }
    delCreated.rollback?.commit()
    try FileManager.default.removeItem(at: delURL)
    guard case .bookmarkListed(let delList) = store.listBookmarks(), delList.count == 1 && delList[0].status == "expired" else {
        expect(false, "deleted file lists as expired")
        return
    }
    let delStream = MacFileStream(bridge, id: "reopen-del", directory: root.path)
    expect(store.reopenBookmark(.init(bookmarkId: delInfo.id, maxBytes: 1024), stream: delStream) == .bookmarkFailed(.expired), "deleted file reopen returns failed + expired")
    guard case .bookmarkListed(let afterDelPrune) = store.listBookmarks(), afterDelPrune.isEmpty else {
        expect(false, "deleted bookmark pruned from store")
        return
    }
    let replURL = docsDir.appendingPathComponent("replace-me.txt")
    try Data("original inode".utf8).write(to: replURL)
    let replCreated = store.createBookmark(for: replURL, pick: pick)
    guard case .bookmarkPicked(let replInfo) = replCreated.outcome else { expect(false, "pick replace-me"); return }
    replCreated.rollback?.commit()
    let newTmp = docsDir.appendingPathComponent("new-inode.txt")
    try Data("different inode".utf8).write(to: newTmp)
    expect(rename(newTmp.path, replURL.path) == 0, "atomic rename replaces inode")
    guard case .bookmarkListed(let replList) = store.listBookmarks(), replList.count == 1 && replList[0].status == "expired" else {
        expect(false, "inode-replaced file lists as expired")
        return
    }
    let replStream = MacFileStream(bridge, id: "reopen-repl", directory: root.path)
    expect(store.reopenBookmark(.init(bookmarkId: replInfo.id, maxBytes: 1024), stream: replStream) == .bookmarkFailed(.expired), "inode-replaced reopen returns failed + expired")
    guard case .bookmarkListed(let afterReplPrune) = store.listBookmarks(), afterReplPrune.isEmpty else {
        expect(false, "inode-replaced bookmark pruned")
        return
    }
    let symTarget = docsDir.appendingPathComponent("secret-target.txt")
    try Data("secret".utf8).write(to: symTarget)
    let symSwapURL = docsDir.appendingPathComponent("swap-to-link.txt")
    try Data("real file".utf8).write(to: symSwapURL)
    let symCreated = store.createBookmark(for: symSwapURL, pick: pick)
    guard case .bookmarkPicked(let symInfo) = symCreated.outcome else { expect(false, "pick swap-to-link"); return }
    symCreated.rollback?.commit()
    try FileManager.default.removeItem(at: symSwapURL)
    try FileManager.default.createSymbolicLink(at: symSwapURL, withDestinationURL: symTarget)
    let symStream = MacFileStream(bridge, id: "reopen-sym", directory: root.path)
    expect(store.reopenBookmark(.init(bookmarkId: symInfo.id, maxBytes: 1024), stream: symStream) == .bookmarkFailed(.expired), "symlink-replaced file returns failed + expired")
    guard case .bookmarkListed(let afterSymPrune) = store.listBookmarks(), afterSymPrune.isEmpty else {
        expect(false, "symlink-replaced bookmark pruned")
        return
    }
    let directLink = docsDir.appendingPathComponent("direct-link.txt")
    try FileManager.default.createSymbolicLink(at: directLink, withDestinationURL: symTarget)
    let realSub = docsDir.appendingPathComponent("real-sub", isDirectory: true)
    try FileManager.default.createDirectory(at: realSub, withIntermediateDirectories: true)
    let subFile = realSub.appendingPathComponent("inside.txt")
    try Data("inside".utf8).write(to: subFile)
    let linkDir = docsDir.appendingPathComponent("link-dir")
    try FileManager.default.createSymbolicLink(at: linkDir, withDestinationURL: realSub)
    let ancestorLinkFile = linkDir.appendingPathComponent("inside.txt")
    let subDirAsTxt = docsDir.appendingPathComponent("folder.txt", isDirectory: true)
    try FileManager.default.createDirectory(at: subDirAsTxt, withIntermediateDirectories: true)
    let fifo = docsDir.appendingPathComponent("pipe.txt")
    expect(mkfifo(fifo.path, 0o600) == 0, "create FIFO fixture")
    let aliasFile = docsDir.appendingPathComponent("alias.txt")
    let aliasData = try symTarget.bookmarkData(options: .suitableForBookmarkFile, includingResourceValuesForKeys: nil, relativeTo: nil)
    try URL.writeBookmarkData(aliasData, to: aliasFile)
    let wrongExtFile = docsDir.appendingPathComponent("bad.bin")
    try Data("bin".utf8).write(to: wrongExtFile)
    for (label, badURL) in [("direct symlink", directLink), ("ancestor symlink", ancestorLinkFile), ("directory", subDirAsTxt), ("FIFO", fifo), ("Finder alias", aliasFile), ("wrong extension", wrongExtFile), ] {
        let res = store.createBookmark(for: badURL, pick: pick)
        expect(res.outcome == .failed && res.rollback == nil, label + " rejected on pick")
    }
    let tinyPick = MacFiles.PickBookmark(title: "Small", extensions: [".txt"], maxBytes: 2)
    let oversizedPick = store.createBookmark(for: symTarget, pick: tinyPick)
    expect(oversizedPick.outcome == .failed && oversizedPick.rollback == nil, "oversized pick rejected")
    guard case .bookmarkListed(let emptyAfterRejects) = store.listBookmarks(), emptyAfterRejects.isEmpty else {
        expect(false, "rejected picks leave store empty")
        return
    }
    var ids: [String] = []
    for i in 0..<32 {
        let f = docsDir.appendingPathComponent("cap-\(i).txt")
        try Data("item \(i)".utf8).write(to: f)
        let r = store.createBookmark(for: f, pick: pick)
        guard case .bookmarkPicked(let info) = r.outcome else {
            expect(false, "bookmark \(i) persisted within 32-entry cap")
            return
        }
        r.rollback?.commit()
        ids.append(info.id)
    }
    expect(!store.canAddBookmark(), "store reports full at 32 entries")
    let extra = docsDir.appendingPathComponent("cap-32.txt")
    try Data("33rd".utf8).write(to: extra)
    let extraRes = store.createBookmark(for: extra, pick: pick)
    expect(extraRes.outcome == .failed && extraRes.rollback == nil, "33rd bookmark refused")
    guard case .bookmarkListed(let fullList) = store.listBookmarks(), fullList.count == 32 else {
        expect(false, "32 bookmarks remain intact after 33rd refused")
        return
    }
    expect(store.forgetBookmark(.init(bookmarkId: ids[0])) == .bookmarkForgotten, "forget removes entry")
    expect(store.forgetBookmark(.init(bookmarkId: ids[0])) == .bookmarkForgotten, "forget is idempotent")
    expect(store.canAddBookmark(), "forgetting frees a slot")
    let afterForgetRes = store.createBookmark(for: extra, pick: pick)
    guard case .bookmarkPicked = afterForgetRes.outcome else {
        expect(false, "pick succeeds after forgetting one entry")
        return
    }
    afterForgetRes.rollback?.commit()
    let corruptDir = root.appendingPathComponent("corrupt-store", isDirectory: true)
    try FileManager.default.createDirectory(at: corruptDir, withIntermediateDirectories: true)
    let corruptStore = MacBookmarkStore(baseDirectory: corruptDir)
    let corruptPayloads: [(String, Data)] = [("invalid JSON", Data("{not valid json".utf8)),
        ("unknown field", Data(#"{"version":1,"bookmarks":[],"extra":true}"#.utf8)), ("wrong version", Data(#"{"version":2,"bookmarks":[]}"#.utf8)),
        ("oversized > 256 KiB", Data(repeating: 0x20, count: (256 << 10) + 16)),
        ("duplicate ID", Data(#"{"version":1,"bookmarks":[{"id":"bm-0123456789abcdef0123456789abcdef","bookmarkData":"AQ==","canonicalPath":"/tmp/a.txt","name":"a.txt","mediaType":"text/plain","size":1,"device":1,"inode":1},{"id":"bm-0123456789abcdef0123456789abcdef","bookmarkData":"AQ==","canonicalPath":"/tmp/a.txt","name":"a.txt","mediaType":"text/plain","size":1,"device":1,"inode":1}]}"#.utf8)),
    ]
    for (label, bytes) in corruptPayloads {
        try bytes.write(to: corruptStore.storeURL)
        expect(!corruptStore.canAddBookmark(), "corrupt store (\(label)) refuses canAddBookmark")
        expect(corruptStore.listBookmarks() == .failed, "corrupt store (\(label)) fails list")
        let cPick = corruptStore.createBookmark(for: symTarget, pick: pick)
        expect(cPick.outcome == .failed, "corrupt store (\(label)) fails pick")
        let cStream = MacFileStream(bridge, id: "corrupt-\(label.count)", directory: root.path)
        expect(corruptStore.reopenBookmark(.init(bookmarkId: "bm-0123456789abcdef0123456789abcdef", maxBytes: 1024), stream: cStream) == .failed, "corrupt store (\(label)) fails reopen")
        expect(corruptStore.forgetBookmark(.init(bookmarkId: "bm-0123456789abcdef0123456789abcdef")) == .failed, "corrupt store (\(label)) fails forget")
        expect(try Data(contentsOf: corruptStore.storeURL) == bytes, "corrupt store (\(label)) never clobbers disk state")
    }
}
func checkBookmarkRollbackAndSecondaryWindows(in root: URL) throws {
    let docsDir = root.appendingPathComponent("rollback-docs", isDirectory: true)
    let storeDir = root.appendingPathComponent("rollback-store", isDirectory: true)
    try FileManager.default.createDirectory(at: docsDir, withIntermediateDirectories: true)
    let sampleURL = docsDir.appendingPathComponent("pinned.txt")
    try Data("rollback check bytes".utf8).write(to: sampleURL)
    let store = MacBookmarkStore(baseDirectory: storeDir)
    let pickReq = #"{"id":"pick-bm","pickBookmark":{"title":"Pin Document","extensions":[".txt"],"maxBytes":4096}}"#
    let rootScreen = #"{"route":"/","title":"Primary","actions":[{"id":"pick","label":"Pin","primary":true},{"id":"sheet","label":"Sheet","icon":"file"},{"id":"sec","label":"Open Secondary","windowRoute":"/secondary"}]}"#
    let sheetScreen = #"{"route":"/sheet","title":"Bookmark Sheet","actions":[{"id":"pick","label":"Pin","primary":true}]}"#
    let secScreen = #"{"route":"/secondary","title":"Secondary","actions":[{"id":"pick","label":"Pin","primary":true}]}"#
    do {
        let log = BookmarkWireLog()
        let (streams, _, _) = makeMemoryStreams()
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input, raw: raw)
            switch input["kind"] as? String {
            case "hello":
                return #"{"version":1,"connection":"c-val","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks"]}}}"#
            case "open":
                return #"{"version":1,"instance":"i-root","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").contains(where: { $0["requestId"] as? String == req }) { return #"{"version":1,"fileId":"bm-val-1","response":{"version":1,"files":"# + pickReq + "}}" }
                return #"{"version":1,"response":{"version":1,"announcement":"validation settled"}}"#
            case "file-result":
                if (input["fileResult"] as? [String: Any])?["status"] as? String == "completed" { return #"{"version":1,"error":{"code":"validation","message":"Go rejected bookmark"}}"# }
                return #"{"version":1,"response":{"version":1}}"#
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        var answer: MacFilePanel.MultiSelection?
        let panel = MacFilePanel(presentMultiple: { _, _, cb in answer = cb })
        var hooks = MacWindowHooks()
        hooks.bookmarkDirectory = storeDir
        hooks.presentError = { _, _ in }
        let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, hooks: hooks)
        renderer.start(directory: root.path, title: "Val Rollback")
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        awaitUI("val root toolbar ready") { host.toolbar?.items.contains { $0.label == "Pin" } == true }
        let pinBtn = host.toolbar!.items.first { $0.label == "Pin" }!
        expect(NSApp.sendAction(pinBtn.action!, to: pinBtn.target, from: pinBtn), "trigger Pin")
        awaitUI("picker opened for validation test") { answer != nil }
        answer?(.OK, [sampleURL])
        awaitUI("validation rejection settled with failed fallback") { log.matching("file-result").count == 2 }
        guard case .bookmarkListed(let afterVal) = store.listBookmarks(), afterVal.isEmpty else {
            expect(false, "Go validation rejection rolled back newly persisted bookmark")
            return
        }
    }
    do {
        let log = BookmarkWireLog()
        let (streams, _, _) = makeMemoryStreams()
        let blockQueue = DispatchSemaphore(value: 0)
        let releaseQueue = DispatchSemaphore(value: 0)
        var holdNextCommand = false
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input, raw: raw)
            switch input["kind"] as? String {
            case "hello":
                return #"{"version":1,"connection":"c-sheet","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks"]}}}"#
            case "open":
                if input["route"] as? String == "/sheet" { return #"{"version":1,"instance":"i-sheet","screen":"# + sheetScreen + "}" }
                return #"{"version":1,"instance":"i-root","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if let act = log.matching("action").first(where: { $0["requestId"] as? String == req })?["action"] as? String {
                    if act == "sheet" { return #"{"version":1,"response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}}"# }
                    return #"{"version":1,"fileId":"bm-sheet-1","response":{"version":1,"files":"# + pickReq + "}}"
                }
                return #"{"version":1,"response":{"version":1,"announcement":"sheet settled"}}"#
            case "file-result":
                if holdNextCommand {
                    blockQueue.signal()
                    _ = releaseQueue.wait(timeout: .now() + 5)
                }
                return #"{"version":1,"response":{"version":1}}"#
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        var answer: MacFilePanel.MultiSelection?
        let panel = MacFilePanel(presentMultiple: { _, _, cb in answer = cb })
        var hooks = MacWindowHooks()
        hooks.bookmarkDirectory = storeDir
        hooks.presentError = { _, _ in }
        let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, hooks: hooks)
        renderer.start(directory: root.path, title: "Sheet Rollback")
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { releaseQueue.signal(); host.orderOut(nil); renderer.stop() }
        awaitUI("sheet root ready") { host.toolbar?.items.contains { $0.label == "Sheet" } == true }
        let sheetBtn = host.toolbar!.items.first { $0.label == "Sheet" }!
        expect(NSApp.sendAction(sheetBtn.action!, to: sheetBtn.target, from: sheetBtn), "open sheet")
        awaitUI("sheet attached") { host.attachedSheet?.title == "Bookmark Sheet" }
        let sheetWin = host.attachedSheet!
        (sheetWin.contentViewController as! MacSheetController).onAction?("pick")
        awaitUI("sheet picker opened") { answer != nil }
        let cb = answer!
        answer = nil
        cb(.OK, [sampleURL])
        host.endSheet(sheetWin)
        awaitUI("sheet closed and settled as cancelled") {
            host.attachedSheet == nil && log.matching("file-result").contains { ($0["fileResult"] as? [String: Any])?["status"] as? String == "cancelled" }
        }
        guard case .bookmarkListed(let afterSheetClose) = store.listBookmarks(), afterSheetClose.isEmpty else {
            expect(false, "closing app sheet before delivery rolled back newly persisted bookmark")
            return
        }
        holdNextCommand = false
    }
    do {
        let log = BookmarkWireLog()
        let (streams, _, _) = makeMemoryStreams()
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input, raw: raw)
            switch input["kind"] as? String {
            case "hello":
                let count = log.matching("hello").count
                return #"{"version":1,"connection":"c-sec-\#(count)","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks"]}}}"#
            case "open":
                if input["route"] as? String == "/secondary" { return #"{"version":1,"instance":"i-sec","screen":"# + secScreen + "}" }
                return #"{"version":1,"instance":"i-root","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").contains(where: { $0["requestId"] as? String == req }) { return #"{"version":1,"fileId":"bm-sec-1","response":{"version":1,"files":"# + pickReq + "}}" }
                return #"{"version":1,"response":{"version":1}}"#
            case "file-result":
                return #"{"version":1,"response":{"version":1}}"#
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        var secAnswer: MacFilePanel.MultiSelection?
        var hooks = MacWindowHooks()
        hooks.bookmarkDirectory = storeDir
        hooks.presentError = { _, _ in }
        hooks.makeFilePanel = {
            MacFilePanel(presentMultiple: { _, _, cb in secAnswer = cb })
        }
        let renderer = GofastrMacRenderer(backend: backend, filePanel: hooks.makeFilePanel(), hooks: hooks)
        renderer.start(directory: root.path, title: "Primary Host")
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        awaitUI("primary ready for secondary window") { renderer.isStarted && renderer.secondaryWindowsEnabled }
        var secondaryRenderer: GofastrMacRenderer?
        renderer.openSecondaryWindow(route: "/secondary") { res in
            if case .success(let r) = res { secondaryRenderer = r }
        }
        awaitUI("secondary window opened") { secondaryRenderer?.isStarted == true }
        let sec = secondaryRenderer!
        let secWindow = sec.hostWindow!
        awaitUI("secondary toolbar ready") { secWindow.toolbar?.items.contains { $0.label == "Pin" } == true }
        let secPin = secWindow.toolbar!.items.first { $0.label == "Pin" }!
        expect(NSApp.sendAction(secPin.action!, to: secPin.target, from: secPin), "trigger Pin in secondary window")
        awaitUI("secondary picker opened") { secAnswer != nil }
        let cb = secAnswer!
        secAnswer = nil
        cb(.OK, [sampleURL])
        sec.forceCloseAndDisconnect(sync: false)
        awaitUI("secondary window closed") { sec.isClosingOrClosed }
        var drained = false
        DispatchQueue.global().asyncAfter(deadline: .now() + 0.15) { DispatchQueue.main.async { drained = true } }
        awaitUI("worker drained after secondary close") { drained }
        guard case .bookmarkListed(let afterSecClose) = store.listBookmarks(), afterSecClose.isEmpty else {
            expect(false, "closing secondary window rolled back newly persisted bookmark")
            return
        }
    }
    do {
        let bigURL = docsDir.appendingPathComponent("big-cancel.txt")
        let bigBytes = Data(repeating: 0x5A, count: 96 << 10)
        try bigBytes.write(to: bigURL)
        let bigPick = store.createBookmark(for: bigURL, pick: .init(title: "Big", extensions: [".txt"], maxBytes: 1 << 20))
        guard case .bookmarkPicked(let bigInfo) = bigPick.outcome else { expect(false, "pick big"); return }
        bigPick.rollback?.commit()
        let unblock = DispatchSemaphore(value: 0)
        var isBlocked = false
        var cancelledIDs: [String] = []
        var releasedIDs: [String] = []
        let stateLock = NSLock()
        let (streams, _, _) = makeMemoryStreams(onWrite: { id, _ in
                if id == "reopen-cancel-1" {
                    stateLock.withLock { isBlocked = true }
                    _ = unblock.wait(timeout: .now() + 5)
                }
            }, onCancel: { id in
                stateLock.withLock { cancelledIDs.append(id) }
                unblock.signal()
            }, onRelease: { id in
                stateLock.withLock { releasedIDs.append(id) }
            })
        let reopenReq = #"{"id":"reopen-bm","reopenBookmark":{"bookmarkId":"\#(bigInfo.id)","maxBytes":1048576}}"#
        let reopenScreen = #"{"route":"/","title":"Reopen","actions":[{"id":"reopen","label":"Reopen","primary":true}]}"#
        let log = BookmarkWireLog()
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input, raw: raw)
            switch input["kind"] as? String {
            case "hello":
                return #"{"version":1,"connection":"c-reopen-cancel","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks"]}}}"#
            case "open":
                return #"{"version":1,"instance":"i-reopen","screen":"# + reopenScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").contains(where: { $0["requestId"] as? String == req }) { return #"{"version":1,"fileId":"reopen-cancel-1","response":{"version":1,"files":"# + reopenReq + "}}" }
                return #"{"version":1,"response":{"version":1,"announcement":"reopen cancelled"}}"#
            case "file-result":
                return #"{"version":1,"response":{"version":1}}"#
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        var hooks = MacWindowHooks()
        hooks.bookmarkDirectory = storeDir
        let renderer = GofastrMacRenderer(backend: backend, filePanel: MacFilePanel(), hooks: hooks)
        renderer.start(directory: root.path, title: "Reopen Cancel")
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { unblock.signal(); host.orderOut(nil); renderer.stop() }
        awaitUI("reopen toolbar ready") { host.toolbar?.items.contains { $0.label == "Reopen" } == true }
        let reopenBtn = host.toolbar!.items.first { $0.label == "Reopen" }!
        expect(NSApp.sendAction(reopenBtn.action!, to: reopenBtn.target, from: reopenBtn), "trigger Reopen")
        awaitUI("reopen progress sheet attached and blocked mid-stream") {
            host.attachedSheet != nil && stateLock.withLock { isBlocked }
        }
        func findCancelButton(in view: NSView) -> NSButton? {
            if let b = view as? NSButton, b.title == "Cancel" { return b }
            return view.subviews.lazy.compactMap(findCancelButton).first
        }
        findCancelButton(in: host.attachedSheet!.contentView!)!.performClick(nil)
        awaitUI("reopen cancel settled and released transfer") {
            host.attachedSheet == nil && log.matching("file-result").contains { ($0["fileResult"] as? [String: String]) == ["status": "cancelled"] } && stateLock.withLock { releasedIDs.contains("reopen-cancel-1") }
        }
        expect(stateLock.withLock { cancelledIDs.contains("reopen-cancel-1") }, "cancel forwarded to stream bridge")
        guard case .bookmarkListed(let stillPresent) = store.listBookmarks(), stillPresent.count == 1 && stillPresent[0].id == bigInfo.id && stillPresent[0].status == "active" else {
            expect(false, "cancelling reopen preserves valid bookmark")
            return
        }
    }
}
func checkBookmarkImmediateCancelAndDrainRaces(in root: URL) throws {
    let docsDir = root.appendingPathComponent("race-docs", isDirectory: true)
    let storeDir = root.appendingPathComponent("race-store", isDirectory: true)
    try FileManager.default.createDirectory(at: docsDir, withIntermediateDirectories: true)
    let docURL = docsDir.appendingPathComponent("race.txt")
    try Data("race payload bytes".utf8).write(to: docURL)
    let store = MacBookmarkStore(baseDirectory: storeDir)
    let pick = MacFiles.PickBookmark(title: "Pin Race", extensions: [".txt"], maxBytes: 4096)
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 120), styleMask: [.titled], backing: .buffered, defer: false)
    do {
        let worker = DispatchQueue(label: "dev.gofastr.test.pick-race")
        var delivered: (MacFileOutcome, MacBookmarkRollbackGuard?)?
        var deliveryCount = 0
        let task = MacBookmarkPickTask(picker: NSOpenPanel(), owner: owner, worker: worker, store: store, pick: pick
        ) { outcome, rollback in
            deliveryCount += 1
            delivered = (outcome, rollback)
        }
        task.selected(.OK, [docURL])
        worker.sync {}
        guard case .bookmarkListed(let beforeCancel) = store.listBookmarks(), beforeCancel.count == 1 else {
            expect(false, "worker persisted bookmark before cancelForStop")
            return
        }
        task.cancelForStop()
        expect(deliveryCount == 1 && delivered?.0 == .cancelled && delivered?.1 == nil, "cancelForStop delivers cancelled immediately")
        guard case .bookmarkListed(let afterCancel) = store.listBookmarks(), afterCancel.isEmpty else {
            expect(false, "cancelForStop rolled back persisted bookmark synchronously before main.async")
            return
        }
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        expect(deliveryCount == 1, "queued main.async does not double-deliver after cancelForStop")
        guard case .bookmarkListed(let afterPump) = store.listBookmarks(), afterPump.isEmpty else {
            expect(false, "store remains empty after main.async drains")
            return
        }
    }
    for i in 0..<20 {
        var selection: MacFilePanel.MultiSelection?
        let panel = MacFilePanel(presentMultiple: { _, _, cb in selection = cb })
        var gotOutcome: MacFileOutcome?
        panel.show(.pickBookmark(pick), on: owner, bookmarkStore: store, bookmarksSupported: true) { outcome, _ in gotOutcome = outcome }
        expect(selection != nil, "panel presented picker on iteration \(i)")
        let cb = selection!
        selection = nil
        cb(.OK, [docURL])
        panel.cancelAll()
        expect(gotOutcome == .cancelled, "cancelAll delivers cancelled on iteration \(i)")
        guard case .bookmarkListed(let afterCancelAll) = store.listBookmarks(), afterCancelAll.isEmpty else {
            expect(false, "cancelAll drained worker and left zero orphaned bookmarks on iteration \(i)")
            return
        }
        RunLoop.current.run(until: Date().addingTimeInterval(0.01))
        guard case .bookmarkListed(let afterDrain) = store.listBookmarks(), afterDrain.isEmpty else {
            expect(false, "store stayed empty after RunLoop pump on iteration \(i)")
            return
        }
    }
    do {
        let worker = DispatchQueue(label: "dev.gofastr.test.pick-normal")
        var deliveredOutcome: MacFileOutcome?
        var deliveredGuard: MacBookmarkRollbackGuard?
        let task = MacBookmarkPickTask(picker: NSOpenPanel(), owner: owner, worker: worker, store: store, pick: pick
        ) { outcome, rollback in
            deliveredOutcome = outcome
            deliveredGuard = rollback
        }
        task.selected(.OK, [docURL])
        awaitUI("normal pick delivered") { deliveredOutcome != nil }
        guard case .bookmarkPicked(let info) = deliveredOutcome, let guardObj = deliveredGuard else {
            expect(false, "normal pick returned bookmarkPicked and rollback guard")
            return
        }
        task.cancelForStop()
        guardObj.commit()
        guard case .bookmarkListed(let preserved) = store.listBookmarks(), preserved.count == 1 && preserved[0].id == info.id else {
            expect(false, "normal pick disarms pendingRollback and preserves valid bookmark")
            return
        }
        expect(store.forgetBookmark(.init(bookmarkId: info.id)) == .bookmarkForgotten, "cleanup normal pick")
    }
}
func checkBookmarkTraverseOnlyAncestors(in root: URL) throws {
    let parentDir = root.appendingPathComponent("traverse-0111", isDirectory: true)
    let childDir = parentDir.appendingPathComponent("nested-0111", isDirectory: true)
    let storeDir = root.appendingPathComponent("traverse-store", isDirectory: true)
    try FileManager.default.createDirectory(at: childDir, withIntermediateDirectories: true)
    let readableFile = childDir.appendingPathComponent("note.txt")
    let payload = Data("readable under 0111 ancestors".utf8)
    try payload.write(to: readableFile)
    expect(chmod(readableFile.path, 0o644) == 0, "chmod 0644 readable file")
    let targetFile = root.appendingPathComponent("outside.txt")
    try Data("outside".utf8).write(to: targetFile)
    let symlinkUnder0111 = childDir.appendingPathComponent("sneaky.txt")
    try FileManager.default.createSymbolicLink(at: symlinkUnder0111, withDestinationURL: targetFile)
    expect(chmod(childDir.path, 0o111) == 0, "chmod 0111 child dir")
    expect(chmod(parentDir.path, 0o111) == 0, "chmod 0111 parent dir")
    defer {
        _ = chmod(parentDir.path, 0o755)
        _ = chmod(childDir.path, 0o755)
    }
    let store = MacBookmarkStore(baseDirectory: storeDir)
    let pick = MacFiles.PickBookmark(title: "Pin 0111", extensions: [".txt"], maxBytes: 4096)
    let created = store.createBookmark(for: readableFile, pick: pick)
    guard case .bookmarkPicked(let info) = created.outcome else {
        expect(false, "pickBookmark succeeds beneath traverse-only 0111 ancestor directories")
        return
    }
    created.rollback?.commit()
    expect(info.name == "note.txt" && info.size == Int64(payload.count), "0111 picked metadata matches")
    guard case .bookmarkListed(let listed) = store.listBookmarks(), listed.count == 1 && listed[0].id == info.id && listed[0].status == "active" else {
        expect(false, "listBookmarks reports active beneath 0111 ancestors")
        return
    }
    let (bridge, getFinished, _) = makeMemoryStreams()
    let stream = MacFileStream(bridge, id: "reopen-0111", directory: root.path)
    let reopened = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 4096), stream: stream)
    guard case .bookmarkReopened(let reopenedInfo) = reopened else {
        expect(false, "reopenBookmark succeeds beneath traverse-only 0111 ancestor directories")
        return
    }
    expect(reopenedInfo.id == info.id && getFinished()["reopen-0111"]?.data == payload, "reopenBookmark beneath 0111 streamed exact bytes")
    let symRes = store.createBookmark(for: symlinkUnder0111, pick: pick)
    expect(symRes.outcome == .failed && symRes.rollback == nil, "symlink beneath 0111 ancestor still rejected")
}
func checkBookmarkCoordinatedRead(in root: URL) throws {
    let docsDir = root.appendingPathComponent("coord-docs", isDirectory: true)
    let storeDir = root.appendingPathComponent("coord-store", isDirectory: true)
    try FileManager.default.createDirectory(at: docsDir, withIntermediateDirectories: true)
    let docURL = docsDir.appendingPathComponent("shared.txt")
    let size = 64 << 10 // 2 full 32 KiB chunks
    let oldBytes = Data(repeating: 0x41, count: size)
    let newBytes = Data(repeating: 0x42, count: size)
    try oldBytes.write(to: docURL)
    let store = MacBookmarkStore(baseDirectory: storeDir)
    let pick = MacFiles.PickBookmark(title: "Pin Shared", extensions: [".txt"], maxBytes: 1 << 20)
    let created = store.createBookmark(for: docURL, pick: pick)
    guard case .bookmarkPicked(let info) = created.outcome else {
        expect(false, "pick coordinated doc")
        return
    }
    created.rollback?.commit()
    let stateLock = NSLock()
    var writeChunkCount = 0
    var chunksSeenWhenWriterEntered = -1
    let writerGroup = DispatchGroup()
    let (bridge, getFinished, _) = makeMemoryStreams(chunkSize: 32 << 10, onWrite: { id, _ in
            guard id == "coord-reopen-1" else { return }
            let isFirst = stateLock.withLock { () -> Bool in
                writeChunkCount += 1
                return writeChunkCount == 1
            }
            if isFirst {
                writerGroup.enter()
                DispatchQueue.global(qos: .userInitiated).async {
                    defer { writerGroup.leave() }
                    let writerCoord = NSFileCoordinator(filePresenter: nil)
                    var werr: NSError?
                    writerCoord.coordinate(writingItemAt: docURL, options: [], error: &werr) { target in
                        stateLock.withLock { chunksSeenWhenWriterEntered = writeChunkCount }
                        if let fh = try? FileHandle(forWritingTo: target) {
                            try? fh.truncate(atOffset: 0)
                            try? fh.write(contentsOf: newBytes)
                            try? fh.close()
                        }
                    }
                    expect(werr == nil, "coordinated writer succeeded without error")
                }
                Thread.sleep(forTimeInterval: 0.15)
            }
        })
    let stream1 = MacFileStream(bridge, id: "coord-reopen-1", directory: root.path)
    let reopen1 = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 1 << 20), stream: stream1)
    writerGroup.wait()
    guard case .bookmarkReopened(let reopened1) = reopen1 else {
        expect(false, "coordinated reopen 1 succeeded")
        return
    }
    expect(stateLock.withLock { chunksSeenWhenWriterEntered == 2 }, "NSFileCoordinator blocked concurrent writer until all chunks were read")
    expect(reopened1.size == Int64(size) && getFinished()["coord-reopen-1"]?.data == oldBytes, "reopenBookmark read 100% consistent pre-write bytes with zero tearing")
    let stream2 = MacFileStream(bridge, id: "coord-reopen-2", directory: root.path)
    let reopen2 = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 1 << 20), stream: stream2)
    guard case .bookmarkReopened(let reopened2) = reopen2 else {
        expect(false, "coordinated reopen 2 succeeded")
        return
    }
    expect(reopened2.size == Int64(size) && getFinished()["coord-reopen-2"]?.data == newBytes, "subsequent reopenBookmark read 100% consistent post-write bytes")
    let writerHolding = DispatchSemaphore(value: 0)
    let releaseWriter = DispatchSemaphore(value: 0)
    let holdGroup = DispatchGroup()
    holdGroup.enter()
    DispatchQueue.global(qos: .userInitiated).async {
        defer { holdGroup.leave() }
        var werr: NSError?
        NSFileCoordinator(filePresenter: nil).coordinate(writingItemAt: docURL, options: [], error: &werr) { _ in
            writerHolding.signal()
            _ = releaseWriter.wait(timeout: .now() + 5)
        }
    }
    expect(writerHolding.wait(timeout: .now() + 5) == .success, "writer acquired coordination lock")
    let cancelStream = MacFileStream(bridge, id: "coord-cancel", directory: root.path)
    var cancelOutcome: MacFileOutcome?
    let readDone = DispatchSemaphore(value: 0)
    DispatchQueue.global(qos: .userInitiated).async {
        cancelOutcome = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 1 << 20), stream: cancelStream)
        readDone.signal()
    }
    DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + 0.08) { cancelStream.cancel() }
    expect(readDone.wait(timeout: .now() + 5) == .success, "cancelled coordinated reopen unblocked promptly")
    releaseWriter.signal()
    holdGroup.wait()
    expect(cancelOutcome == .cancelled, "cancelling during coordination returns .cancelled")
    guard case .bookmarkListed(let stillValid) = store.listBookmarks(), stillValid.count == 1 && stillValid[0].id == info.id && stillValid[0].status == "active" else {
        expect(false, "cancelling during coordination preserves valid bookmark")
        return
    }
}
func openFDCount() -> Int { (try? FileManager.default.contentsOfDirectory(atPath: "/dev/fd").count) ?? -1 }
func checkBookmarkZeroFDLeaks(in root: URL) throws {
    let docsDir = root.appendingPathComponent("fd-docs", isDirectory: true)
    let storeDir = root.appendingPathComponent("fd-store", isDirectory: true)
    try FileManager.default.createDirectory(at: docsDir, withIntermediateDirectories: true)
    let docURL = docsDir.appendingPathComponent("fd-check.txt")
    try Data(repeating: 0x33, count: 40 << 10).write(to: docURL)
    let store = MacBookmarkStore(baseDirectory: storeDir)
    let pick = MacFiles.PickBookmark(title: "FD Check", extensions: [".txt"], maxBytes: 1 << 20)
    let (bridge, _, _) = makeMemoryStreams()
    func runCycle(_ i: Int) {
        let created = store.createBookmark(for: docURL, pick: pick)
        guard case .bookmarkPicked(let info) = created.outcome else {
            expect(false, "fd cycle \(i) pick")
            return
        }
        created.rollback?.commit()
        _ = store.listBookmarks()
        let s1 = MacFileStream(bridge, id: "fd-ok-\(i)", directory: root.path)
        let r1 = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 1 << 20), stream: s1)
        guard case .bookmarkReopened = r1 else {
            expect(false, "fd cycle \(i) reopen")
            return
        }
        let s2 = MacFileStream(bridge, id: "fd-big-\(i)", directory: root.path)
        expect(store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 8), stream: s2) == .failed, "fd cycle \(i) oversized failed")
        expect(store.forgetBookmark(.init(bookmarkId: info.id)) == .bookmarkForgotten, "fd cycle \(i) forget")
    }
    runCycle(0)
    let before = openFDCount()
    expect(before > 0, "read /dev/fd baseline count")
    for i in 1...25 {
        runCycle(i)
    }
    let after = openFDCount()
    expect(after == before, "zero /dev/fd leaks across 25 bookmark cycles (before=\(before), after=\(after))")
}
func checkBookmarkLegacyHelloDowngrade(in root: URL) throws {
    let listReq = #"{"id":"list-bm","listBookmarks":{}}"#
    let pickReq = #"{"id":"pick-bm","pickBookmark":{"title":"Pin","extensions":[".txt"],"maxBytes":1024}}"#
    let rootScreen = #"{"route":"/","title":"Legacy Bookmarks","text":"Ready.","actions":[{"id":"list","label":"List","primary":true},{"id":"pick","label":"Pin","icon":"file"}]}"#
    let modes = ["generic-files-error", "named-bookmarks-error", "requires-stream-error", "omitted-bookmarks-in-contract", "contract-omitted", ]
    for mode in modes {
        let log = BookmarkWireLog()
        let (streams, _, _) = makeMemoryStreams(includeMultiImport: true)
        var pickerOpened = false
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input, raw: raw)
            switch input["kind"] as? String {
            case "hello":
                let hello = input["hello"] as! [String: Any]
                let ops = hello["operations"] as! [String: [String]]
                let fileOps = ops["files/v1"] ?? []
                if mode == "omitted-bookmarks-in-contract" {
                    return #"{"version":1,"connection":"legacy-bm","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","multi-import"]}}}"#
                }
                if mode == "contract-omitted" { return #"{"version":1,"connection":"legacy-bm"}"# }
                if fileOps.contains("bookmarks") {
                    switch mode {
                    case "generic-files-error":
                        return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}"#
                    case "named-bookmarks-error":
                        return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation \"bookmarks\" for capability \"files/v1\""}}"#
                    case "requires-stream-error":
                        return #"{"version":1,"error":{"code":"protocol","message":"nativeui: document bookmarks require streamed files"}}"#
                    default:
                        expect(false, "unknown mode")
                    }
                }
                let expectedOps = (mode == "generic-files-error")
                    ? ["stream", "drop", "multi-import"]
                    : ["stream", "drop", "multi-import", "folder-import"]
                expect(fileOps == expectedOps, "selective downgrade strips bookmarks while preserving supported files/v1 ops (" + mode + ")")
                expect(ops["clipboard/v1"] == ["read", "write", "read-image", "write-image", "read-files", "write-files"] && ops["open-url/v1"] == ["open"] &&
                       ops["sharing/v1"] == ["text", "files"] && ops["print/v1"] == ["pdf"], "selective bookmark downgrade preserves all other operations (" + mode + ")")
                return #"{"version":1,"connection":"legacy-bm","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","multi-import"]}}}"#
            case "open":
                return #"{"version":1,"instance":"legacy-1","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if let action = log.matching("action").first(where: { $0["requestId"] as? String == req })?["action"] as? String {
                    if action == "list" { return #"{"version":1,"fileId":"legacy-list-1","response":{"version":1,"files":"# + listReq + "}}" }
                    if action == "pick" { return #"{"version":1,"fileId":"legacy-pick-1","response":{"version":1,"files":"# + pickReq + "}}" }
                }
                return #"{"version":1,"response":{"version":1}}"#
            case "file-result":
                return #"{"version":1,"response":{"version":1}}"#
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        let panel = MacFilePanel(presentMultiple: { _, _, _ in pickerOpened = true })
        var hooks = MacWindowHooks()
        hooks.presentError = { _, _ in }
        let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, hooks: hooks)
        renderer.start(directory: root.path, title: "Legacy " + mode)
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        let split = host.contentViewController as! NSSplitViewController
        let content = split.splitViewItems[1].viewController as! MacPaneController
        awaitUI("legacy bookmark downgrade opened root for " + mode) {
            content.screen?.route == "/" && host.toolbar?.items.contains { $0.label == "List" } == true
        }
        let expectedHellos = (mode == "omitted-bookmarks-in-contract" || mode == "contract-omitted")
            ? 1
            : (mode == "generic-files-error" ? 3 : 2)
        expect(log.matching("hello").count == expectedHellos, "hello count for " + mode)
        let listBtn = host.toolbar!.items.first { $0.label == "List" }!
        expect(NSApp.sendAction(listBtn.action!, to: listBtn.target, from: listBtn), "trigger List on " + mode)
        awaitUI("list refused as unsupported on " + mode) { !renderer.isBusy && log.matching("file-result").count == 1 }
        let listResult = (log.matching("file-result")[0]["fileResult"] as? [String: Any])?["status"] as? String
        expect(listResult == "unsupported", "listBookmarks refused cleanly as unsupported on " + mode)
        let pinBtn = host.toolbar!.items.first { $0.label == "Pin" }!
        expect(NSApp.sendAction(pinBtn.action!, to: pinBtn.target, from: pinBtn), "trigger Pin on " + mode)
        awaitUI("pick refused as unsupported on " + mode) { !renderer.isBusy && log.matching("file-result").count == 2 }
        let pickResult = (log.matching("file-result")[1]["fileResult"] as? [String: Any])?["status"] as? String
        expect(pickResult == "unsupported" && !pickerOpened, "pickBookmark refused cleanly as unsupported without opening picker on " + mode)
    }
}
_ = NSApplication.shared
let root = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try checkBookmarkStoreSemantics(in: root)
try checkBookmarkRollbackAndSecondaryWindows(in: root)
try checkBookmarkImmediateCancelAndDrainRaces(in: root)
try checkBookmarkTraverseOnlyAncestors(in: root)
try checkBookmarkCoordinatedRead(in: root)
try checkBookmarkZeroFDLeaks(in: root)
try checkBookmarkLegacyHelloDowngrade(in: root)
print("ok")
`

const runtimeBookmarkDriver = swiftMacExpectAwait + `
final class RuntimeRPC {
    private let lock = NSLock()
    func call(_ request: [String: Any]) throws -> [String: Any] {
        try lock.withLock {
            let encoded = try JSONSerialization.data(withJSONObject: request)
            var line = encoded
            line.append(0x0A)
            FileHandle.standardOutput.write(line)
            guard let responseLine = readLine(strippingNewline: true) else { throw MacFailure(message: "RPC pipe closed") }
            let obj = try JSONSerialization.jsonObject(with: Data(responseLine.utf8)) as! [String: Any]
            if obj["ok"] as? Bool == true { return obj }
            throw MacFailure(message: obj["error"] as? String ?? "RPC failed")
        }
    }
}
func containsText(_ view: NSView, _ text: String) -> Bool {
    if let field = view as? NSTextField, !field.isHidden, field.stringValue == text { return true }
    return view.subviews.contains { containsText($0, text) }
}
_ = NSApplication.shared
let args = CommandLine.arguments
expect(args.count == 4, "expected dataDir, storeDir, docPath")
let dataDir = args[1]
let storeDir = URL(fileURLWithPath: args[2], isDirectory: true)
let docURL = URL(fileURLWithPath: args[3])
let rpc = RuntimeRPC()
func makeBackend(sessionTag: String) -> GofastrMacBackend {
    let streams = GofastrMacFileStreams(chunkSize: 32 << 10, beginImport: { id, dir, name, mediaType in
            _ = try rpc.call(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        }, writeImport: { id, data in
            _ = try rpc.call(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
        }, finishImport: { id in
            _ = try rpc.call(["op": "finishImport", "id": id])
        }, finishMultiImport: { id in
            _ = try rpc.call(["op": "finishMultiImport", "id": id])
        }, readExport: { _ in Data() }, check: { id in
            _ = try rpc.call(["op": "check", "id": id])
        }, cancel: { id in
            _ = try? rpc.call(["op": "cancel", "id": id])
        }, release: { id in _ = try? rpc.call(["op": "release", "id": id]) })
    return GofastrMacBackend(start: { _ in }, stop: { _ = try rpc.call(["op": "stop", "session": sessionTag]) }, root: { "/docs" }, command: { payload in
            let res = try rpc.call(["op": "command", "session": sessionTag, "payload": payload])
            return res["reply"] as! String
        }, fileStreams: streams)
}
func clickAction(_ label: String, in host: NSWindow) {
    if let item = host.toolbar?.items.first(where: { $0.label == label }) {
        expect(NSApp.sendAction(item.action!, to: item.target, from: item), "click toolbar " + label)
        return
    }
    let more = host.toolbar!.items.compactMap { $0 as? NSMenuToolbarItem }.first { $0.label == "More" }!
    let menu = more.menu
    let idx = menu.items.firstIndex { $0.title == label }!
    menu.performActionForItem(at: idx)
}
do {
    var answer: MacFilePanel.MultiSelection?
    let panel = MacFilePanel(presentMultiple: { _, _, cb in answer = cb })
    var hooks = MacWindowHooks()
    hooks.bookmarkDirectory = storeDir
    let renderer = GofastrMacRenderer(backend: makeBackend(sessionTag: "s1"), filePanel: panel, hooks: hooks)
    renderer.start(directory: dataDir, title: "Bookmarks Session 1")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    awaitUI("s1 toolbar ready") { host.toolbar?.items.contains { $0.label == "Pin" } == true }
    clickAction("Pin", in: host)
    awaitUI("s1 pick panel open") { answer != nil }
    let cb = answer!
    answer = nil
    cb(.OK, [docURL])
    awaitUI("s1 pick announcement shown") { containsText(host.contentView!, "Pinned memo.txt") && !renderer.isBusy }
    clickAction("List", in: host)
    awaitUI("s1 list announcement shown") { containsText(host.contentView!, "Listed 1 active") && !renderer.isBusy }
}
do {
    var hooks = MacWindowHooks()
    hooks.bookmarkDirectory = storeDir
    let renderer = GofastrMacRenderer(backend: makeBackend(sessionTag: "s2"), filePanel: MacFilePanel(), hooks: hooks)
    renderer.start(directory: dataDir, title: "Bookmarks Session 2")
    let host = NSApp.windows.first { $0.delegate === renderer }!
    defer { host.orderOut(nil); renderer.stop() }
    awaitUI("s2 toolbar ready") { host.toolbar?.items.contains { $0.label == "Pin" } == true && !renderer.isBusy }
    clickAction("Reopen", in: host)
    awaitUI("s2 first reopen settled") { containsText(host.contentView!, "Reopened memo.txt (81937 bytes)") && !renderer.isBusy }
    _ = try rpc.call(["op": "editInPlace"])
    clickAction("Reopen", in: host)
    awaitUI("s2 in-place edited reopen settled") { containsText(host.contentView!, "Reopened memo.txt (98321 bytes)") && !renderer.isBusy }
    clickAction("Reopen Small", in: host)
    awaitUI("s2 oversized reopen failed cleanly") { containsText(host.contentView!, "File access failed") && !renderer.isBusy }
    clickAction("List", in: host)
    awaitUI("s2 list still shows 1 active bookmark after MaxBytes failure") { containsText(host.contentView!, "Listed 1 active") && !renderer.isBusy }
    clickAction("Forget", in: host)
    awaitUI("s2 forget settled") { containsText(host.contentView!, "Forgotten") && !renderer.isBusy }
    clickAction("Reopen", in: host)
    awaitUI("s2 reopen after forget settled as expired") { containsText(host.contentView!, "Grant expired") && !renderer.isBusy }
}
_ = try rpc.call(["op": "done"])
`

const folderImportAdapterChecks = swiftMacExpectAwait + `
func openFDCount() -> Int {
    guard let items = try? FileManager.default.contentsOfDirectory(atPath: "/dev/fd") else { return -1 }
    return items.count
}
func writeTree(_ root: URL, _ files: [String: Data]) throws {
    let fm = FileManager.default
    try fm.createDirectory(at: root, withIntermediateDirectories: true)
    for (rel, data) in files {
        let target = root.appendingPathComponent(rel)
        try fm.createDirectory(at: target.deletingLastPathComponent(), withIntermediateDirectories: true)
        try data.write(to: target)
    }
}
final class FolderWireLog {
    private let lock = NSLock()
    private var commands: [[String: Any]] = []
    private var rawCommands: [String] = []
    func record(_ command: [String: Any], raw: String = "") {
        lock.withLock {
            commands.append(command)
            if !raw.isEmpty { rawCommands.append(raw) }
        }
    }
    func matching(_ kind: String) -> [[String: Any]] {
        lock.withLock { commands.filter { $0["kind"] as? String == kind } }
    }
    func allRaw() -> [String] {
        lock.withLock { rawCommands }
    }
}
final class MemoryMultiBridge {
    private let lock = NSLock()
    var current: [String: (name: String, mediaType: String, data: Data)] = [:]
    var staged: [String: [(name: String, mediaType: String, data: Data)]] = [:]
    var committed: [String: [(name: String, mediaType: String, data: Data)]] = [:]
    var cancelled: Set<String> = []
    var released: Set<String> = []
    var finishMultiCalls: [String] = []
    var finishedFileNames: [String: [String]] = [:]
    var sawMainThread = false
    func markGoCancelled(_ id: String) {
        lock.withLock { _ = cancelled.insert(id) }
    }
    func makeStreams(chunkSize: Int = 32 << 10, includeMultiImport: Bool = true, onBegin: ((String, String) -> Void)? = nil,
        onWrite: ((String, Data) -> Void)? = nil, onFinishMulti: ((String) throws -> Void)? = nil, onCancel: ((String) -> Void)? = nil, onRelease: ((String) -> Void)? = nil
    ) -> GofastrMacFileStreams {
        GofastrMacFileStreams(chunkSize: chunkSize, beginImport: { [weak self] id, _, name, mediaType in
                guard let self else { return }
                if Thread.isMainThread { self.lock.withLock { self.sawMainThread = true } }
                let stopped = self.lock.withLock { self.cancelled.contains(id) || self.released.contains(id) }
                if stopped { throw CocoaError(.userCancelled) }
                onBegin?(id, name)
                self.lock.withLock { self.current[id] = (name: name, mediaType: mediaType, data: Data()) }
            }, writeImport: { [weak self] id, data in
                guard let self else { return }
                if Thread.isMainThread { self.lock.withLock { self.sawMainThread = true } }
                let stopped = self.lock.withLock { self.cancelled.contains(id) || self.released.contains(id) }
                if stopped { throw CocoaError(.userCancelled) }
                onWrite?(id, data)
                self.lock.withLock {
                    var item = self.current[id] ?? (name: "", mediaType: "", data: Data())
                    item.data.append(data)
                    self.current[id] = item
                }
            }, finishImport: { [weak self] id in
                guard let self else { return }
                if Thread.isMainThread { self.lock.withLock { self.sawMainThread = true } }
                try self.lock.withLock {
                    if self.cancelled.contains(id) || self.released.contains(id) { throw CocoaError(.userCancelled) }
                    guard let item = self.current.removeValue(forKey: id) else { throw CocoaError(.fileWriteUnknown) }
                    self.staged[id, default: []].append(item)
                    self.finishedFileNames[id, default: []].append(item.name)
                }
            }, finishMultiImport: includeMultiImport ? { [weak self] id in
                guard let self else { return }
                if Thread.isMainThread { self.lock.withLock { self.sawMainThread = true } }
                if let onFinishMulti { try onFinishMulti(id) }
                try self.lock.withLock {
                    if self.cancelled.contains(id) || self.released.contains(id) { throw CocoaError(.userCancelled) }
                    let items = self.staged[id] ?? []
                    guard !items.isEmpty else { throw CocoaError(.fileWriteUnknown) }
                    self.committed[id] = items
                    self.finishMultiCalls.append(id)
                }
            } : nil, readExport: { _ in Data() }, check: { [weak self] id in
                guard let self else { return }
                let stopped = self.lock.withLock { self.cancelled.contains(id) || self.released.contains(id) }
                if stopped { throw CocoaError(.userCancelled) }
            }, cancel: { [weak self] id in
                self?.lock.withLock { _ = self?.cancelled.insert(id) }
                onCancel?(id)
            }, release: { [weak self] id in
                self?.lock.withLock {
                    _ = self?.released.insert(id)
                    self?.current.removeValue(forKey: id)
                    self?.staged.removeValue(forKey: id)
                }
                onRelease?(id)
            })
    }
    func finishedFiles(for id: String) -> [String] {
        lock.withLock { finishedFileNames[id] ?? [] }
    }
    func committedItems(for id: String) -> [(name: String, mediaType: String, data: Data)]? {
        lock.withLock { committed[id] }
    }
    func hasStaged(for id: String) -> Bool {
        lock.withLock { current[id] != nil || !(staged[id]?.isEmpty ?? true) }
    }
    func wasReleased(_ id: String) -> Bool {
        lock.withLock { released.contains(id) }
    }
    func finishCount(for id: String) -> Int {
        lock.withLock { finishMultiCalls.filter { $0 == id }.count }
    }
    func didRunOnMainThread() -> Bool {
        lock.withLock { sawMainThread }
    }
}
func runFolderTransfer(_ url: URL, pick: MacFiles.FolderPick, bridge: MemoryMultiBridge, id: String, scratchDir: URL, onBegin: ((String, String) -> Void)? = nil, onWrite: ((String, Data) -> Void)? = nil,
    onFinishMulti: ((String) throws -> Void)? = nil
) -> MacFileOutcome {
    let streams = bridge.makeStreams(onBegin: onBegin, onWrite: onWrite, onFinishMulti: onFinishMulti)
    let stream = MacFileStream(streams, id: id, directory: scratchDir.path)
    let queue = DispatchQueue(label: "test.folder.worker")
    let done = DispatchSemaphore(value: 0)
    var outcome: MacFileOutcome = .failed
    queue.async {
        do {
            let suffixes = try pick.suffixes()
            outcome = try MacFolderImport.transfer(url, pick: pick, suffixes: suffixes, stream: stream)
        } catch { outcome = MacFileAccess.outcome(for: error) }
        done.signal()
    }
    expect(done.wait(timeout: .now() + 10) == .success, "folder transfer finished for " + id)
    return outcome
}
final class ObservingFilePresenter: NSObject, NSFilePresenter {
    let presentedItemURL: URL?
    let presentedItemOperationQueue: OperationQueue
    private let lock = NSLock()
    private let reacquired = DispatchSemaphore(value: 0)
    private var readerRelinquishes = 0
    private var readerReacquires = 0
    init(url: URL) {
        self.presentedItemURL = url
        let q = OperationQueue()
        q.maxConcurrentOperationCount = 1
        self.presentedItemOperationQueue = q
        super.init()
    }
    func relinquishPresentedItem(toReader reader: @escaping ((() -> Void)?) -> Void) {
        lock.withLock { readerRelinquishes += 1 }
        reader { [weak self] in
            guard let self else { return }
            self.lock.withLock { self.readerReacquires += 1 }
            self.reacquired.signal()
        }
    }
    func waitForReacquire(timeout: DispatchTime = .now() + 5) -> Bool { reacquired.wait(timeout: timeout) == .success }
    func counts() -> (relinquishes: Int, reacquires: Int) {
        lock.withLock { (readerRelinquishes, readerReacquires) }
    }
}
func checkFlatAndRecursive(in base: URL) throws {
    let scratch = base.appendingPathComponent("scratch", isDirectory: true)
    try FileManager.default.createDirectory(at: scratch, withIntermediateDirectories: true)
    let flatRoot = base.appendingPathComponent("flat", isDirectory: true)
    let chunked = Data((0..<((64 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0) })
    try writeTree(flatRoot, ["zeta.TXT": Data("last".utf8), "alpha.txt": Data("first".utf8), "empty.txt": Data(),
        "chunked.txt": chunked, "ignored.bin": Data(repeating: 0x58, count: 200_000), "sub/nested.txt": Data("skip-flat".utf8), "sub/deeper/bad.txt": Data("skip-flat-2".utf8), ])
    let bridge = MemoryMultiBridge()
    let flatPick = MacFiles.FolderPick(title: "Import Texts", extensions: [".txt"], maxFiles: 4, maxBytes: Int64(chunked.count), maxTotalBytes: Int64(chunked.count) + 64, recursive: false)
    let flatOutcome = runFolderTransfer(flatRoot, pick: flatPick, bridge: bridge, id: "flat-1", scratchDir: scratch)
    expect(flatOutcome == .imported, "flat folder import succeeded")
    expect(!bridge.didRunOnMainThread(), "flat folder import ran strictly off main thread")
    expect(bridge.finishCount(for: "flat-1") == 1, "finishMultiImport called once for flat import")
    let flatItems = bridge.committedItems(for: "flat-1") ?? []
    expect(flatItems.map(\.name) == ["alpha.txt", "chunked.txt", "empty.txt", "zeta.TXT"], "flat import order is deterministic UTF-8 sorted: \(flatItems.map(\.name))")
    expect(flatItems[0].data == Data("first".utf8), "alpha.txt bytes match")
    expect(flatItems[1].data == chunked, "chunked.txt bytes match")
    expect(flatItems[2].data.isEmpty, "empty.txt bytes match")
    expect(flatItems[3].data == Data("last".utf8), "zeta.TXT bytes match")
    let exactZeroRoot = base.appendingPathComponent("exact-zero", isDirectory: true)
    try writeTree(exactZeroRoot, ["a.txt": Data("1234".utf8), "b_empty.txt": Data(), ])
    let exactPick = MacFiles.FolderPick(title: "Exact Budget", extensions: [".txt"], maxFiles: 2, maxBytes: 4, maxTotalBytes: 4, recursive: false)
    expect(runFolderTransfer(exactZeroRoot, pick: exactPick, bridge: bridge, id: "exact-0", scratchDir: scratch) == .imported, "0-byte file succeeds when remainingTotal == 0")
    expect((bridge.committedItems(for: "exact-0") ?? []).map(\.name) == ["a.txt", "b_empty.txt"], "exact budget imported both files")
    let recRoot = base.appendingPathComponent("recursive", isDirectory: true)
    try writeTree(recRoot, ["root.txt": Data("d0".utf8), "b/file.txt": Data("d1b".utf8), "a/file.txt": Data("d1a".utf8),
        "a/b/file.txt": Data("d2".utf8), "a/b/c/file.txt": Data("d3".utf8), "a/b/c/d/file.txt": Data("d4".utf8), "a/b/c/d/e/too_deep.txt": Data("d5-skip".utf8),
        "a/b/c/d/e/f/deeper.txt": Data("d6-skip".utf8), "a/b/c/d/ignored.log": Data("ignored".utf8), ])
    let recPick = MacFiles.FolderPick(title: "Import Tree", extensions: [".txt"], maxFiles: 10, maxBytes: 64, maxTotalBytes: 256, recursive: true)
    expect(runFolderTransfer(recRoot, pick: recPick, bridge: bridge, id: "rec-1", scratchDir: scratch) == .imported, "recursive folder import succeeded")
    let recItems = bridge.committedItems(for: "rec-1") ?? []
    expect(recItems.map(\.name) == ["a/b/c/d/file.txt", "a/b/c/file.txt", "a/b/file.txt",
        "a/file.txt", "b/file.txt", "root.txt", ], "recursive names sorted deterministically and capped at depth 4: \(recItems.map(\.name))")
    expect(recItems[0].data == Data("d4".utf8) && recItems[5].data == Data("d0".utf8), "recursive contents match")
}
func checkLimitsAndEmpty(in base: URL) throws {
    let scratch = base.appendingPathComponent("scratch-limits", isDirectory: true)
    try FileManager.default.createDirectory(at: scratch, withIntermediateDirectories: true)
    let bridge = MemoryMultiBridge()
    struct CaseSpec {
        let id: String
        let files: [String: Data]
        let pick: MacFiles.FolderPick
        let pickChildFile: String?
    }
    let cases: [CaseSpec] = [CaseSpec(id: "empty-dir", files: [:], pick: .init(title: "Import", extensions: nil, maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false), pickChildFile: nil),
        CaseSpec(id: "no-matching-ext", files: ["a.bin": Data("12".utf8), "b.log": Data("34".utf8)], pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false),
                 pickChildFile: nil), CaseSpec(id: "only-subdir-flat", files: ["sub/a.txt": Data("12".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false), pickChildFile: nil),
        CaseSpec(id: "over-max-files", files: ["a.txt": Data("1".utf8), "b.txt": Data("2".utf8), "c.txt": Data("3".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 2, maxBytes: 8, maxTotalBytes: 16, recursive: false), pickChildFile: nil),
        CaseSpec(id: "over-max-bytes", files: ["a.txt": Data("1234".utf8), "b.txt": Data("12345".utf8)], pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 4, maxTotalBytes: 16, recursive: false),
                 pickChildFile: nil), CaseSpec(id: "over-max-total", files: ["a.txt": Data("1234".utf8), "b.txt": Data("1234".utf8), "c.txt": Data("12".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 4, maxTotalBytes: 8, recursive: false), pickChildFile: nil),
        CaseSpec(id: "regular-file-as-root", files: ["only.txt": Data("12".utf8)], pick: .init(title: "Import", extensions: nil, maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false),
                 pickChildFile: "only.txt"), ]
    for c in cases {
        let dir = base.appendingPathComponent("limit-" + c.id, isDirectory: true)
        try writeTree(dir, c.files)
        let target = c.pickChildFile.map { dir.appendingPathComponent($0) } ?? dir
        let outcome = runFolderTransfer(target, pick: c.pick, bridge: bridge, id: c.id, scratchDir: scratch)
        expect(outcome == .failed, "limit case failed: " + c.id)
        expect(bridge.committedItems(for: c.id) == nil, "limit case committed nothing: " + c.id)
        expect(bridge.finishCount(for: c.id) == 0, "limit case did not call finishMultiImport: " + c.id)
        expect(bridge.wasReleased(c.id) && !bridge.hasStaged(for: c.id), "limit case cleaned up staged state: " + c.id)
    }
}
func checkSecurity(in base: URL) throws {
    let scratch = base.appendingPathComponent("scratch-sec", isDirectory: true)
    try FileManager.default.createDirectory(at: scratch, withIntermediateDirectories: true)
    let outside = base.appendingPathComponent("outside", isDirectory: true)
    try writeTree(outside, ["secret.txt": Data("top-secret".utf8)])
    let bridge = MemoryMultiBridge()
    let pick = MacFiles.FolderPick(title: "Secure Import", extensions: [".txt"], maxFiles: 8, maxBytes: 1024, maxTotalBytes: 4096, recursive: true)
    let fdBefore = openFDCount()
    let realTarget = base.appendingPathComponent("real-target", isDirectory: true)
    try writeTree(realTarget, ["ok.txt": Data("ok".utf8)])
    let rootLink = base.appendingPathComponent("root-link", isDirectory: true)
    try FileManager.default.createSymbolicLink(at: rootLink, withDestinationURL: realTarget)
    expect(runFolderTransfer(rootLink, pick: pick, bridge: bridge, id: "sec-root-link", scratchDir: scratch) == .failed, "symlinked root directory refused")
    expect(bridge.committedItems(for: "sec-root-link") == nil, "symlinked root committed nothing")
    let ancestorLink = base.appendingPathComponent("ancestor-link", isDirectory: true)
    try FileManager.default.createSymbolicLink(at: ancestorLink, withDestinationURL: base)
    let throughAncestor = ancestorLink.appendingPathComponent("real-target", isDirectory: true)
    expect(runFolderTransfer(throughAncestor, pick: pick, bridge: bridge, id: "sec-ancestor-link", scratchDir: scratch) == .failed, "symlinked ancestor directory refused")
    let fileLinkRoot = base.appendingPathComponent("file-link-root", isDirectory: true)
    try writeTree(fileLinkRoot, ["ok.txt": Data("ok".utf8)])
    try FileManager.default.createSymbolicLink(at: fileLinkRoot.appendingPathComponent("escape.txt"), withDestinationURL: outside.appendingPathComponent("secret.txt"))
    expect(runFolderTransfer(fileLinkRoot, pick: pick, bridge: bridge, id: "sec-file-link", scratchDir: scratch) == .failed, "symlinked file inside folder refused")
    expect(bridge.committedItems(for: "sec-file-link") == nil && bridge.wasReleased("sec-file-link"), "symlinked file released transfer without committing")
    let dirLinkRoot = base.appendingPathComponent("dir-link-root", isDirectory: true)
    try writeTree(dirLinkRoot, ["ok.txt": Data("ok".utf8)])
    try FileManager.default.createSymbolicLink(at: dirLinkRoot.appendingPathComponent("linked-sub"), withDestinationURL: outside)
    expect(runFolderTransfer(dirLinkRoot, pick: pick, bridge: bridge, id: "sec-dir-link", scratchDir: scratch) == .failed, "symlinked subdirectory refused")
    let rootPkg = base.appendingPathComponent("RootBundle.app", isDirectory: true)
    try writeTree(rootPkg, ["Contents/Info.plist": Data("<plist/>".utf8), "inside.txt": Data("bundle-secret".utf8), ])
    expect(runFolderTransfer(rootPkg, pick: pick, bridge: bridge, id: "sec-root-pkg", scratchDir: scratch) == .failed, "macOS .app package root refused")
    let pkgParent = base.appendingPathComponent("pkg-parent", isDirectory: true)
    try writeTree(pkgParent, ["ok.txt": Data("visible".utf8), "Nested.app/Contents/Info.plist": Data("<plist/>".utf8), "Nested.app/inside.txt": Data("must-not-import".utf8), ])
    expect(runFolderTransfer(pkgParent, pick: pick, bridge: bridge, id: "sec-nested-pkg", scratchDir: scratch) == .imported, "folder containing macOS .app bundle imports regular files without descending into package")
    let pkgItems = bridge.committedItems(for: "sec-nested-pkg") ?? []
    expect(pkgItems.map(\.name) == ["ok.txt"], "macOS .app bundle was not traversed: \(pkgItems.map(\.name))")
    let execOnlyAncestor = base.appendingPathComponent("exec-only-ancestor", isDirectory: true)
    let insideExecOnly = execOnlyAncestor.appendingPathComponent("selected-folder", isDirectory: true)
    try writeTree(insideExecOnly, ["sub/note.txt": Data("through-0111".utf8)])
    try FileManager.default.setAttributes([.posixPermissions: 0o111], ofItemAtPath: execOnlyAncestor.path)
    defer { try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execOnlyAncestor.path) }
    let execOutcome = runFolderTransfer(insideExecOnly, pick: pick, bridge: bridge, id: "sec-0111", scratchDir: scratch)
    try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execOnlyAncestor.path)
    expect(execOutcome == .imported, "0111 execute-only ancestor directory succeeds via O_SEARCH")
    let execItems = bridge.committedItems(for: "sec-0111") ?? []
    expect(execItems.map(\.name) == ["sub/note.txt"] && execItems[0].data == Data("through-0111".utf8), "0111 ancestor imported expected file")
    let fifoRoot = base.appendingPathComponent("fifo-root", isDirectory: true)
    try writeTree(fifoRoot, ["ok.txt": Data("ok".utf8)])
    let fifoPath = fifoRoot.appendingPathComponent("pipe.txt").path
    expect(mkfifo(fifoPath, 0o600) == 0, "created test FIFO")
    expect(runFolderTransfer(fifoRoot, pick: pick, bridge: bridge, id: "sec-fifo", scratchDir: scratch) == .failed, "FIFO inside folder refused without blocking")
    let deniedRoot = base.appendingPathComponent("denied-root", isDirectory: true)
    try writeTree(deniedRoot, ["a.txt": Data("ok".utf8), "b.txt": Data("secret".utf8)])
    let unreadable = deniedRoot.appendingPathComponent("b.txt")
    try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: unreadable.path)
    defer { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path) }
    if geteuid() != 0 {
        let deniedOutcome = runFolderTransfer(deniedRoot, pick: pick, bridge: bridge, id: "sec-denied", scratchDir: scratch)
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path)
        expect(deniedOutcome == .denied, "chmod 000 file reports denied")
        expect(bridge.committedItems(for: "sec-denied") == nil && bridge.wasReleased("sec-denied") && !bridge.hasStaged(for: "sec-denied"), "denied batch rolled back earlier staged file")
    } else { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path) }
    let growthRoot = base.appendingPathComponent("growth-root", isDirectory: true)
    try writeTree(growthRoot, ["a.txt": Data("1234".utf8), "b.txt": Data("5678".utf8)])
    let growthOutcome = runFolderTransfer(growthRoot, pick: pick, bridge: bridge, id: "sec-growth", scratchDir: scratch, onBegin: { _, name in
        if name == "b.txt" { try? Data("56789".utf8).write(to: growthRoot.appendingPathComponent("b.txt")) }
    })
    expect(growthOutcome == .failed, "mid-copy growth failed")
    expect(bridge.committedItems(for: "sec-growth") == nil && bridge.wasReleased("sec-growth") && !bridge.hasStaged(for: "sec-growth"), "mid-copy growth discarded earlier snapshot")
    var missingFlagsThrew = false
    do {
        _ = try MacFolderImport.entryResourceFlags(path: base.appendingPathComponent("does-not-exist-fail-closed.txt").path, isDirectory: false)
    } catch { missingFlagsThrew = true }
    expect(missingFlagsThrew, "entryResourceFlags fails closed when resource values cannot be read")
    let aliasTarget = outside.appendingPathComponent("secret.txt")
    let aliasData = try aliasTarget.bookmarkData(options: .suitableForBookmarkFile, includingResourceValuesForKeys: nil, relativeTo: nil)
    let aliasScanRoot = base.appendingPathComponent("alias-scan-root", isDirectory: true)
    try writeTree(aliasScanRoot, ["a.txt": Data("ok".utf8)])
    let scanAliasURL = aliasScanRoot.appendingPathComponent("alias.txt")
    try URL.writeBookmarkData(aliasData, to: scanAliasURL)
    let aliasScanOutcome = runFolderTransfer(aliasScanRoot, pick: pick, bridge: bridge, id: "sec-alias-scan", scratchDir: scratch)
    expect(aliasScanOutcome == .failed, "real Finder alias inside folder rejected during scan")
    expect(bridge.committedItems(for: "sec-alias-scan") == nil && bridge.finishCount(for: "sec-alias-scan") == 0 && bridge.wasReleased("sec-alias-scan") && !bridge.hasStaged(for: "sec-alias-scan"),
           "Finder alias scan rejection left zero staged files")
    let aliasFD = Darwin.open(scanAliasURL.path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC)
    expect(aliasFD >= 0, "opened real Finder alias file for descriptor verification")
    defer { if aliasFD >= 0 { Darwin.close(aliasFD) } }
    var descriptorAliasRejected = false
    do {
        try MacFolderImport.verifyRegularFileDescriptor(aliasFD)
    } catch { descriptorAliasRejected = true }
    expect(descriptorAliasRejected, "verifyRegularFileDescriptor rejected real Finder alias descriptor")
    let xattrAliasURL = base.appendingPathComponent("xattr-alias.txt")
    try Data("pretend-regular".utf8).write(to: xattrAliasURL)
    var finderInfo = [UInt8](repeating: 0, count: 32)
    finderInfo[8] = 0x80 // kIsAlias (0x8000 big-endian in finderFlags bytes 8..9)
    finderInfo[9] = 0x00
    let setRes = finderInfo.withUnsafeBytes { raw -> Int32 in setxattr(xattrAliasURL.path, "com.apple.FinderInfo", raw.baseAddress, raw.count, 0, 0) }
    expect(setRes == 0, "set com.apple.FinderInfo kIsAlias xattr on test file")
    let xattrFD = Darwin.open(xattrAliasURL.path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC)
    expect(xattrFD >= 0, "opened kIsAlias xattr file")
    defer { if xattrFD >= 0 { Darwin.close(xattrFD) } }
    var xattrAliasRejected = false
    do {
        try MacFolderImport.rejectFinderAliasXattr(on: xattrFD)
    } catch { xattrAliasRejected = true }
    expect(xattrAliasRejected, "rejectFinderAliasXattr rejected descriptor with com.apple.FinderInfo kIsAlias bit")
    let aliasToctouRoot = base.appendingPathComponent("alias-toctou-root", isDirectory: true)
    try writeTree(aliasToctouRoot, ["a.txt": Data("early".utf8), "b.txt": Data("victim".utf8)])
    let toctouTarget = aliasToctouRoot.appendingPathComponent("b.txt")
    let aliasToctouOutcome = runFolderTransfer(aliasToctouRoot, pick: pick, bridge: bridge, id: "sec-alias-toctou", scratchDir: scratch, onBegin: { _, name in
            if name == "a.txt" {
                try? FileManager.default.removeItem(at: toctouTarget)
                try? URL.writeBookmarkData(aliasData, to: toctouTarget)
            }
        })
    expect(aliasToctouOutcome == .failed, "TOCTOU swap of regular file to real Finder alias rejected")
    expect(bridge.committedItems(for: "sec-alias-toctou") == nil && bridge.finishCount(for: "sec-alias-toctou") == 0 && bridge.wasReleased("sec-alias-toctou") && !bridge.hasStaged(for: "sec-alias-toctou"),
           "TOCTOU Finder alias swap left zero staged files")
    let overwriteRoot = base.appendingPathComponent("overwrite-root", isDirectory: true)
    let multiChunkPayload = Data((0..<((64 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0) })
    try writeTree(overwriteRoot, ["a.txt": Data("earlier-staged".utf8), "big.txt": multiChunkPayload, ])
    let bigPick = MacFiles.FolderPick(title: "Multi-Chunk Import", extensions: [".txt"], maxFiles: 4, maxBytes: Int64(multiChunkPayload.count) + 64, maxTotalBytes: Int64(multiChunkPayload.count) + 1024, recursive: false)
    let bigURL = overwriteRoot.appendingPathComponent("big.txt")
    let overwriteLock = NSLock()
    var currentFile = ""
    var mutatedInPlace = false
    let overwriteOutcome = runFolderTransfer(overwriteRoot, pick: bigPick, bridge: bridge, id: "sec-same-size-overwrite", scratchDir: scratch, onBegin: { _, name in
            overwriteLock.withLock { currentFile = name }
        }, onWrite: { _, _ in
            let shouldMutate = overwriteLock.withLock { () -> Bool in
                guard currentFile == "big.txt", !mutatedInPlace else { return false }
                mutatedInPlace = true
                return true
            }
            guard shouldMutate else { return }
            let wfd = Darwin.open(bigURL.path, O_WRONLY | O_NOFOLLOW | O_CLOEXEC)
            if wfd >= 0 {
                defer { Darwin.close(wfd) }
                var st = stat()
                let hasStat = fstat(wfd, &st) == 0
                let patch: [UInt8] = [0xDE, 0xAD, 0xBE, 0xEF, 0xCA, 0xFE, 0xBA, 0xBE]
                _ = patch.withUnsafeBytes { raw in Darwin.pwrite(wfd, raw.baseAddress!, raw.count, 0) }
                if hasStat {
                    let bumped = timespec(tv_sec: st.st_mtimespec.tv_sec + 2, tv_nsec: st.st_mtimespec.tv_nsec)
                    var times = [st.st_atimespec, bumped]
                    _ = futimens(wfd, &times)
                }
            }
        })
    expect(overwriteLock.withLock { mutatedInPlace }, "same-size in-place overwrite hook fired during multi-chunk copy")
    expect(overwriteOutcome == .failed, "multi-chunk same-size in-place overwrite failed whole batch")
    expect(!bridge.finishedFiles(for: "sec-same-size-overwrite").contains("big.txt"), "same-size overwritten file did not reach finishImport")
    expect(bridge.committedItems(for: "sec-same-size-overwrite") == nil && bridge.finishCount(for: "sec-same-size-overwrite") == 0 &&
           bridge.wasReleased("sec-same-size-overwrite") && !bridge.hasStaged(for: "sec-same-size-overwrite"), "same-size overwrite left zero staged files")
    let capRoot = base.appendingPathComponent("scan-cap-root", isDirectory: true)
    try FileManager.default.createDirectory(at: capRoot, withIntermediateDirectories: true)
    let capDirFD = Darwin.open(capRoot.path, O_RDONLY | O_DIRECTORY | O_CLOEXEC)
    expect(capDirFD >= 0, "opened scan cap directory")
    defer { if capDirFD >= 0 { Darwin.close(capDirFD) } }
    for idx in 0..<(MacFolderImport.maxEntriesVisited + 1) {
        let name = idx == 0 ? "match.txt" : "e\(idx).bin"
        let cfd = Darwin.openat(capDirFD, name, O_CREAT | O_WRONLY | O_CLOEXEC, 0o600)
        expect(cfd >= 0, "created scan-cap fixture entry \(idx)")
        Darwin.close(cfd)
    }
    let capOutcome = runFolderTransfer(capRoot, pick: pick, bridge: bridge, id: "sec-scan-cap", scratchDir: scratch)
    expect(capOutcome == .failed, "8,192-entry scan cap overflow failed cleanly")
    expect(bridge.committedItems(for: "sec-scan-cap") == nil && bridge.finishCount(for: "sec-scan-cap") == 0 && bridge.wasReleased("sec-scan-cap") && !bridge.hasStaged(for: "sec-scan-cap"),
           "scan cap overflow left zero staged files")
    let coordRoot = base.appendingPathComponent("coord-root", isDirectory: true)
    try writeTree(coordRoot, ["coordinated.txt": Data("coordinated-bytes".utf8)])
    let coordFileURL = coordRoot.appendingPathComponent("coordinated.txt").standardizedFileURL.resolvingSymlinksInPath()
    let presenter = ObservingFilePresenter(url: coordFileURL)
    NSFileCoordinator.addFilePresenter(presenter)
    defer { NSFileCoordinator.removeFilePresenter(presenter) }
    let coordOutcome = runFolderTransfer(coordRoot, pick: pick, bridge: bridge, id: "sec-coordinated", scratchDir: scratch)
    expect(coordOutcome == .imported, "coordinated folder-file copy succeeded")
    expect(presenter.waitForReacquire(), "NSFileCoordinator reacquired presenter")
    let coordCounts = presenter.counts()
    expect(coordCounts.relinquishes >= 1 && coordCounts.reacquires >= 1, "NSFileCoordinator coordinated read on folder file (relinquishes=\(coordCounts.relinquishes), reacquires=\(coordCounts.reacquires))")
    expect((bridge.committedItems(for: "sec-coordinated") ?? []).first?.data == Data("coordinated-bytes".utf8), "coordinated folder-file bytes match")
    let cancelFinishRoot = base.appendingPathComponent("cancel-finish-root", isDirectory: true)
    try writeTree(cancelFinishRoot, ["a.txt": Data("ok".utf8)])
    let goCancelOutcome = runFolderTransfer(cancelFinishRoot, pick: pick, bridge: bridge, id: "sec-go-cancel-finish", scratchDir: scratch, onFinishMulti: { id in
            bridge.markGoCancelled(id)
            throw NSError(domain: "Bridge", code: 4, userInfo: [NSLocalizedDescriptionKey: "transfer closed by runtime"])
        })
    expect(goCancelOutcome == .cancelled, "Go-side cancellation right before finishMultiImport mapped to .cancelled (got \(goCancelOutcome))")
    expect(bridge.committedItems(for: "sec-go-cancel-finish") == nil && bridge.finishCount(for: "sec-go-cancel-finish") == 0 &&
           bridge.wasReleased("sec-go-cancel-finish") && !bridge.hasStaged(for: "sec-go-cancel-finish"), "Go-side cancellation before finishMultiImport cleaned up staged files")
    let realFailOutcome = runFolderTransfer(cancelFinishRoot, pick: pick, bridge: bridge, id: "sec-real-fail-finish", scratchDir: scratch, onFinishMulti: { _ in
            throw NSError(domain: "Bridge", code: 4, userInfo: [NSLocalizedDescriptionKey: "disk full"])
        })
    expect(realFailOutcome == .failed, "non-cancellation finishMultiImport error remained .failed (got \(realFailOutcome))")
    expect(bridge.committedItems(for: "sec-real-fail-finish") == nil && bridge.wasReleased("sec-real-fail-finish") &&
           !bridge.hasStaged(for: "sec-real-fail-finish"), "non-cancellation finishMultiImport error cleaned up staged files")
    let fdAfter = openFDCount()
    if fdBefore >= 0 && fdAfter >= 0 { expect(fdAfter <= fdBefore + 4, "no leaked file descriptors (before=\(fdBefore), after=\(fdAfter))") }
}
func checkPanelLifecycleAndCancellation(in base: URL) throws {
    let dir = base.appendingPathComponent("lifecycle-tree", isDirectory: true)
    try writeTree(dir, ["a.txt": Data(repeating: 0x41, count: 4096), "b.txt": Data(repeating: 0x42, count: 4096), ])
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 480, height: 320), styleMask: [.titled, .closable], backing: .buffered, defer: false)
    owner.isReleasedWhenClosed = false
    defer { owner.orderOut(nil) }
    var capturedPanel: NSOpenPanel?
    var pendingPanelDone: MacFilePanel.MultiSelection?
    let panel = MacFilePanel(presentMultiple: { sheet, _, done in
        capturedPanel = sheet as? NSOpenPanel
        pendingPanelDone = done
    })
    let bridge = MemoryMultiBridge()
    let streams = bridge.makeStreams()
    let pick = MacFiles.FolderPick(title: "Pick Project Folder", extensions: [".txt"], maxFiles: 4, maxBytes: 16384, maxTotalBytes: 32768, recursive: true)
    let cancelStream = MacFileStream(streams, id: "panel-cancel", directory: base.path)
    var cancelSettlements = 0
    var cancelOutcome: MacFileOutcome?
    panel.show(.folderPick(pick), on: owner, stream: cancelStream, folderImportSupported: true) { outcome, _ in
        cancelSettlements += 1
        cancelOutcome = outcome
    }
    guard let openPanel = capturedPanel else {
        expect(false, "folderPick presented NSOpenPanel")
        return
    }
    expect(openPanel.title == "Pick Project Folder", "NSOpenPanel title matches FolderPick.title")
    expect(openPanel.canChooseDirectories == true, "NSOpenPanel enables directories")
    expect(openPanel.canChooseFiles == false, "NSOpenPanel disables files")
    expect(openPanel.allowsMultipleSelection == false, "NSOpenPanel disables multiple selection")
    expect(openPanel.resolvesAliases == false, "NSOpenPanel disables alias resolution")
    expect(openPanel.treatsFilePackagesAsDirectories == false, "NSOpenPanel disables treating packages as directories")
    let secondStream = MacFileStream(streams, id: "panel-second", directory: base.path)
    var secondOutcome: MacFileOutcome?
    panel.show(.folderPick(pick), on: owner, stream: secondStream, folderImportSupported: true) { outcome, _ in secondOutcome = outcome }
    expect(secondOutcome == .failed && bridge.wasReleased("panel-second"), "concurrent folderPick fails while panel is active and releases second ticket")
    pendingPanelDone?(.cancel, [])
    pendingPanelDone?(.OK, [dir])
    expect(cancelSettlements == 1 && cancelOutcome == .cancelled && bridge.wasReleased("panel-cancel"), "user cancel settles once as cancelled and releases ticket")
    let midStateLock = NSLock()
    var midWriteEntered = false
    let unblockWrite = DispatchSemaphore(value: 0)
    let cancelStreams = bridge.makeStreams(onWrite: { id, _ in
            if id == "mid-cancel" {
                midStateLock.withLock { midWriteEntered = true }
                _ = unblockWrite.wait(timeout: .now() + 5)
            }
        }, onCancel: { id in
            if id == "mid-cancel" { unblockWrite.signal() }
        })
    let autoPanel = MacFilePanel(presentMultiple: { _, _, done in done(.OK, [dir]) })
    let midStream = MacFileStream(cancelStreams, id: "mid-cancel", directory: base.path)
    var midOutcomes: [MacFileOutcome] = []
    autoPanel.show(.folderPick(pick), on: owner, stream: midStream, folderImportSupported: true) { outcome, _ in midOutcomes.append(outcome) }
    awaitUI("mid-cancel reached writeImport") { midStateLock.withLock { midWriteEntered } }
    midStream.cancel()
    awaitUI("mid-stream cancel settled") { !midOutcomes.isEmpty && !autoPanel.isBusy }
    expect(midOutcomes == [.cancelled] && bridge.finishCount(for: "mid-cancel") == 0 && bridge.wasReleased("mid-cancel"), "mid-stream cancel settled once as cancelled without committing")
    let ownerStateLock = NSLock()
    var ownerWriteEntered = false
    let ownerUnblock = DispatchSemaphore(value: 0)
    let ownerStreams = bridge.makeStreams(onWrite: { id, _ in
            if id == "owner-close" {
                ownerStateLock.withLock { ownerWriteEntered = true }
                _ = ownerUnblock.wait(timeout: .now() + 5)
            }
        }, onCancel: { id in
            if id == "owner-close" { ownerUnblock.signal() }
        })
    let closingWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 400, height: 240), styleMask: [.titled, .closable], backing: .buffered, defer: false)
    closingWindow.isReleasedWhenClosed = false
    let closeStream = MacFileStream(ownerStreams, id: "owner-close", directory: base.path)
    var closeOutcomes: [MacFileOutcome] = []
    autoPanel.show(.folderPick(pick), on: closingWindow, stream: closeStream, folderImportSupported: true) { outcome, _ in closeOutcomes.append(outcome) }
    awaitUI("owner-close reached writeImport") { ownerStateLock.withLock { ownerWriteEntered } }
    autoPanel.ownerLost(closingWindow)
    awaitUI("owner loss settled") { !closeOutcomes.isEmpty && !autoPanel.isBusy }
    expect(closeOutcomes == [.cancelled] && bridge.finishCount(for: "owner-close") == 0 && bridge.wasReleased("owner-close"), "owner loss cancelled copy and cleaned up")
    closingWindow.orderOut(nil)
    let stopStateLock = NSLock()
    var stopWriteEntered = false
    let stopUnblock = DispatchSemaphore(value: 0)
    let stopStreams = bridge.makeStreams(onWrite: { id, _ in
            if id == "stop-teardown" {
                stopStateLock.withLock { stopWriteEntered = true }
                _ = stopUnblock.wait(timeout: .now() + 5)
            }
        }, onCancel: { id in
            if id == "stop-teardown" { stopUnblock.signal() }
        })
    let stopStream = MacFileStream(stopStreams, id: "stop-teardown", directory: base.path)
    var stopOutcomes: [MacFileOutcome] = []
    autoPanel.show(.folderPick(pick), on: owner, stream: stopStream, folderImportSupported: true) { outcome, _ in stopOutcomes.append(outcome) }
    awaitUI("stop-teardown reached writeImport") { stopStateLock.withLock { stopWriteEntered } }
    autoPanel.cancelAll()
    awaitUI("teardown cancelAll settled") { !stopOutcomes.isEmpty && !autoPanel.isBusy }
    expect(stopOutcomes == [.cancelled] && bridge.finishCount(for: "stop-teardown") == 0 && bridge.wasReleased("stop-teardown"), "teardown cancelAll cancelled copy and released ticket")
}
func checkHelloAndLegacyDowngrade(in base: URL) throws {
    let rootScreen = #"{"route":"/","title":"Folder Legacy","actions":[{"id":"import-folder","label":"Import Folder","primary":true}]}"#
    let folderReq = #"{"id":"import-folder","folderPick":{"title":"Choose Folder","extensions":[".txt"],"maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":true}}"#
    do {
        let log = FolderWireLog()
        let bridge = MemoryMultiBridge()
        let streams = bridge.makeStreams(includeMultiImport: false)
        var pickerOpened = false
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input, raw: raw)
            switch input["kind"] as? String {
            case "hello":
                let ops = (input["hello"] as! [String: Any])["operations"] as! [String: [String]]
                expect(ops["files/v1"] == ["stream", "drop", "bookmarks"], "stream host without finishMultiImport omits multi-import and folder-import")
                return #"{"version":1,"connection":"no-multi","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks"]}}}"#
            case "open":
                return #"{"version":1,"instance":"nm-1","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").first(where: { $0["requestId"] as? String == req }) != nil { return #"{"version":1,"fileId":"nm-folder-1","response":{"version":1,"files":"# + folderReq + "}}" }
                return #"{"version":1,"response":{"version":1}}"#
            case "file-result":
                return #"{"version":1,"response":{"version":1}}"#
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        let panel = MacFilePanel(presentMultiple: { _, _, _ in pickerOpened = true })
        var hooks = MacWindowHooks()
        hooks.presentError = { _, _ in }
        let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, hooks: hooks)
        renderer.start(directory: base.path, title: "No Multi")
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        let split = host.contentViewController as! NSSplitViewController
        let content = split.splitViewItems[1].viewController as! MacPaneController
        awaitUI("no-multi root opened") {
            content.screen?.route == "/" && host.toolbar?.items.contains { $0.label == "Import Folder" } == true
        }
        let btn = host.toolbar!.items.first { $0.label == "Import Folder" }!
        expect(NSApp.sendAction(btn.action!, to: btn.target, from: btn), "trigger Import Folder without finishMultiImport")
        awaitUI("folderPick refused as unsupported without finishMultiImport") { !renderer.isBusy && log.matching("file-result").count == 1 }
        let status = (log.matching("file-result")[0]["fileResult"] as? [String: Any])?["status"] as? String
        expect(status == "unsupported" && !pickerOpened, "folderPick refused as unsupported without opening NSOpenPanel when finishMultiImport is nil")
    }
    let modes = ["named-folder-import-error", "requires-stream-error", "generic-files-error", "omitted-folder-import-in-contract", "contract-omitted", ]
    for mode in modes {
        let log = FolderWireLog()
        let bridge = MemoryMultiBridge()
        let streams = bridge.makeStreams(includeMultiImport: true)
        var pickerOpened = false
        let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/" }, command: { raw in
            let input = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! [String: Any]
            log.record(input, raw: raw)
            switch input["kind"] as? String {
            case "hello":
                let hello = input["hello"] as! [String: Any]
                let ops = hello["operations"] as! [String: [String]]
                let fileOps = ops["files/v1"] ?? []
                if log.matching("hello").count == 1 {
                    expect(fileOps == ["stream", "drop", "bookmarks", "multi-import", "folder-import"], "initial hello advertises folder-import alongside stream, drop, bookmarks, multi-import (" + mode + ")")
                }
                if mode == "omitted-folder-import-in-contract" {
                    return #"{"version":1,"connection":"legacy-fi","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks","multi-import"]}}}"#
                }
                if mode == "contract-omitted" { return #"{"version":1,"connection":"legacy-fi"}"# }
                if fileOps.contains("folder-import") {
                    switch mode {
                    case "named-folder-import-error":
                        return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation \"folder-import\" for capability \"files/v1\""}}"#
                    case "requires-stream-error":
                        return #"{"version":1,"error":{"code":"protocol","message":"nativeui: folder import requires streamed files"}}"#
                    case "generic-files-error":
                        return #"{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}"#
                    default:
                        expect(false, "unknown mode")
                    }
                }
                expect(fileOps == ["stream", "drop", "bookmarks", "multi-import"], "selective downgrade strips ONLY folder-import while preserving stream, drop, bookmarks, multi-import (" + mode + ")")
                expect(ops["clipboard/v1"] == ["read", "write", "read-image", "write-image", "read-files", "write-files"] && ops["open-url/v1"] == ["open"] &&
                       ops["sharing/v1"] == ["text", "files"] && ops["print/v1"] == ["pdf"], "selective folder-import downgrade preserves all other operations (" + mode + ")")
                return #"{"version":1,"connection":"legacy-fi","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks","multi-import"]}}}"#
            case "open":
                return #"{"version":1,"instance":"legacy-1","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").first(where: { $0["requestId"] as? String == req }) != nil { return #"{"version":1,"fileId":"legacy-fi-1","response":{"version":1,"files":"# + folderReq + "}}" }
                return #"{"version":1,"response":{"version":1}}"#
            case "file-result":
                return #"{"version":1,"response":{"version":1}}"#
            default:
                return #"{"version":1}"#
            }
        }, fileStreams: streams)
        let panel = MacFilePanel(presentMultiple: { _, _, _ in pickerOpened = true })
        var hooks = MacWindowHooks()
        hooks.presentError = { _, _ in }
        let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, hooks: hooks)
        renderer.start(directory: base.path, title: "Legacy " + mode)
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        let split = host.contentViewController as! NSSplitViewController
        let content = split.splitViewItems[1].viewController as! MacPaneController
        awaitUI("legacy folder-import downgrade opened root for " + mode) {
            content.screen?.route == "/" && host.toolbar?.items.contains { $0.label == "Import Folder" } == true
        }
        let expectedHellos = (mode == "omitted-folder-import-in-contract" || mode == "contract-omitted") ? 1 : 2
        expect(log.matching("hello").count == expectedHellos, "hello count for " + mode)
        let btn = host.toolbar!.items.first { $0.label == "Import Folder" }!
        expect(NSApp.sendAction(btn.action!, to: btn.target, from: btn), "trigger Import Folder on " + mode)
        awaitUI("folderPick refused as unsupported on " + mode) { !renderer.isBusy && log.matching("file-result").count == 1 }
        let status = (log.matching("file-result")[0]["fileResult"] as? [String: Any])?["status"] as? String
        expect(status == "unsupported" && !pickerOpened, "folderPick refused as unsupported without opening NSOpenPanel on " + mode)
    }
}
_ = NSApplication.shared
let rootDir = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
try checkFlatAndRecursive(in: rootDir)
try checkLimitsAndEmpty(in: rootDir)
try checkSecurity(in: rootDir)
try checkPanelLifecycleAndCancellation(in: rootDir)
try checkHelloAndLegacyDowngrade(in: rootDir)
`

const runtimeFolderImportDriver = `
import AppKit
func expect(_ condition: Bool, _ message: String) {
    if !condition {
        FileHandle.standardError.write(Data(("FAIL: " + message + "\n").utf8))
        exit(1)
    }
}
func awaitUI(_ message: String, _ condition: () -> Bool) {
    let deadline = Date().addingTimeInterval(15)
    while !condition() && Date() < deadline { RunLoop.current.run(until: Date().addingTimeInterval(0.01)) }
    expect(condition(), message)
}
final class RPCClient {
    private let lock = NSLock()
    func call(_ payload: [String: Any]) throws -> [String: Any] {
        try lock.withLock {
            var line = try JSONSerialization.data(withJSONObject: payload)
            line.append(0x0A)
            FileHandle.standardOutput.write(line)
            guard let responseLine = readLine(strippingNewline: true) else { throw NSError(domain: "RPC", code: 1, userInfo: [NSLocalizedDescriptionKey: "RPC pipe closed"]) }
            return try JSONSerialization.jsonObject(with: Data(responseLine.utf8)) as! [String: Any]
        }
    }
}
_ = NSApplication.shared
let dataDir = CommandLine.arguments[1]
let validFolderURL = URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true)
let symlinkFolderURL = URL(fileURLWithPath: CommandLine.arguments[3], isDirectory: true)
let rpc = RPCClient()
let streams = GofastrMacFileStreams(chunkSize: 32 << 10, beginImport: { id, dir, name, mediaType in
        let res = try rpc.call(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 1, userInfo: [NSLocalizedDescriptionKey: err]) }
    }, writeImport: { id, data in
        let res = try rpc.call(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 2, userInfo: [NSLocalizedDescriptionKey: err]) }
    }, finishImport: { id in
        let res = try rpc.call(["op": "finishImport", "id": id])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 3, userInfo: [NSLocalizedDescriptionKey: err]) }
    }, finishMultiImport: { id in
        let res = try rpc.call(["op": "finishMultiImport", "id": id])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 4, userInfo: [NSLocalizedDescriptionKey: err]) }
    }, readExport: { _ in Data() }, check: { id in
        let res = try rpc.call(["op": "check", "id": id])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 5, userInfo: [NSLocalizedDescriptionKey: err]) }
    }, cancel: { id in _ = try? rpc.call(["op": "cancel", "id": id]) }, release: { id in _ = try? rpc.call(["op": "release", "id": id]) })
let backend = GofastrMacBackend(start: { _ in }, stop: {}, root: { "/files" }, command: { raw in
        let res = try rpc.call(["op": "command", "raw": raw])
        if let err = res["error"] as? String { throw NSError(domain: "Runtime", code: 1, userInfo: [NSLocalizedDescriptionKey: err]) }
        return res["reply"] as! String
    }, fileStreams: streams)
var selectionQueue: [URL] = [validFolderURL, symlinkFolderURL]
var observedPanels = 0
let panel = MacFilePanel(presentMultiple: { sheet, _, done in
    observedPanels += 1
    if let openPanel = sheet as? NSOpenPanel {
        expect(openPanel.canChooseDirectories && !openPanel.canChooseFiles && !openPanel.allowsMultipleSelection && !openPanel.resolvesAliases && !openPanel.treatsFilePackagesAsDirectories,
               "end-to-end NSOpenPanel configured for bounded folder import")
    }
    let next = selectionQueue.removeFirst()
    done(.OK, [next])
})
var hooks = MacWindowHooks()
hooks.presentError = { _, _ in }
let renderer = GofastrMacRenderer(backend: backend, filePanel: panel, hooks: hooks)
renderer.start(directory: dataDir, title: "Folder E2E")
let host = NSApp.windows.first { $0.delegate === renderer }!
defer { host.orderOut(nil); renderer.stop() }
let split = host.contentViewController as! NSSplitViewController
let content = split.splitViewItems[1].viewController as! MacPaneController
func triggerAction(_ label: String) {
    awaitUI("toolbar item " + label) {
        !renderer.isBusy && host.toolbar?.items.contains(where: { $0.label == label }) == true
    }
    let item = host.toolbar!.items.first { $0.label == label }!
    expect(NSApp.sendAction(item.action!, to: item.target, from: item), "sendAction " + label)
}
awaitUI("opened /files") { content.screen?.route == "/files" }
func containsText(_ view: NSView, _ needle: String) -> Bool {
    if let field = view as? NSTextField, field.stringValue.contains(needle) { return true }
    for sub in view.subviews {
        if containsText(sub, needle) { return true }
    }
    return false
}
triggerAction("Import Folder")
awaitUI("valid folder import settled") { !renderer.isBusy && observedPanels == 1 && containsText(host.contentView!, "Imported 5 files") }
triggerAction("Import Folder")
awaitUI("symlink folder import settled") { !renderer.isBusy && observedPanels == 2 && containsText(host.contentView!, "File access failed") }
_ = try rpc.call(["op": "done"])
`
