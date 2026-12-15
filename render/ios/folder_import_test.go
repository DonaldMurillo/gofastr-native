package ios

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
)

func TestFolderImportSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrFolderImport.swift": {
			`Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)`,
			`Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)`,
			`Darwin.openat(dirFD, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)`,
			`fdopendir(dupFD)`,
			`Darwin.openat(leafDirFD, entry.leafName, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)`,
			`stream.coordinateRead(at: targetURL)`,
			`fgetxattr(fd, "com.apple.FinderInfo",`,
			`static func entryResourceFlags(path: String, isDirectory: Bool) throws`,
			`UIDocumentPickerViewController(forOpeningContentTypes: [.folder])`,
			`picker.allowsMultipleSelection = false`,
			`static func contractSupportsFolderImport(`,
			`precondition(!Thread.isMainThread)`,
			`stream.finishMultiImport()`,
		},
		"GofastrFileStreams.swift": {
			`struct DescriptorSnapshot: Equatable`,
			`st.st_mtimespec.tv_sec`,
			`st.st_ctimespec.tv_sec`,
			`func checkTransferActive() throws`,
			`DescriptorSnapshot(stat: afterStat) == baseline`,
		},
		"GofastrFiles.swift": {
			`struct MobileFolderPick: Decodable, Equatable`,
			`let folderPick: MobileFolderPick?`,
			`var isFolderPick: Bool { folderPick != nil }`,
		},
		"GofastrForeground.swift": {
			`var folderPickerPresenter: MobileFolderPickerPresenting?`,
			`folderImportSupported: Bool = false`,
			`if let folderPick = model.folderPick`,
			`MobileFolderImportTask(`,
		},
		"GofastrNative.swift": {
			`if backend.fileStreams != nil { operations["files/v1"] = ["stream", "multi-import", "bookmarks", "folder-import"] }`,
			`var supportsFolderImport: Bool { folderImportEnabled && backend.fileStreams != nil }`,
			`MobileFolderImport.contractSupportsFolderImport(`,
			`if files.isFolderPick && !host.supportsFolderImport`,
			`if files.isFolderPick && !admittedAction`,
			`folderImportSupported: host.supportsFolderImport`,
		},
		"GofastrComponents.swift": {
			`nativeui: folder import requires streamed files`,
			`removeOperations(["folder-import"], for: "files/v1")`,
		},
	}, "%s lost a folder-import contract")
}

func TestFolderImportUIKitSimulatorZeroWarnings(t *testing.T) {
	requireSwift(t)
	// Strict -warnings-as-errors typecheck on standalone Foundation folder-import sources (macOS SDK).
	macDir := t.TempDir()
	macArgs := []string{"--sdk", "macosx", "swiftc", "-parse-as-library", "-typecheck", "-warnings-as-errors",
		"-module-cache-path", sharedSwiftModuleCache(t, "macosx", macDir)}
	macArgs = append(macArgs, swiftSources(t, macDir, Sources,
		"GofastrComponents.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrFolderImport.swift",
	)...)
	requireXcrun(t, "iOS folder-import Foundation sources failed macOS -warnings-as-errors typecheck", macArgs...)

	// Full UIKit renderer typecheck under iOS Simulator SDK with zero warnings in touched/new files.
	fullDir := t.TempDir()
	fullArgs := uikitSimulatorArguments(t, fullDir, "-parse-as-library", "-typecheck")
	fullArgs = append(fullArgs, swiftDirectorySources(t, fullDir, Sources)...)
	output, err := exec.CommandContext(t.Context(), "xcrun", fullArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("UIKit renderer with folder import failed simulator typecheck: %v\n%s", err, output)
	}
	watched := []string{
		"GofastrFolderImport.swift",
		"GofastrFiles.swift",
		"GofastrFileStreams.swift",
		"GofastrForeground.swift",
		"GofastrNative.swift",
		"GofastrComponents.swift",
	}
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, "warning:") {
			continue
		}
		for _, file := range watched {
			if strings.Contains(line, file) {
				t.Fatalf("unexpected Swift warning in %s:\n%s", file, line)
			}
		}
	}
}

func TestFolderImportSwiftPolicyAndHardening(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	workRoot := filepath.Join(directory, "work")
	if err := os.MkdirAll(workRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	// Restore permissions on every directory/file before t.TempDir cleanup even if a check fails.
	t.Cleanup(func() {
		_ = filepath.WalkDir(workRoot, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				_ = os.Chmod(path, 0o700)
				return nil
			}
			if d.IsDir() {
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
		"folder import policy or security hardening regression",
		sources, []string{workRoot})
}

func TestFolderImportUIKitCatalystEndToEnd(t *testing.T) {
	ctx := t.Context()
	scratchRoot := t.TempDir()
	fixturesRoot := t.TempDir()

	// Build flat + recursive test folder trees with multi-chunk (>32 KiB) content and a 0-byte file.
	flatDir := filepath.Join(fixturesRoot, "flat")
	if err := os.MkdirAll(filepath.Join(flatDir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	bigPayload := bytes.Repeat([]byte("gofastr-uikit-folder-import-chunk-"), 1200) // ~40.8 KiB (>32 KiB chunk)
	for rel, content := range map[string][]byte{
		"b.txt":           []byte("beta"),
		"a.TXT":           bigPayload,
		"skip.bin":        []byte("ignored"),
		"nested/deep.txt": []byte("ignored-in-flat"),
	} {
		if err := os.WriteFile(filepath.Join(flatDir, rel), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	recDir := filepath.Join(fixturesRoot, "recursive")
	for rel, content := range map[string][]byte{
		"root.txt":                    []byte("root"),
		"empty.txt":                   {},
		"d1/d2/d3/d4/at-depth-4.txt":  []byte("depth4"),
		"d1/d2/d3/d4/d5/too-deep.txt": []byte("depth5-skipped"),
		"alpha/note.md":               []byte("markdown"),
		"alpha/ignore.png":            []byte("binary"),
		"Pkg.rtfd/TXT.rtf":            []byte("package-ignored"),
	} {
		full := filepath.Join(recDir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	type importedEntry struct {
		name      string
		mediaType string
		data      []byte
	}
	var mu sync.Mutex
	var receivedBatches [][]importedEntry
	var activeTransferIDs []string
	var writeChunks int
	var rawWireMessages []string

	flatPick := &files.FolderPick{
		Title:         "Import flat folder",
		Extensions:    []string{".txt"},
		MaxFiles:      4,
		MaxBytes:      128 << 10,
		MaxTotalBytes: 256 << 10,
		Recursive:     false,
	}
	recPick := &files.FolderPick{
		Title:         "Import recursive folder",
		Extensions:    []string{".txt", ".md"},
		MaxFiles:      8,
		MaxBytes:      64 << 10,
		MaxTotalBytes: 128 << 10,
		Recursive:     true,
	}

	collectHandles := func(res nativeui.FileResult) ([]importedEntry, error) {
		var batch []importedEntry
		for _, handle := range res.Handles {
			rc, err := handle.Open()
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				return nil, err
			}
			info := handle.Info()
			handle.Close()
			batch = append(batch, importedEntry{name: info.Name, mediaType: info.MediaType, data: data})
		}
		return batch, nil
	}

	app, err := nativeui.New("/files", nativeui.Route{
		Path: "/files",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Files",
				Text:  "Folder import",
				Actions: []nativeui.Action{
					{ID: "pick-flat", Label: "Pick flat"},
					{ID: "pick-rec", Label: "Pick recursive"},
				},
			}, nil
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
				batch, err := collectHandles(res)
				if err != nil {
					return nativeui.Result{}, err
				}
				mu.Lock()
				receivedBatches = append(receivedBatches, batch)
				mu.Unlock()
				return nativeui.Result{Announcement: "Imported flat folder"}, nil
			},
			"rec": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				batch, err := collectHandles(res)
				if err != nil {
					return nativeui.Result{}, err
				}
				mu.Lock()
				receivedBatches = append(receivedBatches, batch)
				mu.Unlock()
				return nativeui.Result{Announcement: "Imported recursive folder"}, nil
			},
		},
	}, nativeui.Route{
		Path: "/protected",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:      "Protected",
				Text:       "Protected folder",
				Protection: &nativeui.ScreenProtection{LockRoute: "/files"},
				Actions:    []nativeui.Action{{ID: "pick-flat", Label: "Pick flat"}},
			}, nil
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
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	handler := func(line string) (string, error) {
		if strings.HasPrefix(line, "STREAM:") {
			var req struct {
				Op        string `json:"op"`
				ID        string `json:"id"`
				Name      string `json:"name"`
				MediaType string `json:"mediaType"`
				Data      string `json:"data"`
			}
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "STREAM:")), &req); err != nil {
				return "", err
			}
			var callErr error
			switch req.Op {
			case "beginImport":
				mu.Lock()
				activeTransferIDs = append(activeTransferIDs, req.ID)
				mu.Unlock()
				callErr = iosfilebind.BeginImport(req.ID, scratchRoot, req.Name, req.MediaType)
			case "writeImport":
				raw, err := base64.StdEncoding.DecodeString(req.Data)
				if err != nil {
					callErr = err
				} else {
					mu.Lock()
					writeChunks++
					mu.Unlock()
					callErr = iosfilebind.WriteImport(req.ID, raw)
				}
			case "finishImport":
				callErr = iosfilebind.FinishImport(req.ID)
			case "finishMultiImport":
				callErr = iosfilebind.FinishMultiImport(req.ID)
			case "check":
				callErr = iosfilebind.Check(req.ID)
			case "cancel":
				iosfilebind.Cancel(req.ID)
			case "release":
				iosfilebind.Release(req.ID)
			}
			if callErr != nil {
				out, _ := json.Marshal(map[string]string{"error": callErr.Error()})
				return string(out), nil
			}
			return "{}", nil
		}

		legacy := false
		raw := line
		if strings.HasPrefix(line, "LEGACY:") {
			legacy = true
			raw = strings.TrimPrefix(line, "LEGACY:")
		}
		mu.Lock()
		rawWireMessages = append(rawWireMessages, raw)
		mu.Unlock()

		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(raw), &cmd); err != nil {
			return "", err
		}
		if legacy && cmd.Kind == "hello" && cmd.Hello != nil {
			if slices.Contains(cmd.Hello.Operations[nativeui.CapabilityFiles], nativeui.FileFolderImportOperation) {
				out, _ := json.Marshal(nativeui.Reply{
					Version: nativeui.ProtocolVersion,
					Error:   &nativeui.ActionError{Code: "protocol", Message: `nativeui: invalid operation "folder-import" for capability "files/v1"`},
				})
				return string(out), nil
			}
		}
		reply := rt.Handle(ctx, cmd)
		out, err := json.Marshal(reply)
		return string(out), err
	}

	runUIKitCatalystCommandChecks(t, folderImportCatalystHarness, handler, flatDir, recDir, scratchRoot)

	mu.Lock()
	defer mu.Unlock()
	if len(receivedBatches) != 2 {
		t.Fatalf("expected 2 settled folder batches (flat + recursive), got %d", len(receivedBatches))
	}

	// Verify flat batch: sorted UTF-8 order (a.TXT, b.txt), exact multi-chunk bytes.
	flatBatch := receivedBatches[0]
	if len(flatBatch) != 2 || flatBatch[0].name != "a.TXT" || flatBatch[1].name != "b.txt" {
		t.Fatalf("flat batch names = %v", flatBatch)
	}
	if !bytes.Equal(flatBatch[0].data, bigPayload) || string(flatBatch[1].data) != "beta" {
		t.Fatalf("flat batch content mismatch (len0=%d, data1=%q)", len(flatBatch[0].data), flatBatch[1].data)
	}

	// Verify recursive batch: sorted UTF-8 order, depth-4 included, depth-5 skipped, package skipped, 0-byte preserved.
	recBatch := receivedBatches[1]
	wantRecNames := []string{"alpha/note.md", "d1/d2/d3/d4/at-depth-4.txt", "empty.txt", "root.txt"}
	var gotRecNames []string
	for _, item := range recBatch {
		gotRecNames = append(gotRecNames, item.name)
	}
	if !slices.Equal(gotRecNames, wantRecNames) {
		t.Fatalf("recursive batch names = %v, want %v", gotRecNames, wantRecNames)
	}
	if string(recBatch[0].data) != "markdown" || string(recBatch[1].data) != "depth4" ||
		len(recBatch[2].data) != 0 || string(recBatch[3].data) != "root" {
		t.Fatalf("recursive batch payload mismatch: %+v", recBatch)
	}
	if writeChunks < 2 {
		t.Fatalf("expected multi-chunk writes for >32 KiB file, got %d", writeChunks)
	}

	// Verify zero OS paths ever appeared on any JSON wire message.
	for _, msg := range rawWireMessages {
		if strings.Contains(msg, fixturesRoot) || strings.Contains(msg, scratchRoot) {
			t.Fatalf("OS path leaked onto JSON wire message: %s", msg)
		}
	}

	// Verify every transfer ticket was settled or released and zero scratch files remain.
	for _, id := range activeTransferIDs {
		if iosfilebind.Check(id) == nil {
			t.Fatalf("leaked active filebridge transfer %q", id)
		}
	}
	entries, err := os.ReadDir(scratchRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("leaked %d scratch file(s) in scratchRoot: %v", len(entries), entries)
	}
}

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

    init(chunkSize: Int = 16) {
        self.chunkSize = chunkSize
    }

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
        lock.withLock {
            openFile[id] != nil || !(staged[id] ?? []).isEmpty
        }
    }

    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(
            chunkSize: chunkSize,
            beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else {
                        throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"])
                    }
                    guard openFile[id] == nil else { throw MobileFileAccess.Failure.invalid }
                    openFile[id] = (name, mediaType, Data())
                }
            },
            writeImport: { [self] id, data in
                let (name, count): (String, Int) = try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else {
                        throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"])
                    }
                    guard var current = openFile[id] else { throw MobileFileAccess.Failure.invalid }
                    guard !data.isEmpty, data.count <= chunkSize else { throw MobileFileAccess.Failure.invalid }
                    current.data.append(data)
                    openFile[id] = current
                    return (current.name, current.data.count)
                }
                onWrite?(id, name, count)
            },
            finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else {
                        throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"])
                    }
                    guard let current = openFile.removeValue(forKey: id) else { throw MobileFileAccess.Failure.invalid }
                    var list = staged[id] ?? []
                    list.append(ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data))
                    staged[id] = list
                }
            },
            finishMultiImport: { [self] id in
                onBeforeFinishMulti?(id)
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else {
                        throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"])
                    }
                    guard openFile[id] == nil, let list = staged.removeValue(forKey: id), !list.isEmpty else {
                        throw MobileFileAccess.Failure.invalid
                    }
                    committed[id] = list
                }
            },
            readExport: { _ in Data() },
            check: { [self] id in
                try lock.withLock {
                    guard !cancelled.contains(id), !released.contains(id) else {
                        throw NSError(domain: "go", code: 1, userInfo: [NSLocalizedDescriptionKey: "cancelled"])
                    }
                }
            },
            cancel: { [self] id in
                lock.withLock { _ = cancelled.insert(id) }
            },
            release: { [self] id in
                lock.withLock {
                    _ = released.insert(id)
                    openFile.removeValue(forKey: id)
                    staged.removeValue(forKey: id)
                }
            }
        )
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
        reader { [weak self] in
            self?.reacquired.signal()
        }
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

private func runTransferOffMain(
    _ rootURL: URL,
    pick: MobileFolderPick,
    bridge: MockFolderBridge,
    id: String,
    scratchDir: String,
    scope: FolderScopeSpy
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
        // 1. JSON decoding of MobileFolderPick (omitted recursive -> false; explicit bool; strict invalid rejection).
        let omittedJSON = #"{"title":"Notes","extensions":[".txt"],"maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096}"#
        let decodedOmitted = try? JSONDecoder().decode(MobileFolderPick.self, from: Data(omittedJSON.utf8))
        expect(decodedOmitted != nil && decodedOmitted!.recursive == false && decodedOmitted!.isValid,
               "omitted recursive decodes to false and validates")

        let recJSON = #"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":true}"#
        let decodedRec = try? JSONDecoder().decode(MobileFolderPick.self, from: Data(recJSON.utf8))
        expect(decodedRec != nil && decodedRec!.recursive == true && decodedRec!.isValid,
               "explicit recursive true decodes and validates")

        for badJSON in [
            #"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":"true"}"#,
            #"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":1}"#,
            #"{"title":"Notes","maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":null}"#,
        ] {
            let decoded = try? JSONDecoder().decode(MobileFolderPick.self, from: Data(badJSON.utf8))
            expect(decoded == nil, "strict decoder rejected invalid recursive JSON: \(badJSON)")
        }

        // 2. Policy validation bounds.
        let validPick = MobileFolderPick(title: "Choose", extensions: [".txt"], maxFiles: 4, maxBytes: 16, maxTotalBytes: 32, recursive: true)
        expect(validPick.isValid, "valid folder pick accepted")
        for invalid in [
            MobileFolderPick(title: "", maxFiles: 1, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "   ", maxFiles: 1, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: String(repeating: "a", count: 201), maxFiles: 1, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "bad\ntitle", maxFiles: 1, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "Choose", maxFiles: 0, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "Choose", maxFiles: 33, maxBytes: 1, maxTotalBytes: 1),
            MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: 0, maxTotalBytes: 1),
            MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: MobileFolderPick.maxFolderFileBytes + 1, maxTotalBytes: MobileFolderPick.maxFolderTotalBytes),
            MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: 16, maxTotalBytes: 8),
            MobileFolderPick(title: "Choose", maxFiles: 1, maxBytes: 16, maxTotalBytes: MobileFolderPick.maxFolderTotalBytes + 1),
            MobileFolderPick(title: "Choose", extensions: [".TXT"], maxFiles: 1, maxBytes: 16, maxTotalBytes: 16),
            MobileFolderPick(title: "Choose", extensions: ["txt"], maxFiles: 1, maxBytes: 16, maxTotalBytes: 16),
        ] {
            expect(!invalid.isValid, "invalid folder pick rejected: \(invalid)")
        }

        // 3. MobileFiles mutual exclusion.
        let solo = MobileFiles(id: "f", folderPick: validPick)
        expect(solo.isValid && solo.isFolderPick && solo.isStream && solo.usesStreamBridge, "solo folderPick is valid stream")
        let combined = MobileFiles(
            id: "f",
            multiPick: MobileMultiPick(title: "M", extensions: nil, maxFiles: 1, maxBytes: 8, maxTotalBytes: 8),
            folderPick: validPick
        )
        expect(!combined.isValid, "combined multiPick + folderPick rejected")

        // 4. MobileHelloNegotiation selective legacy downgrade.
        let caps = ["navigation/v1": "available", "editor/v1": "available", "files/v1": "available", "network/v1": "available"]
        let ops = [
            "files/v1": ["stream", "multi-import", "bookmarks", "folder-import"],
            "network/v1": ["status"],
        ]
        var offer = MobileHelloNegotiation(capabilities: caps, operations: ops)
        expect(MobileFolderImport.contractSupportsFolderImport(capabilities: caps, operations: offer.operations, advertised: true),
               "advertised contract supports folder-import")

        // Explicit folder-import error strips ONLY folder-import.
        let explicitNext = offer.retry(protocolError: #"nativeui: invalid operation "folder-import" for capability "files/v1""#)!
        expect(explicitNext.operations["files/v1"] == ["stream", "multi-import", "bookmarks"],
               "explicit rejection stripped only folder-import")
        expect(explicitNext.operations["network/v1"] == ["status"], "unrelated ops preserved")
        expect(!MobileFolderImport.contractSupportsFolderImport(capabilities: caps, operations: explicitNext.operations, advertised: false),
               "downgraded contract disables folder-import")

        let reqStreamNext = offer.retry(protocolError: "nativeui: folder import requires streamed files")!
        expect(reqStreamNext.operations["files/v1"] == ["stream", "multi-import", "bookmarks"],
               "stream requirement error stripped only folder-import")

        // Generic files/v1 rejection steps down folder-import -> bookmarks -> multi-import -> stream.
        offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
        expect(offer.operations["files/v1"] == ["stream", "multi-import", "bookmarks"], "step 1 strips folder-import")
        offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
        expect(offer.operations["files/v1"] == ["stream", "multi-import"], "step 2 strips bookmarks")
        offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
        expect(offer.operations["files/v1"] == ["stream"], "step 3 strips multi-import")
        expect(offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#) == nil, "step 4 terminates")

        // Contract support requires files/v1 == available, stream, folder-import, and advertised == true.
        expect(!MobileFolderImport.contractSupportsFolderImport(capabilities: ["files/v1": "fallback"], operations: ops, advertised: true),
               "fallback files/v1 cannot support folder-import")
        expect(!MobileFolderImport.contractSupportsFolderImport(capabilities: caps, operations: ["files/v1": ["folder-import"]], advertised: true),
               "folder-import without stream rejected")
    }

    static func testTraversalAndBudgets(in root: URL, scratch: String) throws {
        let bridge = MockFolderBridge(chunkSize: 16)
        let scope = FolderScopeSpy()

        // 1. Flat mode ignores subdirectories, filters case-insensitively, sorts UTF-8.
        let flatRoot = root.appendingPathComponent("flat-tree", isDirectory: true)
        try writeTree(flatRoot, [
            "z.txt": Data("zeta".utf8),
            "A.TXT": Data("alpha-upper".utf8),
            ".txt": Data("dotfile".utf8),
            "ignore.bin": Data("skip".utf8),
            "sub/nested.txt": Data("ignored".utf8),
        ])
        let flatPick = MobileFolderPick(title: "Flat", extensions: [".txt"], maxFiles: 4, maxBytes: 64, maxTotalBytes: 128, recursive: false)
        expect(runTransferOffMain(flatRoot, pick: flatPick, bridge: bridge, id: "flat-1", scratchDir: scratch, scope: scope) == .completed,
               "flat import succeeds")
        let flatItems = bridge.committedItems(for: "flat-1") ?? []
        expect(flatItems.map(\.name) == [".txt", "A.TXT", "z.txt"], "flat UTF-8 order: \(flatItems.map(\.name))")
        scope.assertBalanced("flat-1")

        // 2. Recursive mode respects MaxFolderDepth == 4 (depth 4 included, depth 5 skipped cleanly).
        let recRoot = root.appendingPathComponent("rec-tree", isDirectory: true)
        try writeTree(recRoot, [
            "top.txt": Data("0".utf8),
            "a/b/c/d/depth4.txt": Data("4".utf8),
            "a/b/c/d/e/depth5.txt": Data("5-skipped".utf8),
        ])
        let recPick = MobileFolderPick(title: "Rec", extensions: [".txt"], maxFiles: 8, maxBytes: 64, maxTotalBytes: 128, recursive: true)
        expect(runTransferOffMain(recRoot, pick: recPick, bridge: bridge, id: "rec-depth", scratchDir: scratch, scope: scope) == .completed,
               "recursive depth-4 import succeeds")
        let recItems = bridge.committedItems(for: "rec-depth") ?? []
        expect(recItems.map(\.name) == ["a/b/c/d/depth4.txt", "top.txt"], "depth 4 included and depth 5 skipped: \(recItems.map(\.name))")
        scope.assertBalanced("rec-depth")

        // 3. Zero-byte file succeeds even when remainingTotal == 0.
        let zeroRoot = root.appendingPathComponent("zero-budget", isDirectory: true)
        try writeTree(zeroRoot, [
            "a.txt": Data("12345".utf8),
            "empty.txt": Data(),
        ])
        let exactPick = MobileFolderPick(title: "Exact", extensions: [".txt"], maxFiles: 2, maxBytes: 5, maxTotalBytes: 5, recursive: false)
        expect(runTransferOffMain(zeroRoot, pick: exactPick, bridge: bridge, id: "zero-exact", scratchDir: scratch, scope: scope) == .completed,
               "zero-byte file succeeds when remainingTotal == 0")
        let zeroItems = bridge.committedItems(for: "zero-exact") ?? []
        expect(zeroItems.map(\.name) == ["a.txt", "empty.txt"] && zeroItems[1].data.isEmpty, "zero-byte payload preserved")
        scope.assertBalanced("zero-exact")

        // 4. Empty folder and no-matching-extension folder fail whole batch.
        let emptyRoot = root.appendingPathComponent("empty-dir", isDirectory: true)
        try FileManager.default.createDirectory(at: emptyRoot, withIntermediateDirectories: true)
        expect(runTransferOffMain(emptyRoot, pick: flatPick, bridge: bridge, id: "empty-1", scratchDir: scratch, scope: scope) == .failed,
               "empty folder fails")
        expect(bridge.committedItems(for: "empty-1") == nil && bridge.wasReleased("empty-1"), "empty folder released")

        let noMatchRoot = root.appendingPathComponent("no-match", isDirectory: true)
        try writeTree(noMatchRoot, ["a.bin": Data("bin".utf8)])
        expect(runTransferOffMain(noMatchRoot, pick: flatPick, bridge: bridge, id: "nomatch-1", scratchDir: scratch, scope: scope) == .failed,
               "no-match folder fails")
        expect(bridge.committedItems(for: "nomatch-1") == nil && bridge.wasReleased("nomatch-1"), "no-match released")

        // 5. Count cap, per-file cap, and combined total cap fail whole batch.
        let capRoot = root.appendingPathComponent("caps", isDirectory: true)
        try writeTree(capRoot, [
            "1.txt": Data("123456".utf8),
            "2.txt": Data("123456".utf8),
            "3.txt": Data("123456".utf8),
        ])
        let countCapPick = MobileFolderPick(title: "Count", extensions: [".txt"], maxFiles: 2, maxBytes: 16, maxTotalBytes: 64)
        expect(runTransferOffMain(capRoot, pick: countCapPick, bridge: bridge, id: "cap-count", scratchDir: scratch, scope: scope) == .failed,
               "count cap fails")
        expect(bridge.committedItems(for: "cap-count") == nil && bridge.wasReleased("cap-count"), "count cap released")

        let fileCapPick = MobileFolderPick(title: "File", extensions: [".txt"], maxFiles: 4, maxBytes: 4, maxTotalBytes: 64)
        expect(runTransferOffMain(capRoot, pick: fileCapPick, bridge: bridge, id: "cap-file", scratchDir: scratch, scope: scope) == .failed,
               "per-file cap fails")
        expect(bridge.committedItems(for: "cap-file") == nil && bridge.wasReleased("cap-file"), "per-file cap released")

        let totalCapPick = MobileFolderPick(title: "Total", extensions: [".txt"], maxFiles: 4, maxBytes: 10, maxTotalBytes: 12)
        expect(runTransferOffMain(capRoot, pick: totalCapPick, bridge: bridge, id: "cap-total", scratchDir: scratch, scope: scope) == .failed,
               "total cap fails")
        expect(bridge.committedItems(for: "cap-total") == nil && bridge.wasReleased("cap-total"), "total cap released")

        // 6. > 8192 entries scan cap fails batch cleanly.
        let hugeRoot = root.appendingPathComponent("huge-scan", isDirectory: true)
        try FileManager.default.createDirectory(at: hugeRoot, withIntermediateDirectories: true)
        for idx in 0...MobileFolderImport.maxEntriesVisited {
            let entryPath = hugeRoot.appendingPathComponent("f\(idx).bin").path
            let fd = Darwin.open(entryPath, O_CREAT | O_WRONLY | O_TRUNC, 0o600)
            expect(fd >= 0, "create huge scan file \(idx)")
            Darwin.close(fd)
        }
        expect(runTransferOffMain(hugeRoot, pick: flatPick, bridge: bridge, id: "cap-scan", scratchDir: scratch, scope: scope) == .failed,
               ">8192 scan cap fails batch")
        expect(bridge.committedItems(for: "cap-scan") == nil && bridge.wasReleased("cap-scan"), "scan cap released")
        scope.assertBalanced("traversal-end")
    }

    static func testSecurityHardening(in root: URL, scratch: String) throws {
        let bridge = MockFolderBridge(chunkSize: 8)
        let scope = FolderScopeSpy()
        let pick = MobileFolderPick(title: "Secure", extensions: [".txt"], maxFiles: 8, maxBytes: 1024, maxTotalBytes: 4096, recursive: true)

        let outside = root.appendingPathComponent("outside", isDirectory: true)
        try writeTree(outside, ["secret.txt": Data("secret".utf8)])

        // 1. Symlinked root refused.
        let rootLink = root.appendingPathComponent("linked-root")
        try FileManager.default.createSymbolicLink(at: rootLink, withDestinationURL: outside)
        expect(runTransferOffMain(rootLink, pick: pick, bridge: bridge, id: "sec-root-link", scratchDir: scratch, scope: scope) == .failed,
               "symlinked root refused")

        // 2. Symlinked file inside folder refused.
        let fileLinkRoot = root.appendingPathComponent("file-link-root", isDirectory: true)
        try writeTree(fileLinkRoot, ["ok.txt": Data("ok".utf8)])
        try FileManager.default.createSymbolicLink(
            at: fileLinkRoot.appendingPathComponent("leak.txt"),
            withDestinationURL: outside.appendingPathComponent("secret.txt")
        )
        expect(runTransferOffMain(fileLinkRoot, pick: pick, bridge: bridge, id: "sec-file-link", scratchDir: scratch, scope: scope) == .failed,
               "symlinked file refused")
        expect(bridge.committedItems(for: "sec-file-link") == nil && bridge.wasReleased("sec-file-link"), "symlinked file released")

        // 3. Symlinked subdirectory inside folder refused.
        let dirLinkRoot = root.appendingPathComponent("dir-link-root", isDirectory: true)
        try writeTree(dirLinkRoot, ["ok.txt": Data("ok".utf8)])
        try FileManager.default.createSymbolicLink(at: dirLinkRoot.appendingPathComponent("linked-sub"), withDestinationURL: outside)
        expect(runTransferOffMain(dirLinkRoot, pick: pick, bridge: bridge, id: "sec-dir-link", scratchDir: scratch, scope: scope) == .failed,
               "symlinked subdirectory refused")

        // 4. 0111 execute-only ancestor works via O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC.
        let execAncestor = root.appendingPathComponent("exec-0111", isDirectory: true)
        let insideExec = execAncestor.appendingPathComponent("selected", isDirectory: true)
        try writeTree(insideExec, ["sub/note.txt": Data("via-0111".utf8)])
        try FileManager.default.setAttributes([.posixPermissions: 0o111], ofItemAtPath: execAncestor.path)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execAncestor.path) }
        let execStatus = runTransferOffMain(insideExec, pick: pick, bridge: bridge, id: "sec-0111", scratchDir: scratch, scope: scope)
        try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execAncestor.path)
        expect(execStatus == .completed, "0111 execute-only ancestor succeeds")
        let execItems = bridge.committedItems(for: "sec-0111") ?? []
        expect(execItems.map(\.name) == ["sub/note.txt"] && execItems[0].data == Data("via-0111".utf8),
               "0111 ancestor imported expected bytes")

        // 5. 0000 unreadable file reports .denied and discards earlier staged files.
        let deniedRoot = root.appendingPathComponent("denied-0000", isDirectory: true)
        try writeTree(deniedRoot, ["a.txt": Data("ok".utf8), "b.txt": Data("secret".utf8)])
        let unreadable = deniedRoot.appendingPathComponent("b.txt")
        try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: unreadable.path)
        defer { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path) }
        let deniedStatus = runTransferOffMain(deniedRoot, pick: pick, bridge: bridge, id: "sec-0000", scratchDir: scratch, scope: scope)
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path)
        expect(deniedStatus == .denied, "0000 unreadable file reports .denied, got \(deniedStatus)")
        expect(bridge.committedItems(for: "sec-0000") == nil && bridge.wasReleased("sec-0000") && !bridge.hasStaged("sec-0000"),
               "denied file rolled back earlier staged file")

        // 6. Package bundles (.rtfd, .bundle): root refused, nested skipped cleanly.
        let rootPkg = root.appendingPathComponent("RootDoc.rtfd", isDirectory: true)
        try writeTree(rootPkg, ["inside.txt": Data("pkg-secret".utf8)])
        expect(runTransferOffMain(rootPkg, pick: pick, bridge: bridge, id: "sec-root-pkg", scratchDir: scratch, scope: scope) == .failed,
               "package root refused")

        let nestedPkgParent = root.appendingPathComponent("nested-pkg-parent", isDirectory: true)
        try writeTree(nestedPkgParent, [
            "visible.txt": Data("ok".utf8),
            "Nested.rtfd/inside.txt": Data("no".utf8),
            "Sub.bundle/inside.txt": Data("no".utf8),
        ])
        expect(runTransferOffMain(nestedPkgParent, pick: pick, bridge: bridge, id: "sec-nested-pkg", scratchDir: scratch, scope: scope) == .completed,
               "folder with nested package imports regular files without descending")
        let pkgItems = bridge.committedItems(for: "sec-nested-pkg") ?? []
        expect(pkgItems.map(\.name) == ["visible.txt"], "nested packages skipped: \(pkgItems.map(\.name))")

        // 7. entryResourceFlags fails closed on missing path (never returns (false, false)).
        var flagsThrew = false
        do {
            _ = try MobileFolderImport.entryResourceFlags(path: root.appendingPathComponent("does-not-exist").path, isDirectory: false)
        } catch {
            flagsThrew = true
        }
        expect(flagsThrew, "entryResourceFlags fails closed on error")

        // 8. Finder alias rejected in scan AND via verifyRegularFileDescriptor TOCTOU check.
        let aliasRoot = root.appendingPathComponent("alias-root", isDirectory: true)
        try writeTree(aliasRoot, ["ok.txt": Data("ok".utf8)])
        let aliasURL = aliasRoot.appendingPathComponent("alias.txt")
        let aliasData = try outside.appendingPathComponent("secret.txt").bookmarkData(
            options: .suitableForBookmarkFile,
            includingResourceValuesForKeys: nil,
            relativeTo: nil
        )
        try URL.writeBookmarkData(aliasData, to: aliasURL)
        expect(runTransferOffMain(aliasRoot, pick: pick, bridge: bridge, id: "sec-alias", scratchDir: scratch, scope: scope) == .failed,
               "Finder alias refused in scan")

        // Direct verifyRegularFileDescriptor test with kIsAlias FinderInfo xattr (simulating TOCTOU swap).
        let xattrAliasFile = root.appendingPathComponent("xattr-alias.txt")
        try Data("plain".utf8).write(to: xattrAliasFile)
        var finderInfo = [UInt8](repeating: 0, count: 32)
        finderInfo[8] = 0x80 // kIsAlias high byte (0x8000)
        finderInfo[9] = 0x00
        let setRes = finderInfo.withUnsafeBytes { raw -> Int32 in
            setxattr(xattrAliasFile.path, "com.apple.FinderInfo", raw.baseAddress, raw.count, 0, 0)
        }
        expect(setRes == 0, "set FinderInfo kIsAlias xattr")
        let aliasFD = Darwin.open(xattrAliasFile.path, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)
        expect(aliasFD >= 0, "opened xattr alias file")
        defer { Darwin.close(aliasFD) }
        var aliasFDRejected = false
        do {
            try MobileFolderImport.verifyRegularFileDescriptor(aliasFD)
        } catch {
            aliasFDRejected = true
        }
        expect(aliasFDRejected, "verifyRegularFileDescriptor rejects kIsAlias FinderInfo xattr")

        // 9. FIFO refused without blocking.
        let fifoRoot = root.appendingPathComponent("fifo-root", isDirectory: true)
        try writeTree(fifoRoot, ["ok.txt": Data("ok".utf8)])
        expect(mkfifo(fifoRoot.appendingPathComponent("pipe.txt").path, 0o600) == 0, "created test FIFO")
        expect(runTransferOffMain(fifoRoot, pick: pick, bridge: bridge, id: "sec-fifo", scratchDir: scratch, scope: scope) == .failed,
               "FIFO refused without blocking")

        // 10. Mid-copy growth fails and discards batch.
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
        expect(runTransferOffMain(growthRoot, pick: pick, bridge: bridge, id: "sec-growth", scratchDir: scratch, scope: scope) == .failed,
               "mid-copy growth rejected")
        expect(grewOnce && bridge.committedItems(for: "sec-growth") == nil && bridge.wasReleased("sec-growth") && !bridge.hasStaged("sec-growth"),
               "mid-copy growth rolled back whole batch")

        // 11. Mid-copy same-size in-place overwrite fails post-EOF fstat check and rolls back whole batch.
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
                    _ = replacement.withUnsafeBytes { raw in
                        pwrite(fd, raw.baseAddress!, raw.count, 0)
                    }
                    // Bump mtime explicitly by +2s so same-tick filesystems always observe modification.
                    var st = stat()
                    if fstat(fd, &st) == 0 {
                        var times = [
                            timespec(tv_sec: st.st_atimespec.tv_sec, tv_nsec: st.st_atimespec.tv_nsec),
                            timespec(tv_sec: st.st_mtimespec.tv_sec + 2, tv_nsec: st.st_mtimespec.tv_nsec),
                        ]
                        _ = futimens(fd, &times)
                    }
                    Darwin.close(fd)
                }
            }
        }
        expect(runTransferOffMain(overwriteRoot, pick: pick, bridge: bridge, id: "sec-overwrite", scratchDir: scratch, scope: scope) == .failed,
               "mid-copy same-size overwrite rejected before FinishImport")
        expect(overwroteOnce && bridge.committedItems(for: "sec-overwrite") == nil && bridge.wasReleased("sec-overwrite") && !bridge.hasStaged("sec-overwrite"),
               "same-size overwrite rolled back whole batch")
        bridge.onWrite = nil
        scope.assertBalanced("security-end")
    }

    static func testCoordinatorPresenterAndGoCancel(in root: URL, scratch: String) throws {
        let bridge = MockFolderBridge(chunkSize: 16)
        let scope = FolderScopeSpy()
        let pick = MobileFolderPick(title: "Coord", extensions: [".txt"], maxFiles: 4, maxBytes: 1024, maxTotalBytes: 2048)

        // 1. Real NSFileCoordinator / NSFilePresenter coordination with clean semaphore reacquire wait.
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

        // 2. Go-side cancellation right before FinishMultiImport maps to .cancelled (not .failed).
        let cancelRoot = root.appendingPathComponent("go-cancel-root", isDirectory: true)
        try writeTree(cancelRoot, ["a.txt": Data("alpha".utf8), "b.txt": Data("beta".utf8)])
        bridge.onBeforeFinishMulti = { id in
            if id == "go-cancel-commit" {
                bridge.simulateGoCancel(id)
            }
        }
        let cancelStatus = runTransferOffMain(cancelRoot, pick: pick, bridge: bridge, id: "go-cancel-commit", scratchDir: scratch, scope: scope)
        bridge.onBeforeFinishMulti = nil
        expect(cancelStatus == .cancelled, "Go-side cancellation before FinishMultiImport mapped to .cancelled, got \(cancelStatus)")
        expect(bridge.committedItems(for: "go-cancel-commit") == nil && bridge.wasReleased("go-cancel-commit") && !bridge.hasStaged("go-cancel-commit"),
               "Go-side cancellation discarded staged files")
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
        guard let data = (line + "\n").data(using: .utf8) else {
            throw NSError(domain: "WirePipe", code: 1)
        }
        FileHandle.standardOutput.write(data)
        guard let reply = readLine() else {
            throw NSError(domain: "WirePipe", code: 2)
        }
        return reply
    }
}

private func makePipeFileStreams(_ pipe: WirePipe) -> GofastrIOSFileStreams {
    func send(_ payload: [String: Any]) throws {
        let json = String(decoding: try JSONSerialization.data(withJSONObject: payload), as: UTF8.self)
        let raw = try pipe.exchange("STREAM:" + json)
        let obj = (try? JSONSerialization.jsonObject(with: Data(raw.utf8)) as? [String: Any]) ?? [:]
        if let err = obj["error"] as? String {
            throw NSError(domain: "iosfilebind", code: 1, userInfo: [NSLocalizedDescriptionKey: err])
        }
    }
    return GofastrIOSFileStreams(
        chunkSize: 32 << 10,
        beginImport: { id, dir, name, mediaType in
            try send(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        },
        writeImport: { id, data in
            try send(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
        },
        finishImport: { id in
            try send(["op": "finishImport", "id": id])
        },
        finishMultiImport: { id in
            try send(["op": "finishMultiImport", "id": id])
        },
        readExport: { _ in Data() },
        check: { id in
            try send(["op": "check", "id": id])
        },
        cancel: { id in
            try? send(["op": "cancel", "id": id])
        },
        release: { id in
            try? send(["op": "release", "id": id])
        }
    )
}

private func makeBackend(_ pipe: WirePipe, prefix: String = "", streams: GofastrIOSFileStreams?) -> GofastrNativeBackend {
    GofastrNativeBackend(
        start: { _ in },
        stop: {},
        root: { "/files" },
        render: { _, _ in "{}" },
        dispatch: { _, _, _ in "{}" },
        command: { cmd in try pipe.exchange(prefix + cmd) },
        fileStreams: streams
    )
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
        lock.withLock {
            expect(active == 0 && started == stopped && started > 0,
                   "\(context): scope active=\(active) started=\(started) stopped=\(stopped)")
        }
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

    func presentFolderPicker(
        request: MobileFolderPick,
        from source: UIViewController,
        onSelect: @escaping (URL) -> Void,
        onCancel: @escaping () -> Void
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
    while result == nil && Date() < deadline {
        RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.01))
    }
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
    static func main() {
        UIApplicationMain(
            CommandLine.argc,
            CommandLine.unsafeArgv,
            nil,
            NSStringFromClass(FolderImportAppDelegate.self)
        )
    }

    static func runChecks(window: UIWindow) {
        let args = CommandLine.arguments
        expect(args.count >= 4, "expected flatDir, recDir, scratchRoot args")
        let flatDir = URL(fileURLWithPath: args[1], isDirectory: true)
        let recDir = URL(fileURLWithPath: args[2], isDirectory: true)
        let pipe = WirePipe()
        let streams = makePipeFileStreams(pipe)

        // Attach a real window so viewIfLoaded?.window != nil.
        let vc = UIViewController()
        vc.loadViewIfNeeded()
        window.rootViewController = vc
        window.makeKeyAndVisible()

        // 1. Modern host connects, advertises folder-import, and sets supportsFolderImport == true.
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

        // 2. Open /files and run flat + recursive folder imports end-to-end against real Go Runtime + iosfilebind.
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
                let shown = host.foreground.show(
                    filesModel,
                    identifier: fileID,
                    from: vc,
                    fileStreams: host.backend.fileStreams,
                    bookmarkStore: host.bookmarkStore,
                    bookmarksSupported: host.supportsBookmarks,
                    mediaPickSupported: host.supportsMediaPick,
                    folderImportSupported: host.supportsFolderImport
                ) { res, _ in done(res) }
                expect(shown, "foreground showed folder import for \(actionID)")
            }
            expect(result.status == .completed, "folder import \(actionID) status=\(result.status)")
            let settled = sendCommand(host, [
                "kind": "file-result",
                "instance": instance,
                "requestId": reqID + "-res",
                "fileId": fileID,
                "fileResult": result.wire,
            ])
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

        // 3. User cancel via presenter callback settles as .cancelled cleanly.
        do {
            let act = sendCommand(host, ["kind": "action", "instance": instance, "requestId": "cancel-req", "action": "pick-flat"])
            expect(act.error == nil, "cancel action ok")
            let comp = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "cancel-req"])
            let fileID = comp.fileId!
            let filesModel = comp.response!.files!
            presenter.behavior = .cancel
            let res: MobileFileResult = runOnMain { done in
                expect(host.foreground.show(filesModel, identifier: fileID, from: vc,
                                            fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                            bookmarksSupported: true, folderImportSupported: true) { r, _ in done(r) },
                       "show cancel folder picker")
            }
            expect(res.status == .cancelled, "user cancel settled as .cancelled")
            let settled = sendCommand(host, [
                "kind": "file-result", "instance": instance, "requestId": "cancel-res",
                "fileId": fileID, "fileResult": res.wire,
            ])
            expect(settled.error == nil, "cancel file-result settled")
            let doneRes = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "cancel-res"])
            expect(doneRes.error == nil, "cancel complete settled")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
        }

        // 4. Swipe-to-dismiss on MobileSystemFolderPickerPresenter settles once as .cancelled.
        do {
            let fakeSource = FakePresentingViewController()
            let sysPresenter = MobileSystemFolderPickerPresenter()
            var cancelCalls = 0
            var selectCalls = 0
            let picker = sysPresenter.presentFolderPicker(
                request: MobileFolderPick(title: "Swipe", maxFiles: 2, maxBytes: 1024, maxTotalBytes: 2048),
                from: fakeSource,
                onSelect: { _ in selectCalls += 1 },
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
            // Subsequent delegate callbacks after swipe-dismiss must be ignored (single settlement).
            sysPresenter.documentPicker(picker, didPickDocumentsAt: [flatDir])
            sysPresenter.documentPickerWasCancelled(picker)
            sysPresenter.presentationControllerDidDismiss(pc)
            expect(cancelCalls == 1 && selectCalls == 0, "swipe-to-dismiss settled once: cancel=\(cancelCalls) select=\(selectCalls)")
        }

        // 5. Concurrent busy refusal + scene backgrounding (didEnterBackground -> suspendFileStreams).
        do {
            let act = sendCommand(host, ["kind": "action", "instance": instance, "requestId": "bg-req", "action": "pick-flat"])
            expect(act.error == nil, "bg action ok")
            let comp = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "bg-req"])
            let fileID = comp.fileId!
            let filesModel = comp.response!.files!
            presenter.behavior = .hold
            var bgResult: MobileFileResult?
            expect(host.foreground.show(filesModel, identifier: fileID, from: vc,
                                        fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                        bookmarksSupported: true, folderImportSupported: true) { r, _ in bgResult = r },
                   "held folder picker presented")
            // Second concurrent foreground request must be refused while active.
            expect(!host.foreground.show(filesModel, identifier: "concurrent-second", from: vc,
                                         fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                         bookmarksSupported: true, folderImportSupported: true) { _, _ in },
                   "concurrent second folder picker refused")
            // Simulate didEnterBackground -> suspendFileStreams().
            host.foreground.suspendFileStreams()
            expect(bgResult?.status == .cancelled, "backgrounding cancelled active folder picker")
            // Late selection after cancellation is ignored.
            presenter.pendingSelect?(flatDir)
            RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.05))
            let settled = sendCommand(host, [
                "kind": "file-result", "instance": instance, "requestId": "bg-res",
                "fileId": fileID, "fileResult": bgResult!.wire,
            ])
            expect(settled.error == nil, "background cancel file-result settled")
            let doneRes = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "bg-res"])
            expect(doneRes.error == nil, "background cancel complete settled")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
        }

        // 6. Owner departure cancels active folder picker cleanly.
        do {
            let act = sendCommand(host, ["kind": "action", "instance": instance, "requestId": "owner-req", "action": "pick-flat"])
            expect(act.error == nil, "owner action ok")
            let comp = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "owner-req"])
            let fileID = comp.fileId!
            let filesModel = comp.response!.files!
            presenter.behavior = .hold
            var ownerResult: MobileFileResult?
            expect(host.foreground.show(filesModel, identifier: fileID, from: vc,
                                        fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                        bookmarksSupported: true, folderImportSupported: true) { r, _ in ownerResult = r },
                   "owner-loss picker presented")
            host.foreground.cancelFileStream(ownedBy: vc)
            expect(ownerResult?.status == .cancelled, "owner departure cancelled folder picker")
            let settled = sendCommand(host, [
                "kind": "file-result", "instance": instance, "requestId": "owner-res",
                "fileId": fileID, "fileResult": ownerResult!.wire,
            ])
            expect(settled.error == nil, "owner-loss file-result settled")
            let doneRes = sendCommand(host, ["kind": "complete", "instance": instance, "requestId": "owner-res"])
            expect(doneRes.error == nil, "owner-loss complete settled")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
        }

        // 7. Privacy lock revokes protected folder import without invoking continuation.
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
            expect(host.foreground.show(filesModel, identifier: fileID, from: vc,
                                        fileStreams: streams, bookmarkStore: host.bookmarkStore,
                                        bookmarksSupported: true, folderImportSupported: true) { r, _ in lockResult = r },
                   "protected picker presented")
            host.privacyShielded = true
            host.foreground.suspendFileStreams()
            let lockReply = sendCommand(host, ["kind": "lock"])
            expect(lockReply.error == nil, "lock command succeeded")
            expect(lockResult?.status == .cancelled, "privacy lock cancelled active folder picker")
            let _: Void = runOnMain { done in host.foreground.finish(fileID) { done(()) } }
            host.privacyShielded = false
        }

        // 8. Selective legacy hello downgrade disables supportsFolderImport while preserving bookmarks,
        //    and refuses folderPick as .unsupported without presenting the picker.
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
        expect(legacyHost.foreground.show(fakeReq, identifier: "legacy-id", from: vc,
                                          fileStreams: streams, bookmarkStore: legacyHost.bookmarkStore,
                                          bookmarksSupported: legacyHost.supportsBookmarks,
                                          folderImportSupported: legacyHost.supportsFolderImport) { r, _ in legacyStatus = r.status },
               "legacy refusal handled")
        expect(legacyStatus == .unsupported && legacyPresenter.presentCount == 0,
               "legacy downgraded host refused folderPick as .unsupported without presenting picker")
    }
}
`
