package ios

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/ios/iosfilebind"
)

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
			"func coordinateRead<T>(at url: URL",
			"func importValidatedDescriptor(",
		},
		"GofastrFileController.swift": {
			"private var pendingBookmarkRollback: MobileBookmarkRollbackGuard?",
			"private let bookmarkPersistGroup: DispatchGroup",
			"forOpeningContentTypes: try MobileFileAccess.contentTypes(forExtensions: pickBookmark.extensions), asCopy: false",
			"bookmarkPersistGroup.notify(queue: .main)",
			"func cancelBookmark()",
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
			"activeRollback.commit()",
			"activeRollback.rollbackAfterRejection()",
		},
	}, "%s lost a document bookmark contract")
	controller := readSource(t, Sources, "GofastrFileController.swift")
	if strings.Contains(controller, "bookmarkPersistGroup.wait()") {
		t.Fatal("GofastrFileController.swift must drain bookmark persistence asynchronously, never blocking the main thread with wait()")
	}
}

func TestBookmarkUIKitSimulatorZeroWarnings(t *testing.T) {
	directory := t.TempDir()
	// Strict -warnings-as-errors on the standalone Foundation bookmark/file sources under iOS Simulator SDK.
	strictArgs := uikitSimulatorArguments(t, directory, "-parse-as-library", "-typecheck", "-warnings-as-errors")
	strictArgs = append(strictArgs, swiftSources(t, directory, Sources,
		"GofastrComponents.swift", "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrBookmarks.swift",
	)...)
	requireXcrun(t, "iOS bookmark Foundation sources failed simulator -warnings-as-errors typecheck", strictArgs...)

	// Full UIKit renderer typecheck under iOS Simulator SDK: verify zero warnings in every bookmark-touched file.
	fullDir := t.TempDir()
	fullArgs := uikitSimulatorArguments(t, fullDir, "-parse-as-library", "-typecheck")
	fullArgs = append(fullArgs, swiftDirectorySources(t, fullDir, Sources)...)
	output, err := exec.CommandContext(t.Context(), "xcrun", fullArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("UIKit renderer with document bookmarks failed simulator typecheck: %v\n%s", err, output)
	}
	watched := []string{
		"GofastrBookmarks.swift",
		"GofastrFiles.swift",
		"GofastrFileStreams.swift",
		"GofastrFileController.swift",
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

func TestBookmarkSwiftStoreAndNegotiation(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "bookmark-store-checks",
		"import Foundation\n"+draftDTOs(t)+bookmarkStoreChecks,
		"document bookmark store checks do not compile",
		"document bookmark store or negotiation regression",
		sources, nil)
}

func TestBookmarkPickerLifecycleAndRollback(t *testing.T) {
	requireSwift(t)
	controller := readSource(t, Sources, "GofastrFileController.swift")
	controller = strings.Replace(controller, "import UIKit", "import Foundation\nimport UniformTypeIdentifiers", 1)
	foreground := readSource(t, Sources, "GofastrForeground.swift")
	before, _, found := strings.Cut(foreground, "final class MobileServiceTask")
	if !found {
		t.Fatal("missing foreground coordinator boundary")
	}
	coordinator := strings.TrimPrefix(before, "import UIKit\n")
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, "GofastrFiles.swift", "GofastrFileStreams.swift", "GofastrBookmarks.swift")
	checks := controller + "\n" + coordinator + "\n" + bookmarkPickerLifecycleChecks
	executable := compileRunChecks(t, directory, "bookmark-lifecycle-checks", checks,
		"bookmark lifecycle checks do not compile", "", sources, nil)
	for _, scenario := range []string{
		"unsupported",
		"user-cancel",
		"background-rollback",
		"owner-rollback",
		"stop-drain-rollback",
		"reopen-cancel",
		"single-active",
	} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.CommandContext(t.Context(), executable, scenario).CombinedOutput(); err != nil {
				t.Fatalf("bookmark lifecycle scenario %q failed: %v\n%s", scenario, err, output)
			}
		})
	}
}

func TestBookmarkUIKitCatalystEndToEnd(t *testing.T) {
	requireSwift(t)
	workDir := t.TempDir()
	docsDir := filepath.Join(workDir, "docs")
	storeDir := filepath.Join(workDir, "store")
	if err := os.MkdirAll(docsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	docPath := filepath.Join(docsDir, "quarterly.txt")
	const initialPayload = "UIKit persistent bookmark content across restart."
	if err := os.WriteFile(docPath, []byte(initialPayload), 0o600); err != nil {
		t.Fatal(err)
	}

	var savedBookmarkID string
	var listed []files.Bookmark
	var reopenedData string
	var reopenExpiredStatus nativeui.EffectStatus
	var reopenExpiredGrant files.BookmarkStatus
	var forgotten bool

	route := nativeui.Route{
		Path: "/docs",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Documents",
				Text:  "Persistent Bookmarks",
				Actions: []nativeui.Action{
					{ID: "pick", Label: "Pin Document"},
					{ID: "pick-reject", Label: "Pin Reject"},
					{ID: "list", Label: "List Bookmarks"},
					{ID: "reopen", Label: "Reopen Document"},
					{ID: "forget", Label: "Forget Document"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:           "pick",
					PickBookmark: &files.PickBookmark{Title: "Pin Document", Extensions: []string{".txt"}, MaxBytes: 1 << 20},
				}}, nil
			},
			"pick-reject": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:           "pick-reject",
					PickBookmark: &files.PickBookmark{Title: "Pin Reject", Extensions: []string{".txt"}, MaxBytes: 1 << 20},
				}}, nil
			},
			"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:            "list",
					ListBookmarks: &files.ListBookmarks{},
				}}, nil
			},
			"reopen": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:             "reopen",
					ReopenBookmark: &files.ReopenBookmark{BookmarkID: savedBookmarkID, MaxBytes: 1 << 20},
				}}, nil
			},
			"forget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID:             "forget",
					ForgetBookmark: &files.ForgetBookmark{BookmarkID: savedBookmarkID},
				}}, nil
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
			"pick-reject": func(_ context.Context, _ nativeui.Request, _ nativeui.FileResult) (nativeui.Result, error) {
				return nativeui.Result{}, errors.New("unexpected pick-reject continuation")
			},
			"list": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				listed = result.Bookmarks
				return nativeui.Result{Announcement: "Listed"}, nil
			},
			"reopen": func(_ context.Context, _ nativeui.Request, result nativeui.FileResult) (nativeui.Result, error) {
				if result.Status != nativeui.EffectCompleted {
					reopenExpiredStatus = result.Status
					reopenExpiredGrant = result.GrantStatus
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
	}

	app, err := nativeui.New("/docs", route)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var rejectNextPickFileID string
	var helloSawBookmarks bool
	var downgradedHelloSawStreamAndMulti bool

	command := func(line string) (string, error) {
		if strings.HasPrefix(line, "STREAM:") {
			var req struct {
				Op        string `json:"op"`
				ID        string `json:"id"`
				Dir       string `json:"dir"`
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
				callErr = iosfilebind.BeginImport(req.ID, req.Dir, req.Name, req.MediaType)
			case "writeImport":
				raw, decErr := base64.StdEncoding.DecodeString(req.Data)
				if decErr != nil {
					callErr = decErr
				} else {
					callErr = iosfilebind.WriteImport(req.ID, raw)
				}
			case "finishImport":
				callErr = iosfilebind.FinishImport(req.ID)
			case "check":
				callErr = iosfilebind.Check(req.ID)
			case "cancel":
				iosfilebind.Cancel(req.ID)
			case "release":
				iosfilebind.Release(req.ID)
			default:
				callErr = errors.New("unknown stream op")
			}
			if callErr != nil {
				b, _ := json.Marshal(map[string]string{"error": callErr.Error()})
				return string(b), nil
			}
			return `{"ok":true}`, nil
		}

		// Ensure ZERO OS paths cross the Go command wire.
		if strings.Contains(line, workDir) || strings.Contains(line, docsDir) ||
			strings.Contains(line, storeDir) || strings.Contains(line, "file://") {
			t.Errorf("OS path leaked on command wire: %s", line)
		}

		if strings.HasPrefix(line, "LEGACY:") {
			rawCmd := strings.TrimPrefix(line, "LEGACY:")
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(rawCmd), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "hello" && cmd.Hello != nil {
				ops := cmd.Hello.Operations[nativeui.CapabilityFiles]
				for _, op := range ops {
					if op == nativeui.FileBookmarkOperation {
						return `{"version":1,"error":{"code":"protocol","message":"nativeui: invalid operation for capability \"files/v1\""}}`, nil
					}
				}
				if len(ops) == 2 && ops[0] == "stream" && ops[1] == "multi-import" {
					downgradedHelloSawStreamAndMulti = true
				}
			}
			return rt.CommandJSON(t.Context(), rawCmd)
		}

		var cmd nativeui.Command
		if err := json.Unmarshal([]byte(line), &cmd); err != nil {
			return "", err
		}
		if cmd.Kind == "hello" && cmd.Hello != nil {
			for _, op := range cmd.Hello.Operations[nativeui.CapabilityFiles] {
				if op == nativeui.FileBookmarkOperation {
					helloSawBookmarks = true
				}
			}
		}
		// Force a validation rejection on the pick-reject file-result so UIKit must roll back.
		if cmd.Kind == "file-result" && cmd.FileID == rejectNextPickFileID &&
			cmd.FileResult != nil && cmd.FileResult.Status == nativeui.EffectCompleted {
			return `{"version":1,"error":{"code":"validation","message":"simulated Go bookmark validation failure"}}`, nil
		}
		out, err := rt.CommandJSON(t.Context(), line)
		if err != nil {
			return "", err
		}
		if cmd.Kind == "complete" {
			var reply nativeui.Reply
			if json.Unmarshal([]byte(out), &reply) == nil && reply.Response != nil &&
				reply.Response.Files != nil && reply.Response.Files.ID == "pick-reject" {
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

const bookmarkStoreChecks = `
private final class Box<T> {
    var value: T?
}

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

    init(chunkSize: Int = 16 << 10) {
        self.chunkSize = chunkSize
    }

    func finished(for id: String) -> ImportedFile? {
        lock.withLock { finishedFiles[id] }
    }

    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(
            chunkSize: chunkSize,
            beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    openFile = (name, mediaType, Data())
                }
            },
            writeImport: { [self] id, data in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard var current = openFile else { throw MobileFileAccess.Failure.invalid }
                    current.data.append(data)
                    openFile = current
                }
                onWrite?(id, data)
            },
            finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard let current = openFile else { throw MobileFileAccess.Failure.invalid }
                    finishedFiles[id] = ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data)
                    openFile = nil
                }
            },
            finishMultiImport: { _ in },
            readExport: { _ in Data() },
            check: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                }
            },
            cancel: { [self] id in
                lock.withLock { _ = cancelledIDs.insert(id) }
            },
            release: { [self] id in
                lock.withLock {
                    _ = releasedIDs.insert(id)
                    openFile = nil
                }
            }
        )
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

        // 1. Modern runtime accepts stream + multi-import + bookmarks in one round-trip.
        do {
            var offer = MobileHelloNegotiation(capabilities: caps, operations: ops)
            precondition(offer.operations["files/v1"] == ["stream", "multi-import", "bookmarks"])
            precondition(MobileBookmarkStore.contractSupportsBookmarks(
                capabilities: caps, operations: offer.operations, advertised: true
            ))
            // 2. Older runtime rejecting bookmarks generically strips ONLY bookmarks, preserving stream + multi-import.
            offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
            precondition(offer.operations["files/v1"] == ["stream", "multi-import"])
            precondition(offer.operations["network/v1"] == ["status"])
            precondition(!MobileBookmarkStore.contractSupportsBookmarks(
                capabilities: caps, operations: offer.operations, advertised: false
            ))
            // 3. Even older runtime rejecting multi-import next strips multi-import, preserving stream.
            offer = offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#)!
            precondition(offer.operations["files/v1"] == ["stream"])
            // 4. Further generic rejection does not loop.
            precondition(offer.retry(protocolError: #"nativeui: invalid operation for capability "files/v1""#) == nil)
        }

        // 5. Explicit bookmarks-specific error strips only bookmarks.
        do {
            let offer = MobileHelloNegotiation(capabilities: caps, operations: ops)
            let next = offer.retry(protocolError: "nativeui: document bookmarks require streamed files")!
            precondition(next.operations["files/v1"] == ["stream", "multi-import"])
            precondition(next.retry(protocolError: "nativeui: document bookmarks require streamed files") == nil)
        }

        // 6. Contract support checks require files/v1 == available, stream, bookmarks, and advertised == true.
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(
            capabilities: ["files/v1": "fallback"], operations: ops, advertised: true
        ))
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(
            capabilities: caps, operations: ["files/v1": ["bookmarks"]], advertised: true
        ))
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(
            capabilities: caps, operations: nil, advertised: true
        ))
        precondition(!MobileBookmarkStore.contractSupportsBookmarks(
            capabilities: caps, operations: ops, advertised: false
        ))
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

        // 1. Pick -> persist -> verify 0700 dir, 0600 file, backup exclusion, no temp files, no OS paths on wire.
        let pick = MobilePickBookmark(title: "Pin report", extensions: [".txt"], maxBytes: 1 << 20)
        let created = store.createBookmark(for: docURL, pick: pick)
        guard created.result.status == .completed,
              created.result.grantStatus == .active,
              let pickedInfo = created.result.bookmark,
              let createdGuard = created.rollback else {
            preconditionFailure("pick valid file failed: \(created.result)")
        }
        createdGuard.commit()
        spy.assertBalanced("pick valid")
        precondition(pickedInfo.id.hasPrefix("bm-") && pickedInfo.id.count == 35)
        precondition(pickedInfo.name == "report.txt" && pickedInfo.mediaType == "text/plain" &&
                     pickedInfo.size == Int64(initialBytes.count) && pickedInfo.status == "active")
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

        // 2. Reload through a brand-new MobileBookmarkStore instance and reopen via stream.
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

        // 3. In-place edit updates stored size and streams updated bytes.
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

        // 4. MaxBytes overflow and extension mismatch fail cleanly while PRESERVING valid bookmark.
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

        // 5. Stale bookmark refresh writes refreshed bookmark data atomically on reopen AND list.
        do {
            let staleDir = root.appendingPathComponent("stale-store", isDirectory: true)
            let staleDoc = docsDir.appendingPathComponent("stale.txt")
            try Data("stale refresh payload".utf8).write(to: staleDoc)
            let v1Token = Data("bookmark-v1".utf8)
            let v2Token = Data("bookmark-v2".utf8)
            var generation = 0
            let staleStore = MobileBookmarkStore(
                baseDirectory: staleDir,
                scopeAccess: spy.access,
                createBookmarkData: { _ in
                    generation += 1
                    return generation == 1 ? v1Token : v2Token
                },
                resolveBookmarkData: { data in
                    if data == v1Token { return (staleDoc, true) }
                    if data == v2Token { return (staleDoc, false) }
                    throw CocoaError(.fileNoSuchFile)
                }
            )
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

        // 6. Execute-only (0111) ancestor directory works via O_SEARCH traversal.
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
            guard execPick.result.status == .completed, let execInfo = execPick.result.bookmark else {
                preconditionFailure("O_SEARCH failed through 0111 directory: \(execPick.result)")
            }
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

        // 7. NSFileCoordinator serializes reopen behind an active coordinated writer (no torn read).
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
            if readDone.wait(timeout: .now() + 0.1) == .success {
                readFinishedBeforeRelease = true
            }
            precondition(!readFinishedBeforeRelease, "reopen bypassed NSFileCoordinator write lock")
            releaseWriter.signal()
            precondition(writerDone.wait(timeout: .now() + 5) == .success)
            precondition(readDone.wait(timeout: .now() + 5) == .success)
            precondition(coordOutcome?.status == .completed)
            precondition(mockBridge.finished(for: "coord-reopen")?.data == afterContent)
            spy.assertBalanced("NSFileCoordinator read")
        }

        // 8. chmod 000 -> list revoked, reopen denied + pruned.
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

        // 9. Deleted file, replaced inode, replaced symlink -> expired + pruned.
        let symTarget = docsDir.appendingPathComponent("secret.txt")
        try Data("secret".utf8).write(to: symTarget)
        for (label, mutate) in [
            ("deleted", { (u: URL) throws in try FileManager.default.removeItem(at: u) }),
            ("replaced-inode", { (u: URL) throws in
                let tmp = docsDir.appendingPathComponent("new-\(UUID().uuidString).txt")
                try Data("new".utf8).write(to: tmp)
                precondition(rename(tmp.path, u.path) == 0)
            }),
            ("replaced-symlink", { (u: URL) throws in
                try FileManager.default.removeItem(at: u)
                try FileManager.default.createSymbolicLink(at: u, withDestinationURL: symTarget)
            }),
        ] as [(String, (URL) throws -> Void)] {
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

        // 10. Direct symlink, ancestor symlink, directory, FIFO, Finder alias, wrong ext, oversized pick refused.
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

        // 11. 32-entry cap + forget idempotency + slot recovery.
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

        // 12. Corrupt store fails closed without overwriting disk state.
        let corruptDir = root.appendingPathComponent("corrupt-store", isDirectory: true)
        try FileManager.default.createDirectory(at: corruptDir, withIntermediateDirectories: true)
        let corruptStore = MobileBookmarkStore(baseDirectory: corruptDir, scopeAccess: spy.access)
        for payload in [
            Data("{bad".utf8),
            Data(#"{"version":1,"bookmarks":[],"extra":true}"#.utf8),
            Data(#"{"version":2,"bookmarks":[]}"#.utf8),
            Data(repeating: 0x20, count: (256 << 10) + 16),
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

        // 13. Rollback guard deinit removes uncommitted entry automatically.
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
    init(_ model: MobilePresentation, identifier: String, source: UIViewController, focus: MobileForegroundFocus,
         respond: @escaping (String, [String]) -> Void) { self.identifier = identifier }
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
    init(presenter: UIViewController, openRoute: @escaping (String) -> Bool, nativeServices: Bool,
         admittedAction: Bool, isForegroundActive: @escaping () -> Bool,
         allowAudioRouteSelection: Bool?,
         passkeysConfiguration: MobilePasskeysConfiguration, queue: DispatchQueue?,
         clipboardAdapter: MobileClipboardAdapter?) { preconditionFailure("unexpected service") }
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
    func cancelClipboardImage(from source: UIViewController?) -> Bool { false }
    func finish(restoreFocus: Bool, completion: () -> Void) { completion() }
}
enum MobileFileExtensions {
    static func make(_ operation: MobileFileExtension, identifier: String, source: UIViewController,
                     focus: MobileForegroundFocus, queue: DispatchQueue,
                     respond: @escaping (MobileFileResult) -> Void) -> MobileForegroundTask? { nil }
}

final class StreamSpy {
    private let lock = NSLock()
    private var cancelled: Set<String> = []
    private var released: Set<String> = []
    var onWrite: (() -> Void)?
    var onCancel: (() -> Void)?
    var wasCancelled: Bool { lock.withLock { !cancelled.isEmpty } }
    var wasReleased: Bool { lock.withLock { !released.isEmpty } }

    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(
            chunkSize: 16,
            beginImport: { _, _, _, _ in },
            writeImport: { [self] id, _ in
                if lock.withLock({ cancelled.contains(id) }) { throw CocoaError(.userCancelled) }
                onWrite?()
            },
            finishImport: { [self] id in
                if lock.withLock({ cancelled.contains(id) }) { throw CocoaError(.userCancelled) }
            },
            finishMultiImport: { _ in },
            readExport: { _ in Data() },
            check: { [self] id in
                if lock.withLock({ cancelled.contains(id) }) { throw CocoaError(.userCancelled) }
            },
            cancel: { [self] id in
                lock.withLock { _ = cancelled.insert(id) }
                onCancel?()
            },
            release: { [self] id in
                lock.withLock { _ = released.insert(id) }
            }
        )
    }
}

@main
enum BookmarkLifecycleChecks {
    static func waitFor(_ condition: () -> Bool) {
        let deadline = Date().addingTimeInterval(5)
        while !condition() && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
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
            for req in [
                MobileFiles(id: "p", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024)),
                MobileFiles(id: "r", reopenBookmark: .init(bookmarkId: "bm-0123456789abcdef0123456789abcdef", maxBytes: 1024)),
                MobileFiles(id: "l", listBookmarks: .init()),
                MobileFiles(id: "f", forgetBookmark: .init(bookmarkId: "bm-0123456789abcdef0123456789abcdef")),
            ] {
                var got: [MobileFileStatus] = []
                precondition(foreground.show(req, identifier: "id-\(req.id)", from: source, fileStreams: StreamSpy().bridge,
                                             bookmarkStore: store, bookmarksSupported: false) { res, rb in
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
            precondition(foreground.show(req, identifier: "u-cancel", from: source, fileStreams: StreamSpy().bridge,
                                         bookmarkStore: store, bookmarksSupported: true) { res, rb in
                precondition(rb == nil)
                got.append(res.status)
            })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            precondition(!picker.asCopy && !picker.allowsMultipleSelection)
            let task = picker.delegate as! MobileFileTask
            task.documentPickerWasCancelled(picker)
            // Duplicate cancel/dismiss must be ignored.
            task.presentationControllerDidDismiss(picker.presentationController!)
            precondition(got == [.cancelled])
            precondition(store.listBookmarks().bookmarks?.isEmpty == true)
            foreground.finish("u-cancel", restoreFocus: false) {}

        case "background-rollback":
            let persisted = DispatchSemaphore(value: 0)
            let store = MobileBookmarkStore(
                baseDirectory: storeDir,
                createBookmarkData: { url in
                    let data = try MobileBookmarkStore.defaultCreateBookmarkData(url)
                    DispatchQueue.global().asyncAfter(deadline: .now() + 0.02) { persisted.signal() }
                    return data
                }
            )
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            var got: [MobileFileStatus] = []
            let req = MobileFiles(id: "pick", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            precondition(foreground.show(req, identifier: "bg-rb", from: source, fileStreams: StreamSpy().bridge,
                                         bookmarkStore: store, bookmarksSupported: true) { res, rb in
                rb?.cancelBeforeSend()
                got.append(res.status)
            })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            let task = picker.delegate as! MobileFileTask
            task.documentPicker(picker, didPickDocumentsAt: [doc])
            // Wait for worker to persist onto disk WITHOUT pumping the main RunLoop!
            precondition(persisted.wait(timeout: .now() + 5) == .success)
            let deadline = Date().addingTimeInterval(5)
            while (store.listBookmarks().bookmarks?.isEmpty ?? true) && Date() < deadline {
                Thread.sleep(forTimeInterval: 0.005)
            }
            precondition(store.listBookmarks().bookmarks?.count == 1, "worker persisted bookmark before main pump")
            // Backgrounding BEFORE main-thread delivery must roll back synchronously!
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
            precondition(foreground.show(req, identifier: "own-rb", from: source, fileStreams: StreamSpy().bridge,
                                         bookmarkStore: store, bookmarksSupported: true) { res, rb in
                rb?.cancelBeforeSend()
                got.append(res.status)
            })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            let task = picker.delegate as! MobileFileTask
            task.documentPicker(picker, didPickDocumentsAt: [doc])
            let deadline = Date().addingTimeInterval(5)
            while (store.listBookmarks().bookmarks?.isEmpty ?? true) && Date() < deadline {
                Thread.sleep(forTimeInterval: 0.005)
            }
            foreground.cancelFileStream(ownedBy: source)
            precondition(got == [.cancelled])
            precondition(store.listBookmarks().bookmarks?.isEmpty == true, "owner loss rolled back bookmark synchronously")
            foreground.finish("own-rb", restoreFocus: false) {}

        case "stop-drain-rollback":
            let inWorker = DispatchSemaphore(value: 0)
            let releaseWorker = DispatchSemaphore(value: 0)
            let store = MobileBookmarkStore(
                baseDirectory: storeDir,
                createBookmarkData: { url in
                    inWorker.signal()
                    precondition(releaseWorker.wait(timeout: .now() + 5) == .success, "worker gate timed out")
                    return try MobileBookmarkStore.defaultCreateBookmarkData(url)
                }
            )
            let foreground = MobileForegroundCoordinator()
            let source = UIViewController()
            let req = MobileFiles(id: "pick", pickBookmark: .init(title: "Pin", extensions: [".txt"], maxBytes: 1024))
            precondition(foreground.show(req, identifier: "stop-rb", from: source, fileStreams: StreamSpy().bridge,
                                         bookmarkStore: store, bookmarksSupported: true) { _, rb in
                rb?.cancelBeforeSend()
            })
            let picker = source.presentedViewController as! UIDocumentPickerViewController
            let task = picker.delegate as! MobileFileTask
            task.documentPicker(picker, didPickDocumentsAt: [doc])
            precondition(inWorker.wait(timeout: .now() + 5) == .success)
            // Stop / privacy-lock teardown must return without blocking the UIKit main thread,
            // retain the task until persistence/rollback completes, then release the slot with zero orphans.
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
            precondition(foreground.show(req, identifier: "re-c", from: source, fileStreams: spy.bridge,
                                         bookmarkStore: store, bookmarksSupported: true) { res, _ in
                got.append(res.status)
            })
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
            precondition(foreground.show(req, identifier: "first", from: source, fileStreams: StreamSpy().bridge,
                                         bookmarkStore: store, bookmarksSupported: true) { _, _ in })
            precondition(!foreground.show(MobileFiles(id: "list", listBookmarks: .init()), identifier: "second",
                                          from: source, fileStreams: StreamSpy().bridge,
                                          bookmarkStore: store, bookmarksSupported: true) { _, _ in })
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
        while !ready() && Date() < deadline {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        expect(ready(), msg)
    }

    static func exchange(_ line: String) throws -> String {
        pipeLock.lock()
        defer { pipeLock.unlock() }
        FileHandle.standardOutput.write(Data((line + "\n").utf8))
        guard let reply = readLine() else {
            throw NSError(domain: "BookmarkPipe", code: 1)
        }
        return reply
    }

    static func makePipeStreams() -> GofastrIOSFileStreams {
        func sendStream(_ payload: [String: Any]) throws {
            let data = try JSONSerialization.data(withJSONObject: payload)
            let reply = try exchange("STREAM:" + String(decoding: data, as: UTF8.self))
            let obj = (try? JSONSerialization.jsonObject(with: Data(reply.utf8))) as? [String: Any]
            if let err = obj?["error"] as? String {
                throw NSError(domain: "StreamBridge", code: 1, userInfo: [NSLocalizedDescriptionKey: err])
            }
        }
        return GofastrIOSFileStreams(
            chunkSize: 16 << 10,
            beginImport: { id, dir, name, mediaType in
                try sendStream(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
            },
            writeImport: { id, data in
                try sendStream(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
            },
            finishImport: { id in
                try sendStream(["op": "finishImport", "id": id])
            },
            finishMultiImport: { _ in },
            readExport: { _ in Data() },
            check: { id in
                try sendStream(["op": "check", "id": id])
            },
            cancel: { id in
                try? sendStream(["op": "cancel", "id": id])
            },
            release: { id in
                try? sendStream(["op": "release", "id": id])
            }
        )
    }

    static func makeHost(storeDir: URL, legacy: Bool = false) -> MobileHost {
        let streams = makePipeStreams()
        let backend = GofastrNativeBackend(
            start: { _ in },
            stop: {},
            root: { "/docs" },
            render: { _, _ in "{}" },
            dispatch: { _, _, _ in "{}" },
            command: { raw in
                try exchange(legacy ? "LEGACY:" + raw : raw)
            },
            fileStreams: streams
        )
        let host = MobileHost(backend, bookmarkStore: MobileBookmarkStore(baseDirectory: storeDir))
        var connected = false
        host.connect { result in
            if case .success(let reply) = result, reply.error == nil {
                connected = true
            }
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

        // 1. Legacy runtime rejecting bookmarks selectively downgrades while keeping stream + multi-import.
        do {
            let legacyHost = makeHost(storeDir: storeDir, legacy: true)
            expect(!legacyHost.supportsBookmarks, "downgraded runtime disables bookmarks")
            legacyHost.closeAppEvents()
        }

        // 2. Modern runtime: pick-reject -> Go validation rejection rolls back bookmark automatically!
        do {
            let host = makeHost(storeDir: storeDir)
            expect(host.supportsBookmarks, "modern runtime enables bookmarks")
            let screen = openScreen(host: host, window: window)
            screen.perform("pick-reject")
            wait("pick-reject presented document picker") {
                screen.presentedViewController is UIDocumentPickerViewController
            }
            let picker = screen.presentedViewController as! UIDocumentPickerViewController
            let delegate = picker.delegate!
            delegate.documentPicker?(picker, didPickDocumentsAt: [docURL])
            wait("pick-reject settled and foreground freed") {
                !host.foreground.isActive && !screen.navigationBlocked
            }
            let afterReject = MobileBookmarkStore(baseDirectory: storeDir).listBookmarks()
            expect(afterReject.bookmarks?.isEmpty == true, "Go validation rejection rolled back newly persisted bookmark")
            screen.closeSession()
            host.closeAppEvents()
        }

        // 3. Modern runtime: pick -> list -> simulated restart -> reopen -> forget -> reopen returns expired!
        do {
            let host1 = makeHost(storeDir: storeDir)
            let screen1 = openScreen(host: host1, window: window)

            // Pick
            screen1.perform("pick")
            wait("pick presented document picker") {
                screen1.presentedViewController is UIDocumentPickerViewController
            }
            let picker = screen1.presentedViewController as! UIDocumentPickerViewController
            picker.delegate?.documentPicker?(picker, didPickDocumentsAt: [docURL])
            wait("pick settled") {
                !host1.foreground.isActive && !screen1.navigationBlocked
            }

            // List
            screen1.perform("list")
            wait("list settled") {
                !host1.foreground.isActive && !screen1.navigationBlocked
            }
            screen1.closeSession()
            host1.closeAppEvents()

            // Simulated restart: brand new MobileHost + MobileBookmarkStore on the same storeDir!
            let host2 = makeHost(storeDir: storeDir)
            let screen2 = openScreen(host: host2, window: window)

            // Reopen after restart (streams through iosfilebind into Go continuation!)
            screen2.perform("reopen")
            wait("reopen after restart settled") {
                !host2.foreground.isActive && !screen2.navigationBlocked
            }

            // Forget
            screen2.perform("forget")
            wait("forget settled") {
                !host2.foreground.isActive && !screen2.navigationBlocked
            }

            // Reopen after forget -> reports failed + expired!
            screen2.perform("reopen")
            wait("reopen after forget settled") {
                !host2.foreground.isActive && !screen2.navigationBlocked
            }

            screen2.closeSession()
            host2.closeAppEvents()
        }
    }

    static func main() {
        UIApplicationMain(
            CommandLine.argc,
            CommandLine.unsafeArgv,
            nil,
            NSStringFromClass(BookmarkTestAppDelegate.self)
        )
    }
}
`
