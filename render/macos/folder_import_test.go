package macos

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/macos/macfilebind"
)

func TestFolderImportWiringGuards(t *testing.T) {
	folderSource, err := Sources.ReadFile("GofastrMacFolderImport.swift")
	if err != nil {
		t.Fatal(err)
	}
	filesSource, err := Sources.ReadFile("GofastrMacFiles.swift")
	if err != nil {
		t.Fatal(err)
	}
	streamsSource, err := Sources.ReadFile("GofastrMacFileStreams.swift")
	if err != nil {
		t.Fatal(err)
	}
	macSource, err := Sources.ReadFile("GofastrMac.swift")
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ name, source, body string }{
		{"uses O_SEARCH for root traversal", string(folderSource), `Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)`},
		{"uses component-wise O_SEARCH | O_DIRECTORY | O_NOFOLLOW traversal", string(folderSource), "Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)"},
		{"opens subdirectories with O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC", string(folderSource), "Darwin.openat(dirFD, name, O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)"},
		{"enumerates via fdopendir", string(folderSource), "fdopendir(dupFD)"},
		{"opens regular files with O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC", string(folderSource), "Darwin.openat(leafDirFD, entry.leafName, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)"},
		{"coordinates folder-file reads with NSFileCoordinator", string(folderSource), "stream.coordinateRead(at: targetURL)"},
		{"re-verifies opened descriptor for Finder alias xattr", string(folderSource), `fgetxattr(fd, "com.apple.FinderInfo",`},
		{"entryResourceFlags fails closed on metadata errors", string(folderSource), "func entryResourceFlags(path: String, isDirectory: Bool) throws"},
		{"captures and re-verifies descriptor mtime and ctime across copy", string(streamsSource), "st.st_mtimespec.tv_sec"},
		{"configures NSOpenPanel for directories without treating packages as folders", string(filesSource), "picker.canChooseFiles = false\n        picker.canChooseDirectories = true\n        picker.allowsMultipleSelection = false\n        picker.resolvesAliases = false\n        picker.treatsFilePackagesAsDirectories = false"},
		{"exposes checkTransferActive and finishMultiImport on MacFileStream", string(streamsSource), "func finishMultiImport() throws"},
		{"advertises folder-import when finishMultiImport is bound", string(macSource), `operations["files/v1"]?.append("folder-import")`},
		{"selectively downgrades only folder-import on legacy hello", string(macSource), "Self.downgradeFolderImportHelloOperations(currentOperations, for: result)"},
		{"tracks negotiated folder-import support from hello contract", string(macSource), "self.folderImportEnabled = macContractSupportsFolderImport(reply.contract, advertised: folderImport)"},
		{"gates showFile folder-import on negotiated capability", string(macSource), "folderImportSupported: folderImportEnabled && backend.fileStreams?.finishMultiImport != nil"},
	} {
		t.Run(check.name, func(t *testing.T) {
			if !strings.Contains(check.source, check.body) {
				t.Fatalf("missing AppKit folder-import guard: %s", check.name)
			}
		})
	}
}

func TestMacFolderImportSwiftZeroWarnings(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the AppKit renderer builds only on macOS")
	}
	if _, err := exec.LookPath("xcrun"); err != nil {
		t.Skip("the Swift toolchain is not installed")
	}
	dir := t.TempDir()
	entries, err := fs.ReadDir(Sources, ".")
	if err != nil {
		t.Fatal(err)
	}
	var swiftFiles []string
	for _, entry := range entries {
		content, err := Sources.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		swiftFiles = append(swiftFiles, path)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	args := append([]string{
		"--sdk", "macosx", "swiftc",
		"-parse-as-library", "-typecheck", "-warnings-as-errors",
		"-target", targetTriple() + "-apple-macos14",
	}, swiftFiles...)
	if out, err := exec.CommandContext(ctx, "xcrun", args...).CombinedOutput(); err != nil {
		t.Fatalf("swiftc -warnings-as-errors failed: %v\n%s", err, out)
	}
}

const folderImportAdapterChecks = `
import AppKit

func expect(_ condition: Bool, _ message: String) {
    if !condition {
        FileHandle.standardError.write(Data(("FAIL: " + message + "\n").utf8))
        exit(1)
    }
}

func awaitUI(_ message: String, _ condition: () -> Bool) {
    let deadline = Date().addingTimeInterval(10)
    while !condition() && Date() < deadline {
        RunLoop.current.run(until: Date().addingTimeInterval(0.01))
    }
    expect(condition(), message)
}

func openFDCount() -> Int {
    guard let items = try? FileManager.default.contentsOfDirectory(atPath: "/dev/fd") else {
        return -1
    }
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

    func makeStreams(
        chunkSize: Int = 32 << 10,
        includeMultiImport: Bool = true,
        onBegin: ((String, String) -> Void)? = nil,
        onWrite: ((String, Data) -> Void)? = nil,
        onFinishMulti: ((String) throws -> Void)? = nil,
        onCancel: ((String) -> Void)? = nil,
        onRelease: ((String) -> Void)? = nil
    ) -> GofastrMacFileStreams {
        GofastrMacFileStreams(
            chunkSize: chunkSize,
            beginImport: { [weak self] id, _, name, mediaType in
                guard let self else { return }
                if Thread.isMainThread { self.lock.withLock { self.sawMainThread = true } }
                let stopped = self.lock.withLock { self.cancelled.contains(id) || self.released.contains(id) }
                if stopped { throw CocoaError(.userCancelled) }
                onBegin?(id, name)
                self.lock.withLock {
                    self.current[id] = (name: name, mediaType: mediaType, data: Data())
                }
            },
            writeImport: { [weak self] id, data in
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
            },
            finishImport: { [weak self] id in
                guard let self else { return }
                if Thread.isMainThread { self.lock.withLock { self.sawMainThread = true } }
                try self.lock.withLock {
                    if self.cancelled.contains(id) || self.released.contains(id) {
                        throw CocoaError(.userCancelled)
                    }
                    guard let item = self.current.removeValue(forKey: id) else {
                        throw CocoaError(.fileWriteUnknown)
                    }
                    self.staged[id, default: []].append(item)
                    self.finishedFileNames[id, default: []].append(item.name)
                }
            },
            finishMultiImport: includeMultiImport ? { [weak self] id in
                guard let self else { return }
                if Thread.isMainThread { self.lock.withLock { self.sawMainThread = true } }
                if let onFinishMulti {
                    try onFinishMulti(id)
                }
                try self.lock.withLock {
                    if self.cancelled.contains(id) || self.released.contains(id) {
                        throw CocoaError(.userCancelled)
                    }
                    let items = self.staged[id] ?? []
                    guard !items.isEmpty else { throw CocoaError(.fileWriteUnknown) }
                    self.committed[id] = items
                    self.finishMultiCalls.append(id)
                }
            } : nil,
            readExport: { _ in Data() },
            check: { [weak self] id in
                guard let self else { return }
                let stopped = self.lock.withLock { self.cancelled.contains(id) || self.released.contains(id) }
                if stopped { throw CocoaError(.userCancelled) }
            },
            cancel: { [weak self] id in
                self?.lock.withLock { _ = self?.cancelled.insert(id) }
                onCancel?(id)
            },
            release: { [weak self] id in
                self?.lock.withLock {
                    _ = self?.released.insert(id)
                    self?.current.removeValue(forKey: id)
                    self?.staged.removeValue(forKey: id)
                }
                onRelease?(id)
            }
        )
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

func runFolderTransfer(
    _ url: URL,
    pick: MacFiles.FolderPick,
    bridge: MemoryMultiBridge,
    id: String,
    scratchDir: URL,
    onBegin: ((String, String) -> Void)? = nil,
    onWrite: ((String, Data) -> Void)? = nil,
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
        } catch {
            outcome = MacFileAccess.outcome(for: error)
        }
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

    func waitForReacquire(timeout: DispatchTime = .now() + 5) -> Bool {
        reacquired.wait(timeout: timeout) == .success
    }

    func counts() -> (relinquishes: Int, reacquires: Int) {
        lock.withLock { (readerRelinquishes, readerReacquires) }
    }
}

func checkFlatAndRecursive(in base: URL) throws {
    let scratch = base.appendingPathComponent("scratch", isDirectory: true)
    try FileManager.default.createDirectory(at: scratch, withIntermediateDirectories: true)

    // 1. Flat mode with extension filter, multi-chunk file, 0-byte file, ignored oversized .bin, skipped subdir.
    let flatRoot = base.appendingPathComponent("flat", isDirectory: true)
    let chunked = Data((0..<((64 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0) })
    try writeTree(flatRoot, [
        "zeta.TXT": Data("last".utf8),
        "alpha.txt": Data("first".utf8),
        "empty.txt": Data(),
        "chunked.txt": chunked,
        "ignored.bin": Data(repeating: 0x58, count: 200_000),
        "sub/nested.txt": Data("skip-flat".utf8),
        "sub/deeper/bad.txt": Data("skip-flat-2".utf8),
    ])

    let bridge = MemoryMultiBridge()
    let flatPick = MacFiles.FolderPick(
        title: "Import Texts",
        extensions: [".txt"],
        maxFiles: 4,
        maxBytes: Int64(chunked.count),
        maxTotalBytes: Int64(chunked.count) + 64,
        recursive: false
    )
    let flatOutcome = runFolderTransfer(flatRoot, pick: flatPick, bridge: bridge, id: "flat-1", scratchDir: scratch)
    expect(flatOutcome == .imported, "flat folder import succeeded")
    expect(!bridge.didRunOnMainThread(), "flat folder import ran strictly off main thread")
    expect(bridge.finishCount(for: "flat-1") == 1, "finishMultiImport called once for flat import")
    let flatItems = bridge.committedItems(for: "flat-1") ?? []
    expect(flatItems.map(\.name) == ["alpha.txt", "chunked.txt", "empty.txt", "zeta.TXT"],
           "flat import order is deterministic UTF-8 sorted: \(flatItems.map(\.name))")
    expect(flatItems[0].data == Data("first".utf8), "alpha.txt bytes match")
    expect(flatItems[1].data == chunked, "chunked.txt bytes match")
    expect(flatItems[2].data.isEmpty, "empty.txt bytes match")
    expect(flatItems[3].data == Data("last".utf8), "zeta.TXT bytes match")

    // 2. Zero-byte file when remainingTotal hits 0 after prior file fills maxTotalBytes exactly.
    let exactZeroRoot = base.appendingPathComponent("exact-zero", isDirectory: true)
    try writeTree(exactZeroRoot, [
        "a.txt": Data("1234".utf8),
        "b_empty.txt": Data(),
    ])
    let exactPick = MacFiles.FolderPick(
        title: "Exact Budget",
        extensions: [".txt"],
        maxFiles: 2,
        maxBytes: 4,
        maxTotalBytes: 4,
        recursive: false
    )
    expect(runFolderTransfer(exactZeroRoot, pick: exactPick, bridge: bridge, id: "exact-0", scratchDir: scratch) == .imported,
           "0-byte file succeeds when remainingTotal == 0")
    expect((bridge.committedItems(for: "exact-0") ?? []).map(\.name) == ["a.txt", "b_empty.txt"],
           "exact budget imported both files")

    // 3. Recursive mode bounded at MaxFolderDepth == 4 with deterministic UTF-8 relative POSIX paths.
    let recRoot = base.appendingPathComponent("recursive", isDirectory: true)
    try writeTree(recRoot, [
        "root.txt": Data("d0".utf8),
        "b/file.txt": Data("d1b".utf8),
        "a/file.txt": Data("d1a".utf8),
        "a/b/file.txt": Data("d2".utf8),
        "a/b/c/file.txt": Data("d3".utf8),
        "a/b/c/d/file.txt": Data("d4".utf8),
        "a/b/c/d/e/too_deep.txt": Data("d5-skip".utf8),
        "a/b/c/d/e/f/deeper.txt": Data("d6-skip".utf8),
        "a/b/c/d/ignored.log": Data("ignored".utf8),
    ])
    let recPick = MacFiles.FolderPick(
        title: "Import Tree",
        extensions: [".txt"],
        maxFiles: 10,
        maxBytes: 64,
        maxTotalBytes: 256,
        recursive: true
    )
    expect(runFolderTransfer(recRoot, pick: recPick, bridge: bridge, id: "rec-1", scratchDir: scratch) == .imported,
           "recursive folder import succeeded")
    let recItems = bridge.committedItems(for: "rec-1") ?? []
    expect(recItems.map(\.name) == [
        "a/b/c/d/file.txt",
        "a/b/c/file.txt",
        "a/b/file.txt",
        "a/file.txt",
        "b/file.txt",
        "root.txt",
    ], "recursive names sorted deterministically and capped at depth 4: \(recItems.map(\.name))")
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

    let cases: [CaseSpec] = [
        CaseSpec(id: "empty-dir", files: [:],
                 pick: .init(title: "Import", extensions: nil, maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false),
                 pickChildFile: nil),
        CaseSpec(id: "no-matching-ext", files: ["a.bin": Data("12".utf8), "b.log": Data("34".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false),
                 pickChildFile: nil),
        CaseSpec(id: "only-subdir-flat", files: ["sub/a.txt": Data("12".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false),
                 pickChildFile: nil),
        CaseSpec(id: "over-max-files", files: ["a.txt": Data("1".utf8), "b.txt": Data("2".utf8), "c.txt": Data("3".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 2, maxBytes: 8, maxTotalBytes: 16, recursive: false),
                 pickChildFile: nil),
        CaseSpec(id: "over-max-bytes", files: ["a.txt": Data("1234".utf8), "b.txt": Data("12345".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 4, maxTotalBytes: 16, recursive: false),
                 pickChildFile: nil),
        CaseSpec(id: "over-max-total", files: ["a.txt": Data("1234".utf8), "b.txt": Data("1234".utf8), "c.txt": Data("12".utf8)],
                 pick: .init(title: "Import", extensions: [".txt"], maxFiles: 4, maxBytes: 4, maxTotalBytes: 8, recursive: false),
                 pickChildFile: nil),
        CaseSpec(id: "regular-file-as-root", files: ["only.txt": Data("12".utf8)],
                 pick: .init(title: "Import", extensions: nil, maxFiles: 4, maxBytes: 8, maxTotalBytes: 16, recursive: false),
                 pickChildFile: "only.txt"),
    ]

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
    let pick = MacFiles.FolderPick(
        title: "Secure Import",
        extensions: [".txt"],
        maxFiles: 8,
        maxBytes: 1024,
        maxTotalBytes: 4096,
        recursive: true
    )

    let fdBefore = openFDCount()

    // 1. Symlinked root directory refused.
    let realTarget = base.appendingPathComponent("real-target", isDirectory: true)
    try writeTree(realTarget, ["ok.txt": Data("ok".utf8)])
    let rootLink = base.appendingPathComponent("root-link", isDirectory: true)
    try FileManager.default.createSymbolicLink(at: rootLink, withDestinationURL: realTarget)
    expect(runFolderTransfer(rootLink, pick: pick, bridge: bridge, id: "sec-root-link", scratchDir: scratch) == .failed,
           "symlinked root directory refused")
    expect(bridge.committedItems(for: "sec-root-link") == nil, "symlinked root committed nothing")

    // 2. Symlinked ancestor directory refused.
    let ancestorLink = base.appendingPathComponent("ancestor-link", isDirectory: true)
    try FileManager.default.createSymbolicLink(at: ancestorLink, withDestinationURL: base)
    let throughAncestor = ancestorLink.appendingPathComponent("real-target", isDirectory: true)
    expect(runFolderTransfer(throughAncestor, pick: pick, bridge: bridge, id: "sec-ancestor-link", scratchDir: scratch) == .failed,
           "symlinked ancestor directory refused")

    // 3. Symlinked file inside folder refused (zero escape outside root).
    let fileLinkRoot = base.appendingPathComponent("file-link-root", isDirectory: true)
    try writeTree(fileLinkRoot, ["ok.txt": Data("ok".utf8)])
    try FileManager.default.createSymbolicLink(
        at: fileLinkRoot.appendingPathComponent("escape.txt"),
        withDestinationURL: outside.appendingPathComponent("secret.txt")
    )
    expect(runFolderTransfer(fileLinkRoot, pick: pick, bridge: bridge, id: "sec-file-link", scratchDir: scratch) == .failed,
           "symlinked file inside folder refused")
    expect(bridge.committedItems(for: "sec-file-link") == nil && bridge.wasReleased("sec-file-link"),
           "symlinked file released transfer without committing")

    // 4. Symlinked subdirectory inside folder refused.
    let dirLinkRoot = base.appendingPathComponent("dir-link-root", isDirectory: true)
    try writeTree(dirLinkRoot, ["ok.txt": Data("ok".utf8)])
    try FileManager.default.createSymbolicLink(
        at: dirLinkRoot.appendingPathComponent("linked-sub"),
        withDestinationURL: outside
    )
    expect(runFolderTransfer(dirLinkRoot, pick: pick, bridge: bridge, id: "sec-dir-link", scratchDir: scratch) == .failed,
           "symlinked subdirectory refused")

    // 5. macOS .app package bundle as root refused.
    let rootPkg = base.appendingPathComponent("RootBundle.app", isDirectory: true)
    try writeTree(rootPkg, [
        "Contents/Info.plist": Data("<plist/>".utf8),
        "inside.txt": Data("bundle-secret".utf8),
    ])
    expect(runFolderTransfer(rootPkg, pick: pick, bridge: bridge, id: "sec-root-pkg", scratchDir: scratch) == .failed,
           "macOS .app package root refused")

    // 6. macOS .app package bundle inside recursive folder is NOT traversed.
    let pkgParent = base.appendingPathComponent("pkg-parent", isDirectory: true)
    try writeTree(pkgParent, [
        "ok.txt": Data("visible".utf8),
        "Nested.app/Contents/Info.plist": Data("<plist/>".utf8),
        "Nested.app/inside.txt": Data("must-not-import".utf8),
    ])
    expect(runFolderTransfer(pkgParent, pick: pick, bridge: bridge, id: "sec-nested-pkg", scratchDir: scratch) == .imported,
           "folder containing macOS .app bundle imports regular files without descending into package")
    let pkgItems = bridge.committedItems(for: "sec-nested-pkg") ?? []
    expect(pkgItems.map(\.name) == ["ok.txt"], "macOS .app bundle was not traversed: \(pkgItems.map(\.name))")

    // 7. 0111 execute-only ancestor directory works via O_SEARCH | O_DIRECTORY | O_NOFOLLOW.
    let execOnlyAncestor = base.appendingPathComponent("exec-only-ancestor", isDirectory: true)
    let insideExecOnly = execOnlyAncestor.appendingPathComponent("selected-folder", isDirectory: true)
    try writeTree(insideExecOnly, ["sub/note.txt": Data("through-0111".utf8)])
    try FileManager.default.setAttributes([.posixPermissions: 0o111], ofItemAtPath: execOnlyAncestor.path)
    defer { try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execOnlyAncestor.path) }
    let execOutcome = runFolderTransfer(insideExecOnly, pick: pick, bridge: bridge, id: "sec-0111", scratchDir: scratch)
    try? FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: execOnlyAncestor.path)
    expect(execOutcome == .imported,
           "0111 execute-only ancestor directory succeeds via O_SEARCH")
    let execItems = bridge.committedItems(for: "sec-0111") ?? []
    expect(execItems.map(\.name) == ["sub/note.txt"] && execItems[0].data == Data("through-0111".utf8),
           "0111 ancestor imported expected file")

    // 8. FIFO inside folder refused without blocking.
    let fifoRoot = base.appendingPathComponent("fifo-root", isDirectory: true)
    try writeTree(fifoRoot, ["ok.txt": Data("ok".utf8)])
    let fifoPath = fifoRoot.appendingPathComponent("pipe.txt").path
    expect(mkfifo(fifoPath, 0o600) == 0, "created test FIFO")
    expect(runFolderTransfer(fifoRoot, pick: pick, bridge: bridge, id: "sec-fifo", scratchDir: scratch) == .failed,
           "FIFO inside folder refused without blocking")

    // 9. Unreadable file (chmod 000) reports .denied and cleans up earlier files.
    let deniedRoot = base.appendingPathComponent("denied-root", isDirectory: true)
    try writeTree(deniedRoot, ["a.txt": Data("ok".utf8), "b.txt": Data("secret".utf8)])
    let unreadable = deniedRoot.appendingPathComponent("b.txt")
    try FileManager.default.setAttributes([.posixPermissions: 0o000], ofItemAtPath: unreadable.path)
    defer { try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path) }
    if geteuid() != 0 {
        let deniedOutcome = runFolderTransfer(deniedRoot, pick: pick, bridge: bridge, id: "sec-denied", scratchDir: scratch)
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path)
        expect(deniedOutcome == .denied,
               "chmod 000 file reports denied")
        expect(bridge.committedItems(for: "sec-denied") == nil && bridge.wasReleased("sec-denied") && !bridge.hasStaged(for: "sec-denied"),
               "denied batch rolled back earlier staged file")
    } else {
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: unreadable.path)
    }

    // 10. Mid-copy file growth fails whole batch and cleans up earlier snapshot.
    let growthRoot = base.appendingPathComponent("growth-root", isDirectory: true)
    try writeTree(growthRoot, ["a.txt": Data("1234".utf8), "b.txt": Data("5678".utf8)])
    let growthOutcome = runFolderTransfer(growthRoot, pick: pick, bridge: bridge, id: "sec-growth", scratchDir: scratch, onBegin: { _, name in
        if name == "b.txt" {
            try? Data("56789".utf8).write(to: growthRoot.appendingPathComponent("b.txt"))
        }
    })
    expect(growthOutcome == .failed, "mid-copy growth failed")
    expect(bridge.committedItems(for: "sec-growth") == nil && bridge.wasReleased("sec-growth") && !bridge.hasStaged(for: "sec-growth"),
           "mid-copy growth discarded earlier snapshot")

    // 11. Fail-closed entryResourceFlags rejects missing paths instead of returning (false, false).
    var missingFlagsThrew = false
    do {
        _ = try MacFolderImport.entryResourceFlags(
            path: base.appendingPathComponent("does-not-exist-fail-closed.txt").path,
            isDirectory: false
        )
    } catch {
        missingFlagsThrew = true
    }
    expect(missingFlagsThrew, "entryResourceFlags fails closed when resource values cannot be read")

    // 12. Real Finder alias file (bookmark file) rejected during scan, via TOCTOU swap, and directly on fd.
    let aliasTarget = outside.appendingPathComponent("secret.txt")
    let aliasData = try aliasTarget.bookmarkData(
        options: .suitableForBookmarkFile,
        includingResourceValuesForKeys: nil,
        relativeTo: nil
    )

    // 12a. Real Finder alias present during scan -> rejected whole-batch with zero staged files.
    let aliasScanRoot = base.appendingPathComponent("alias-scan-root", isDirectory: true)
    try writeTree(aliasScanRoot, ["a.txt": Data("ok".utf8)])
    let scanAliasURL = aliasScanRoot.appendingPathComponent("alias.txt")
    try URL.writeBookmarkData(aliasData, to: scanAliasURL)
    let aliasScanOutcome = runFolderTransfer(aliasScanRoot, pick: pick, bridge: bridge, id: "sec-alias-scan", scratchDir: scratch)
    expect(aliasScanOutcome == .failed, "real Finder alias inside folder rejected during scan")
    expect(bridge.committedItems(for: "sec-alias-scan") == nil &&
           bridge.finishCount(for: "sec-alias-scan") == 0 &&
           bridge.wasReleased("sec-alias-scan") &&
           !bridge.hasStaged(for: "sec-alias-scan"),
           "Finder alias scan rejection left zero staged files")

    // 12b. Direct descriptor verification rejects real Finder alias fd and kIsAlias com.apple.FinderInfo xattr.
    let aliasFD = Darwin.open(scanAliasURL.path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC)
    expect(aliasFD >= 0, "opened real Finder alias file for descriptor verification")
    defer { if aliasFD >= 0 { Darwin.close(aliasFD) } }
    var descriptorAliasRejected = false
    do {
        try MacFolderImport.verifyRegularFileDescriptor(aliasFD)
    } catch {
        descriptorAliasRejected = true
    }
    expect(descriptorAliasRejected, "verifyRegularFileDescriptor rejected real Finder alias descriptor")

    let xattrAliasURL = base.appendingPathComponent("xattr-alias.txt")
    try Data("pretend-regular".utf8).write(to: xattrAliasURL)
    var finderInfo = [UInt8](repeating: 0, count: 32)
    finderInfo[8] = 0x80 // kIsAlias (0x8000 big-endian in finderFlags bytes 8..9)
    finderInfo[9] = 0x00
    let setRes = finderInfo.withUnsafeBytes { raw -> Int32 in
        setxattr(xattrAliasURL.path, "com.apple.FinderInfo", raw.baseAddress, raw.count, 0, 0)
    }
    expect(setRes == 0, "set com.apple.FinderInfo kIsAlias xattr on test file")
    let xattrFD = Darwin.open(xattrAliasURL.path, O_RDONLY | O_NOFOLLOW | O_CLOEXEC)
    expect(xattrFD >= 0, "opened kIsAlias xattr file")
    defer { if xattrFD >= 0 { Darwin.close(xattrFD) } }
    var xattrAliasRejected = false
    do {
        try MacFolderImport.rejectFinderAliasXattr(on: xattrFD)
    } catch {
        xattrAliasRejected = true
    }
    expect(xattrAliasRejected, "rejectFinderAliasXattr rejected descriptor with com.apple.FinderInfo kIsAlias bit")

    // 12c. Real Finder alias swapped in between Phase 1 scan and Phase 2 copy (TOCTOU) -> rejected whole-batch.
    let aliasToctouRoot = base.appendingPathComponent("alias-toctou-root", isDirectory: true)
    try writeTree(aliasToctouRoot, ["a.txt": Data("early".utf8), "b.txt": Data("victim".utf8)])
    let toctouTarget = aliasToctouRoot.appendingPathComponent("b.txt")
    let aliasToctouOutcome = runFolderTransfer(
        aliasToctouRoot,
        pick: pick,
        bridge: bridge,
        id: "sec-alias-toctou",
        scratchDir: scratch,
        onBegin: { _, name in
            if name == "a.txt" {
                try? FileManager.default.removeItem(at: toctouTarget)
                try? URL.writeBookmarkData(aliasData, to: toctouTarget)
            }
        }
    )
    expect(aliasToctouOutcome == .failed, "TOCTOU swap of regular file to real Finder alias rejected")
    expect(bridge.committedItems(for: "sec-alias-toctou") == nil &&
           bridge.finishCount(for: "sec-alias-toctou") == 0 &&
           bridge.wasReleased("sec-alias-toctou") &&
           !bridge.hasStaged(for: "sec-alias-toctou"),
           "TOCTOU Finder alias swap left zero staged files")

    // 13. Multi-chunk same-size in-place overwrite during copy -> rejected before finishImport with zero staged files.
    let overwriteRoot = base.appendingPathComponent("overwrite-root", isDirectory: true)
    let multiChunkPayload = Data((0..<((64 << 10) + 19)).map { UInt8(truncatingIfNeeded: $0) })
    try writeTree(overwriteRoot, [
        "a.txt": Data("earlier-staged".utf8),
        "big.txt": multiChunkPayload,
    ])
    let bigPick = MacFiles.FolderPick(
        title: "Multi-Chunk Import",
        extensions: [".txt"],
        maxFiles: 4,
        maxBytes: Int64(multiChunkPayload.count) + 64,
        maxTotalBytes: Int64(multiChunkPayload.count) + 1024,
        recursive: false
    )
    let bigURL = overwriteRoot.appendingPathComponent("big.txt")
    let overwriteLock = NSLock()
    var currentFile = ""
    var mutatedInPlace = false
    let overwriteOutcome = runFolderTransfer(
        overwriteRoot,
        pick: bigPick,
        bridge: bridge,
        id: "sec-same-size-overwrite",
        scratchDir: scratch,
        onBegin: { _, name in
            overwriteLock.withLock { currentFile = name }
        },
        onWrite: { _, _ in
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
                _ = patch.withUnsafeBytes { raw in
                    Darwin.pwrite(wfd, raw.baseAddress!, raw.count, 0)
                }
                if hasStat {
                    let bumped = timespec(tv_sec: st.st_mtimespec.tv_sec + 2, tv_nsec: st.st_mtimespec.tv_nsec)
                    var times = [st.st_atimespec, bumped]
                    _ = futimens(wfd, &times)
                }
            }
        }
    )
    expect(overwriteLock.withLock { mutatedInPlace }, "same-size in-place overwrite hook fired during multi-chunk copy")
    expect(overwriteOutcome == .failed, "multi-chunk same-size in-place overwrite failed whole batch")
    expect(!bridge.finishedFiles(for: "sec-same-size-overwrite").contains("big.txt"),
           "same-size overwritten file did not reach finishImport")
    expect(bridge.committedItems(for: "sec-same-size-overwrite") == nil &&
           bridge.finishCount(for: "sec-same-size-overwrite") == 0 &&
           bridge.wasReleased("sec-same-size-overwrite") &&
           !bridge.hasStaged(for: "sec-same-size-overwrite"),
           "same-size overwrite left zero staged files")

    // 14. 8,192-entry scan cap overflow rejected cleanly with zero staged files.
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
    expect(bridge.committedItems(for: "sec-scan-cap") == nil &&
           bridge.finishCount(for: "sec-scan-cap") == 0 &&
           bridge.wasReleased("sec-scan-cap") &&
           !bridge.hasStaged(for: "sec-scan-cap"),
           "scan cap overflow left zero staged files")

    // 15. NSFileCoordinator read coordination is exercised on folder-file copies.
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
    expect(coordCounts.relinquishes >= 1 && coordCounts.reacquires >= 1,
           "NSFileCoordinator coordinated read on folder file (relinquishes=\(coordCounts.relinquishes), reacquires=\(coordCounts.reacquires))")
    expect((bridge.committedItems(for: "sec-coordinated") ?? []).first?.data == Data("coordinated-bytes".utf8),
           "coordinated folder-file bytes match")

    // 16. Go-side cancellation right before finishMultiImport maps to .cancelled (while real error stays .failed).
    let cancelFinishRoot = base.appendingPathComponent("cancel-finish-root", isDirectory: true)
    try writeTree(cancelFinishRoot, ["a.txt": Data("ok".utf8)])
    let goCancelOutcome = runFolderTransfer(
        cancelFinishRoot,
        pick: pick,
        bridge: bridge,
        id: "sec-go-cancel-finish",
        scratchDir: scratch,
        onFinishMulti: { id in
            bridge.markGoCancelled(id)
            throw NSError(domain: "Bridge", code: 4, userInfo: [NSLocalizedDescriptionKey: "transfer closed by runtime"])
        }
    )
    expect(goCancelOutcome == .cancelled,
           "Go-side cancellation right before finishMultiImport mapped to .cancelled (got \(goCancelOutcome))")
    expect(bridge.committedItems(for: "sec-go-cancel-finish") == nil &&
           bridge.finishCount(for: "sec-go-cancel-finish") == 0 &&
           bridge.wasReleased("sec-go-cancel-finish") &&
           !bridge.hasStaged(for: "sec-go-cancel-finish"),
           "Go-side cancellation before finishMultiImport cleaned up staged files")

    let realFailOutcome = runFolderTransfer(
        cancelFinishRoot,
        pick: pick,
        bridge: bridge,
        id: "sec-real-fail-finish",
        scratchDir: scratch,
        onFinishMulti: { _ in
            throw NSError(domain: "Bridge", code: 4, userInfo: [NSLocalizedDescriptionKey: "disk full"])
        }
    )
    expect(realFailOutcome == .failed,
           "non-cancellation finishMultiImport error remained .failed (got \(realFailOutcome))")
    expect(bridge.committedItems(for: "sec-real-fail-finish") == nil &&
           bridge.wasReleased("sec-real-fail-finish") &&
           !bridge.hasStaged(for: "sec-real-fail-finish"),
           "non-cancellation finishMultiImport error cleaned up staged files")

    // 17. Zero leaked file descriptors across all security runs.
    let fdAfter = openFDCount()
    if fdBefore >= 0 && fdAfter >= 0 {
        expect(fdAfter <= fdBefore + 4, "no leaked file descriptors (before=\(fdBefore), after=\(fdAfter))")
    }
}

func checkPanelLifecycleAndCancellation(in base: URL) throws {
    let dir = base.appendingPathComponent("lifecycle-tree", isDirectory: true)
    try writeTree(dir, [
        "a.txt": Data(repeating: 0x41, count: 4096),
        "b.txt": Data(repeating: 0x42, count: 4096),
    ])
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 480, height: 320),
                         styleMask: [.titled, .closable], backing: .buffered, defer: false)
    owner.isReleasedWhenClosed = false
    defer { owner.orderOut(nil) }

    // 1. Verify NSOpenPanel configuration + user cancel + single-active-panel guard.
    var capturedPanel: NSOpenPanel?
    var pendingPanelDone: MacFilePanel.MultiSelection?
    let panel = MacFilePanel(presentMultiple: { sheet, _, done in
        capturedPanel = sheet as? NSOpenPanel
        pendingPanelDone = done
    })
    let bridge = MemoryMultiBridge()
    let streams = bridge.makeStreams()
    let pick = MacFiles.FolderPick(title: "Pick Project Folder", extensions: [".txt"],
                                   maxFiles: 4, maxBytes: 16384, maxTotalBytes: 32768, recursive: true)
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

    // Single-active-panel guard: a second concurrent request fails without disturbing the active one.
    let secondStream = MacFileStream(streams, id: "panel-second", directory: base.path)
    var secondOutcome: MacFileOutcome?
    panel.show(.folderPick(pick), on: owner, stream: secondStream, folderImportSupported: true) { outcome, _ in
        secondOutcome = outcome
    }
    expect(secondOutcome == .failed && bridge.wasReleased("panel-second"),
           "concurrent folderPick fails while panel is active and releases second ticket")

    // User cancels panel; double callback settles once.
    pendingPanelDone?(.cancel, [])
    pendingPanelDone?(.OK, [dir])
    expect(cancelSettlements == 1 && cancelOutcome == .cancelled && bridge.wasReleased("panel-cancel"),
           "user cancel settles once as cancelled and releases ticket")

    // 2. Mid-stream cancellation via Cancel / stream.cancel -> single settlement, zero committed, released.
    let midStateLock = NSLock()
    var midWriteEntered = false
    let unblockWrite = DispatchSemaphore(value: 0)
    let cancelStreams = bridge.makeStreams(
        onWrite: { id, _ in
            if id == "mid-cancel" {
                midStateLock.withLock { midWriteEntered = true }
                _ = unblockWrite.wait(timeout: .now() + 5)
            }
        },
        onCancel: { id in
            if id == "mid-cancel" { unblockWrite.signal() }
        }
    )
    let autoPanel = MacFilePanel(presentMultiple: { _, _, done in done(.OK, [dir]) })
    let midStream = MacFileStream(cancelStreams, id: "mid-cancel", directory: base.path)
    var midOutcomes: [MacFileOutcome] = []
    autoPanel.show(.folderPick(pick), on: owner, stream: midStream, folderImportSupported: true) { outcome, _ in
        midOutcomes.append(outcome)
    }
    awaitUI("mid-cancel reached writeImport") { midStateLock.withLock { midWriteEntered } }
    midStream.cancel()
    awaitUI("mid-stream cancel settled") { !midOutcomes.isEmpty && !autoPanel.isBusy }
    expect(midOutcomes == [.cancelled] && bridge.finishCount(for: "mid-cancel") == 0 && bridge.wasReleased("mid-cancel"),
           "mid-stream cancel settled once as cancelled without committing")

    // 3. Window close / owner loss during copy cancels and cleans up cleanly.
    let ownerStateLock = NSLock()
    var ownerWriteEntered = false
    let ownerUnblock = DispatchSemaphore(value: 0)
    let ownerStreams = bridge.makeStreams(
        onWrite: { id, _ in
            if id == "owner-close" {
                ownerStateLock.withLock { ownerWriteEntered = true }
                _ = ownerUnblock.wait(timeout: .now() + 5)
            }
        },
        onCancel: { id in
            if id == "owner-close" { ownerUnblock.signal() }
        }
    )
    let closingWindow = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 400, height: 240),
                                 styleMask: [.titled, .closable], backing: .buffered, defer: false)
    closingWindow.isReleasedWhenClosed = false
    let closeStream = MacFileStream(ownerStreams, id: "owner-close", directory: base.path)
    var closeOutcomes: [MacFileOutcome] = []
    autoPanel.show(.folderPick(pick), on: closingWindow, stream: closeStream, folderImportSupported: true) { outcome, _ in
        closeOutcomes.append(outcome)
    }
    awaitUI("owner-close reached writeImport") { ownerStateLock.withLock { ownerWriteEntered } }
    autoPanel.ownerLost(closingWindow)
    awaitUI("owner loss settled") { !closeOutcomes.isEmpty && !autoPanel.isBusy }
    expect(closeOutcomes == [.cancelled] && bridge.finishCount(for: "owner-close") == 0 && bridge.wasReleased("owner-close"),
           "owner loss cancelled copy and cleaned up")
    closingWindow.orderOut(nil)

    // 4. cancelAll (teardown) during copy cancels cleanly without blocking main thread.
    let stopStateLock = NSLock()
    var stopWriteEntered = false
    let stopUnblock = DispatchSemaphore(value: 0)
    let stopStreams = bridge.makeStreams(
        onWrite: { id, _ in
            if id == "stop-teardown" {
                stopStateLock.withLock { stopWriteEntered = true }
                _ = stopUnblock.wait(timeout: .now() + 5)
            }
        },
        onCancel: { id in
            if id == "stop-teardown" { stopUnblock.signal() }
        }
    )
    let stopStream = MacFileStream(stopStreams, id: "stop-teardown", directory: base.path)
    var stopOutcomes: [MacFileOutcome] = []
    autoPanel.show(.folderPick(pick), on: owner, stream: stopStream, folderImportSupported: true) { outcome, _ in
        stopOutcomes.append(outcome)
    }
    awaitUI("stop-teardown reached writeImport") { stopStateLock.withLock { stopWriteEntered } }
    autoPanel.cancelAll()
    awaitUI("teardown cancelAll settled") { !stopOutcomes.isEmpty && !autoPanel.isBusy }
    expect(stopOutcomes == [.cancelled] && bridge.finishCount(for: "stop-teardown") == 0 && bridge.wasReleased("stop-teardown"),
           "teardown cancelAll cancelled copy and released ticket")
}

func checkHelloAndLegacyDowngrade(in base: URL) throws {
    let rootScreen = #"{"route":"/","title":"Folder Legacy","actions":[{"id":"import-folder","label":"Import Folder","primary":true}]}"#
    let folderReq = #"{"id":"import-folder","folderPick":{"title":"Choose Folder","extensions":[".txt"],"maxFiles":4,"maxBytes":1024,"maxTotalBytes":4096,"recursive":true}}"#

    // 1. Custom stream host without finishMultiImport omits folder-import and refuses folderPick as unsupported.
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
                expect(ops["files/v1"] == ["stream", "drop", "bookmarks"],
                       "stream host without finishMultiImport omits multi-import and folder-import")
                return #"{"version":1,"connection":"no-multi","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks"]}}}"#
            case "open":
                return #"{"version":1,"instance":"nm-1","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").first(where: { $0["requestId"] as? String == req }) != nil {
                    return #"{"version":1,"fileId":"nm-folder-1","response":{"version":1,"files":"# + folderReq + "}}"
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
        awaitUI("folderPick refused as unsupported without finishMultiImport") {
            !renderer.isBusy && log.matching("file-result").count == 1
        }
        let status = (log.matching("file-result")[0]["fileResult"] as? [String: Any])?["status"] as? String
        expect(status == "unsupported" && !pickerOpened,
               "folderPick refused as unsupported without opening NSOpenPanel when finishMultiImport is nil")
    }

    // 2. Selective legacy hello downgrade modes strip ONLY folder-import while preserving all other ops.
    let modes = [
        "named-folder-import-error",
        "requires-stream-error",
        "generic-files-error",
        "omitted-folder-import-in-contract",
        "contract-omitted",
    ]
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
                    expect(fileOps == ["stream", "drop", "bookmarks", "multi-import", "folder-import"],
                           "initial hello advertises folder-import alongside stream, drop, bookmarks, multi-import (" + mode + ")")
                }
                if mode == "omitted-folder-import-in-contract" {
                    return #"{"version":1,"connection":"legacy-fi","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks","multi-import"]}}}"#
                }
                if mode == "contract-omitted" {
                    return #"{"version":1,"connection":"legacy-fi"}"#
                }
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
                expect(fileOps == ["stream", "drop", "bookmarks", "multi-import"],
                       "selective downgrade strips ONLY folder-import while preserving stream, drop, bookmarks, multi-import (" + mode + ")")
                expect(ops["clipboard/v1"] == ["read", "write", "read-image", "write-image", "read-files", "write-files"] &&
                       ops["open-url/v1"] == ["open"] &&
                       ops["sharing/v1"] == ["text", "files"] &&
                       ops["print/v1"] == ["pdf"],
                       "selective folder-import downgrade preserves all other operations (" + mode + ")")
                return #"{"version":1,"connection":"legacy-fi","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","bookmarks","multi-import"]}}}"#
            case "open":
                return #"{"version":1,"instance":"legacy-1","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").first(where: { $0["requestId"] as? String == req }) != nil {
                    return #"{"version":1,"fileId":"legacy-fi-1","response":{"version":1,"files":"# + folderReq + "}}"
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
        awaitUI("folderPick refused as unsupported on " + mode) {
            !renderer.isBusy && log.matching("file-result").count == 1
        }
        let status = (log.matching("file-result")[0]["fileResult"] as? [String: Any])?["status"] as? String
        expect(status == "unsupported" && !pickerOpened,
               "folderPick refused as unsupported without opening NSOpenPanel on " + mode)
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

func TestMacFolderImportAdapter(t *testing.T) {
	exe := compileMacSwift(t, folderImportAdapterChecks)
	dir := t.TempDir()
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(dir, "security", "exec-only-ancestor"), 0o700)
		_ = os.Chmod(filepath.Join(dir, "security", "denied-root", "b.txt"), 0o600)
		_ = os.Chmod(filepath.Join(dir, "exec-only-ancestor"), 0o700)
		_ = os.Chmod(filepath.Join(dir, "denied-root", "b.txt"), 0o600)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("macOS folder-import adapter checks failed: %v\n%s", err, out)
	}
}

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
    while !condition() && Date() < deadline {
        RunLoop.current.run(until: Date().addingTimeInterval(0.01))
    }
    expect(condition(), message)
}

final class RPCClient {
    private let lock = NSLock()

    func call(_ payload: [String: Any]) throws -> [String: Any] {
        try lock.withLock {
            var line = try JSONSerialization.data(withJSONObject: payload)
            line.append(0x0A)
            FileHandle.standardOutput.write(line)
            guard let responseLine = readLine(strippingNewline: true) else {
                throw NSError(domain: "RPC", code: 1, userInfo: [NSLocalizedDescriptionKey: "RPC pipe closed"])
            }
            return try JSONSerialization.jsonObject(with: Data(responseLine.utf8)) as! [String: Any]
        }
    }
}

_ = NSApplication.shared
let dataDir = CommandLine.arguments[1]
let validFolderURL = URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true)
let symlinkFolderURL = URL(fileURLWithPath: CommandLine.arguments[3], isDirectory: true)

let rpc = RPCClient()
let streams = GofastrMacFileStreams(
    chunkSize: 32 << 10,
    beginImport: { id, dir, name, mediaType in
        let res = try rpc.call(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 1, userInfo: [NSLocalizedDescriptionKey: err]) }
    },
    writeImport: { id, data in
        let res = try rpc.call(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 2, userInfo: [NSLocalizedDescriptionKey: err]) }
    },
    finishImport: { id in
        let res = try rpc.call(["op": "finishImport", "id": id])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 3, userInfo: [NSLocalizedDescriptionKey: err]) }
    },
    finishMultiImport: { id in
        let res = try rpc.call(["op": "finishMultiImport", "id": id])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 4, userInfo: [NSLocalizedDescriptionKey: err]) }
    },
    readExport: { _ in Data() },
    check: { id in
        let res = try rpc.call(["op": "check", "id": id])
        if let err = res["error"] as? String { throw NSError(domain: "Bridge", code: 5, userInfo: [NSLocalizedDescriptionKey: err]) }
    },
    cancel: { id in _ = try? rpc.call(["op": "cancel", "id": id]) },
    release: { id in _ = try? rpc.call(["op": "release", "id": id]) }
)

let backend = GofastrMacBackend(
    start: { _ in },
    stop: {},
    root: { "/files" },
    command: { raw in
        let res = try rpc.call(["op": "command", "raw": raw])
        if let err = res["error"] as? String { throw NSError(domain: "Runtime", code: 1, userInfo: [NSLocalizedDescriptionKey: err]) }
        return res["reply"] as! String
    },
    fileStreams: streams
)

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
    if let field = view as? NSTextField, field.stringValue.contains(needle) {
        return true
    }
    for sub in view.subviews {
        if containsText(sub, needle) { return true }
    }
    return false
}

// 1. Valid nested recursive folder import.
triggerAction("Import Folder")
awaitUI("valid folder import settled") {
    !renderer.isBusy && observedPanels == 1 && containsText(host.contentView!, "Imported 5 files")
}

// 2. Symlinked folder fails cleanly without invoking continuation.
triggerAction("Import Folder")
awaitUI("symlink folder import settled") {
    !renderer.isBusy && observedPanels == 2 && containsText(host.contentView!, "File access failed")
}

_ = try rpc.call(["op": "done"])
`

func TestMacFolderImportRoundTripWithRuntime(t *testing.T) {
	exe := compileMacSwift(t, runtimeFolderImportDriver)
	workDir := t.TempDir()
	dataDir := filepath.Join(workDir, "data")
	validDir := filepath.Join(workDir, "project")
	symlinkDir := filepath.Join(workDir, "symlink-project")
	outsideDir := filepath.Join(workDir, "outside")
	for _, d := range []string{dataDir, validDir, symlinkDir, outsideDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	largePayload := make([]byte, (80<<10)+13)
	for i := range largePayload {
		largePayload[i] = byte('a' + (i % 26))
	}

	tree := map[string][]byte{
		"root.txt":                       []byte("root-body"),
		"nested/deep/a.txt":              []byte("nested-a"),
		"a/b/c/d/leaf.txt":               []byte("depth-4"),
		"a/b/c/d/e/too_deep.txt":         []byte("depth-5-excluded"),
		"large.txt":                      largePayload,
		"empty.txt":                      {},
		"ignored.bin":                    bytes.Repeat([]byte("z"), 200_000),
		"Bundle.app/Contents/Info.plist": []byte("<plist/>"),
		"Bundle.app/inside.txt":          []byte("must-not-import"),
	}
	for rel, body := range tree {
		full := filepath.Join(validDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(symlinkDir, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outsideDir, "secret.txt"), filepath.Join(symlinkDir, "escape.txt")); err != nil {
		t.Fatal(err)
	}

	var (
		mu                sync.Mutex
		continuationCalls int
		importedNames     []string
		importedHashes    map[string]string
		leakedPath        string
	)

	app, err := nativeui.New("/files", nativeui.Route{
		Path: "/files",
		Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			if contract, ok := nativeui.RendererContract(ctx); !ok ||
				contract.Renderer != "appkit" ||
				contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation) != nativeui.SupportAvailable {
				t.Error("appkit contract did not negotiate files/v1 folder-import")
			}
			return nativeui.Screen{
				Title:   "Folder Import",
				Text:    "Ready",
				Actions: []nativeui.Action{{ID: "import-folder", Label: "Import Folder", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"import-folder": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Files: &nativeui.FileRequest{
					ID: "import-folder",
					FolderPick: &files.FolderPick{
						Title:         "Choose Project Folder",
						Extensions:    []string{".txt"},
						MaxFiles:      16,
						MaxBytes:      1 << 20,
						MaxTotalBytes: 2 << 20,
						Recursive:     true,
					},
				}}, nil
			},
		},
		Files: map[string]nativeui.FileRespond{
			"import-folder": func(_ context.Context, _ nativeui.Request, res nativeui.FileResult) (nativeui.Result, error) {
				// Remove source folder before reading handles to prove snapshots are private copies.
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
				importedNames = names
				importedHashes = hashes
				mu.Unlock()
				return nativeui.Result{Announcement: fmt.Sprintf("Imported %d files", len(names))}, nil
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

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, dataDir, validDir, symlinkDir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 1<<20), 4<<20)
	enc := json.NewEncoder(stdin)

	doneReceived := false
	for scanner.Scan() {
		var req map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			t.Fatalf("bad RPC from Swift: %v", err)
		}
		op, _ := req["op"].(string)
		resp := map[string]any{}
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
				resp["error"] = err.Error()
			} else {
				resp["reply"] = reply
			}
		case "beginImport":
			id, _ := req["id"].(string)
			dir, _ := req["dir"].(string)
			name, _ := req["name"].(string)
			mt, _ := req["mediaType"].(string)
			if err := macfilebind.BeginImport(id, dir, name, mt); err != nil {
				resp["error"] = err.Error()
			}
		case "writeImport":
			id, _ := req["id"].(string)
			b64, _ := req["data"].(string)
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				resp["error"] = err.Error()
			} else if err := macfilebind.WriteImport(id, raw); err != nil {
				resp["error"] = err.Error()
			}
		case "finishImport":
			id, _ := req["id"].(string)
			if err := macfilebind.FinishImport(id); err != nil {
				resp["error"] = err.Error()
			}
		case "finishMultiImport":
			id, _ := req["id"].(string)
			if err := macfilebind.FinishMultiImport(id); err != nil {
				resp["error"] = err.Error()
			}
		case "check":
			id, _ := req["id"].(string)
			if err := macfilebind.Check(id); err != nil {
				resp["error"] = err.Error()
			}
		case "cancel":
			id, _ := req["id"].(string)
			macfilebind.Cancel(id)
		case "release":
			id, _ := req["id"].(string)
			macfilebind.Release(id)
		case "done":
			doneReceived = true
			_ = enc.Encode(resp)
			goto finished
		}
		if err := enc.Encode(resp); err != nil {
			t.Fatalf("RPC reply failed: %v", err)
		}
	}
finished:
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Swift runtime driver failed: %v\nstderr:\n%s", err, stderr.String())
	}
	if !doneReceived {
		t.Fatalf("driver exited before done\nstderr:\n%s", stderr.String())
	}

	if leakedPath != "" {
		t.Fatalf("wire command leaked OS path: %s", leakedPath)
	}
	if continuationCalls != 1 {
		t.Fatalf("continuation calls = %d, want 1 (symlinked folder must not invoke continuation)", continuationCalls)
	}
	wantNames := []string{
		"a/b/c/d/leaf.txt",
		"empty.txt",
		"large.txt",
		"nested/deep/a.txt",
		"root.txt",
	}
	if !slices.Equal(importedNames, wantNames) {
		t.Fatalf("imported handle order = %v, want %v", importedNames, wantNames)
	}
	for _, name := range wantNames {
		sum := sha256.Sum256(tree[name])
		wantHash := hex.EncodeToString(sum[:])
		if importedHashes[name] != wantHash {
			t.Errorf("hash mismatch for %s: got %s, want %s", name, importedHashes[name], wantHash)
		}
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch directory retained files after Close and symlink rejection: %v, %v", entries, err)
	}
}
