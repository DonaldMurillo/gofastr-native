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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/macos/macfilebind"
)

func TestBookmarkWiringGuards(t *testing.T) {
	bookmarksSource, err := Sources.ReadFile("GofastrMacBookmarks.swift")
	if err != nil {
		t.Fatal(err)
	}
	macSource, err := Sources.ReadFile("GofastrMac.swift")
	if err != nil {
		t.Fatal(err)
	}
	streamsSource, err := Sources.ReadFile("GofastrMacFileStreams.swift")
	if err != nil {
		t.Fatal(err)
	}
	filesSource, err := Sources.ReadFile("GofastrMacFiles.swift")
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ name, source, body string }{
		{"uses O_SEARCH for root directory traversal", string(bookmarksSource), `Darwin.open("/", O_SEARCH | O_DIRECTORY | O_CLOEXEC)`},
		{"uses component-wise O_SEARCH | O_DIRECTORY | O_NOFOLLOW traversal", string(bookmarksSource), "Darwin.openat(currentFD, component, O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)"},
		{"opens regular files with O_RDONLY | O_NOFOLLOW | O_NONBLOCK", string(bookmarksSource), "Darwin.openat(parentFD, leaf, O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)"},
		{"verifies S_IFREG and inode on opened fd", string(bookmarksSource), "(st.st_mode & S_IFMT) == S_IFREG"},
		{"verifies canonical path with F_GETPATH", string(bookmarksSource), "fcntl(fd, F_GETPATH, &pathBuf)"},
		{"coordinates bookmarked reads with NSFileCoordinator", string(bookmarksSource), "stream.coordinateRead(at: resolvedURL)"},
		{"tracks pendingRollback synchronously for immediate cancel", string(bookmarksSource), "private var pendingRollback: MacBookmarkRollbackGuard?"},
		{"drains in-flight bookmark persistence on cancelAll", string(filesSource), "bookmarkPersistGroup.wait()"},
		{"writes store atomically with 0600, fsync, and renameat", string(bookmarksSource), "Darwin.renameat(dirFD, tempName, dirFD, Self.storeFileName)"},
		{"excludes store from backups", string(bookmarksSource), "rv.isExcludedFromBackup = true"},
		{"enforces 32-entry and 256 KiB store caps", string(bookmarksSource), "static let maxBookmarks = 32\n    static let maxStoreBytes = 256 << 10"},
		{"streams directly from validated file descriptor", string(streamsSource), "func importValidatedDescriptor("},
		{"advertises bookmarks under files/v1", string(macSource), `if backend.fileStreams != nil { operations["files/v1"] = ["stream", "drop", "bookmarks"] }`},
		{"selectively downgrades only bookmarks on legacy hello", string(macSource), "Self.downgradeBookmarkHelloOperations(currentOperations, for: result)"},
		{"tracks negotiated bookmarks support from hello contract", string(macSource), "self.bookmarksEnabled = macContractSupportsBookmarks(reply.contract, advertised: bookmarks)"},
		{"gates showFile bookmarks on negotiated capability", string(macSource), "bookmarksSupported: bookmarksEnabled && backend.fileStreams != nil"},
		{"checks effectiveOutcome.isImport on validation error", string(macSource), "if effectiveOutcome.isImport, error.code == \"validation\""},
		{"rolls back newly picked bookmarks when delivery is cancelled or rejected", string(macSource), "bookmarkRollback?.rollbackAfterRejection()"},
	} {
		t.Run(check.name, func(t *testing.T) {
			if !strings.Contains(check.source, check.body) {
				t.Fatalf("missing AppKit document bookmark guard: %s", check.name)
			}
		})
	}
}

func TestMacBookmarksSwiftZeroWarnings(t *testing.T) {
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

const bookmarkAdapterChecks = `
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

func makeMemoryStreams(
    chunkSize: Int = 32 << 10,
    onWrite: ((String, Data) -> Void)? = nil,
    onCancel: ((String) -> Void)? = nil,
    onRelease: ((String) -> Void)? = nil,
    includeMultiImport: Bool = false
) -> (GofastrMacFileStreams, () -> [String: (name: String, mediaType: String, data: Data)], () -> Set<String>) {
    let lock = NSLock()
    var staging: [String: (name: String, mediaType: String, data: Data)] = [:]
    var finished: [String: (name: String, mediaType: String, data: Data)] = [:]
    var cancelled: Set<String> = []

    let streams = GofastrMacFileStreams(
        chunkSize: chunkSize,
        beginImport: { id, _, name, mediaType in
            lock.withLock { staging[id] = (name, mediaType, Data()) }
        },
        writeImport: { id, data in
            lock.withLock {
                var entry = staging[id]!
                entry.data.append(data)
                staging[id] = entry
            }
            onWrite?(id, data)
        },
        finishImport: { id in
            lock.withLock {
                finished[id] = staging.removeValue(forKey: id)
            }
        },
        finishMultiImport: includeMultiImport ? { _ in } : nil,
        readExport: { _ in Data() },
        check: { id in
            if lock.withLock({ cancelled.contains(id) }) {
                throw CocoaError(.userCancelled)
            }
        },
        cancel: { id in
            lock.withLock { _ = cancelled.insert(id) }
            onCancel?(id)
        },
        release: { id in
            lock.withLock {
                _ = cancelled.insert(id)
                staging.removeValue(forKey: id)
            }
            onRelease?(id)
        }
    )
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

    // 1. Pick -> persist -> reload from disk -> verify permissions and backup exclusion.
    let pick = MacFiles.PickBookmark(title: "Pin report", extensions: [".txt"], maxBytes: 1 << 20)
    let created = store.createBookmark(for: docURL, pick: pick)
    guard case .bookmarkPicked(let pickedInfo) = created.outcome, let createdGuard = created.rollback else {
        expect(false, "pick valid file succeeded")
        return
    }
    createdGuard.commit()
    expect(pickedInfo.id.hasPrefix("bm-") && pickedInfo.id.count == 35, "opaque bm-<32 hex> ID")
    expect(pickedInfo.name == "report.txt" && pickedInfo.mediaType == "text/plain" &&
           pickedInfo.size == Int64(initialBytes.count) && pickedInfo.status == "active",
           "picked metadata matches file")

    var dirStat = stat()
    expect(lstat(storeDir.path, &dirStat) == 0 && (dirStat.st_mode & 0o777) == 0o700, "store dir mode is 0700")
    var fileStat = stat()
    expect(lstat(store.storeURL.path, &fileStat) == 0 && (fileStat.st_mode & 0o777) == 0o600, "store file mode is 0600")
    let rv = try store.storeURL.resourceValues(forKeys: [.isExcludedFromBackupKey])
    expect(rv.isExcludedFromBackup == true, "store file is excluded from backups")
    let leftoverTmps = try FileManager.default.contentsOfDirectory(atPath: storeDir.path).filter { $0.hasPrefix(".document-bookmarks-") }
    expect(leftoverTmps.isEmpty, "no temporary store files left behind")

    // 2. Reload through a brand-new MacBookmarkStore instance and reopen via stream.
    let reloaded = MacBookmarkStore(baseDirectory: storeDir)
    guard case .bookmarkListed(let listed1) = reloaded.listBookmarks(),
          listed1.count == 1, listed1[0] == pickedInfo else {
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
    expect(reopenedInfo1 == pickedInfo && getFinished()["reopen-1"]?.data == initialBytes,
           "reopen streamed exact multi-chunk bytes")

    // 3. In-place edit (same inode) updates stored size and streams updated content.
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
    expect(reopenedInfo2.size == Int64(updatedBytes.count) && getFinished()["reopen-2"]?.data == updatedBytes,
           "in-place edit streams new bytes and reports updated size")
    let storeAfterEdit = MacBookmarkStore(baseDirectory: storeDir)
    guard case .bookmarkListed(let listedAfterEdit) = storeAfterEdit.listBookmarks(),
          listedAfterEdit.count == 1 && listedAfterEdit[0].size == Int64(updatedBytes.count) else {
        expect(false, "updated size persisted on disk")
        return
    }

    // 4. MaxBytes overflow and extension mismatch fail cleanly while PRESERVING valid bookmark.
    let smallStream = MacFileStream(bridge, id: "reopen-small", directory: root.path)
    let smallOutcome = storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 4), stream: smallStream)
    expect(smallOutcome == .failed, "MaxBytes overflow returns plain failed without grantStatus")
    let wrongExtStream = MacFileStream(bridge, id: "reopen-ext", directory: root.path)
    let wrongExtOutcome = storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20, extensions: [".pdf"]), stream: wrongExtStream)
    expect(wrongExtOutcome == .failed, "extension mismatch on reopen returns plain failed without grantStatus")
    // Verify bookmark survived both failures!
    let verifyStream = MacFileStream(bridge, id: "reopen-preserved", directory: root.path)
    guard case .bookmarkReopened(let preserved) = storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: verifyStream),
          preserved.id == pickedInfo.id && getFinished()["reopen-preserved"]?.data == updatedBytes else {
        expect(false, "valid bookmark preserved after MaxBytes and extension failures")
        return
    }

    // 5. Unknown / forged bookmark IDs rejected.
    let unknownStream = MacFileStream(bridge, id: "reopen-unknown", directory: root.path)
    expect(storeAfterEdit.reopenBookmark(.init(bookmarkId: "bm-ffffffffffffffffffffffffffffffff", maxBytes: 1024), stream: unknownStream) == .bookmarkFailed(.expired),
           "unknown valid-format bookmark ID reports expired")
    for badID in ["", "../etc/passwd", "file:///etc/passwd", "UPPERCASE", "bm-123/456"] {
        let badStream = MacFileStream(bridge, id: "reopen-bad-\(badID.count)", directory: root.path)
        expect(storeAfterEdit.reopenBookmark(.init(bookmarkId: badID, maxBytes: 1024), stream: badStream) == .failed,
               "malformed bookmark ID rejected")
        expect(storeAfterEdit.forgetBookmark(.init(bookmarkId: badID)) == .failed,
               "malformed forget ID rejected")
    }

    // 6. chmod 000 -> list reports revoked; reopen returns denied/revoked AND prunes entry!
    expect(chmod(docURL.path, 0o000) == 0, "chmod 000 fixture")
    defer { _ = chmod(docURL.path, 0o600) }
    guard case .bookmarkListed(let revokedList) = storeAfterEdit.listBookmarks(),
          revokedList.count == 1 && revokedList[0].status == "revoked" else {
        expect(false, "chmod 000 bookmark lists as revoked")
        return
    }
    let revokedStream = MacFileStream(bridge, id: "reopen-revoked", directory: root.path)
    expect(storeAfterEdit.reopenBookmark(.init(bookmarkId: pickedInfo.id, maxBytes: 1 << 20), stream: revokedStream) == .bookmarkDenied(.revoked),
           "chmod 000 reopen returns denied + revoked")
    guard case .bookmarkListed(let afterRevokePrune) = storeAfterEdit.listBookmarks(), afterRevokePrune.isEmpty else {
        expect(false, "revoked bookmark pruned from store on reopen")
        return
    }
    expect(chmod(docURL.path, 0o600) == 0, "restore permissions")

    // 7. File deleted -> list reports expired; reopen returns failed/expired AND prunes entry!
    let delURL = docsDir.appendingPathComponent("delete-me.txt")
    try Data("gone soon".utf8).write(to: delURL)
    let delCreated = store.createBookmark(for: delURL, pick: pick)
    guard case .bookmarkPicked(let delInfo) = delCreated.outcome else { expect(false, "pick delete-me"); return }
    delCreated.rollback?.commit()
    try FileManager.default.removeItem(at: delURL)
    guard case .bookmarkListed(let delList) = store.listBookmarks(),
          delList.count == 1 && delList[0].status == "expired" else {
        expect(false, "deleted file lists as expired")
        return
    }
    let delStream = MacFileStream(bridge, id: "reopen-del", directory: root.path)
    expect(store.reopenBookmark(.init(bookmarkId: delInfo.id, maxBytes: 1024), stream: delStream) == .bookmarkFailed(.expired),
           "deleted file reopen returns failed + expired")
    guard case .bookmarkListed(let afterDelPrune) = store.listBookmarks(), afterDelPrune.isEmpty else {
        expect(false, "deleted bookmark pruned from store")
        return
    }

    // 8. File replaced with different inode -> expired + pruned!
    let replURL = docsDir.appendingPathComponent("replace-me.txt")
    try Data("original inode".utf8).write(to: replURL)
    let replCreated = store.createBookmark(for: replURL, pick: pick)
    guard case .bookmarkPicked(let replInfo) = replCreated.outcome else { expect(false, "pick replace-me"); return }
    replCreated.rollback?.commit()
    let newTmp = docsDir.appendingPathComponent("new-inode.txt")
    try Data("different inode".utf8).write(to: newTmp)
    expect(rename(newTmp.path, replURL.path) == 0, "atomic rename replaces inode")
    guard case .bookmarkListed(let replList) = store.listBookmarks(),
          replList.count == 1 && replList[0].status == "expired" else {
        expect(false, "inode-replaced file lists as expired")
        return
    }
    let replStream = MacFileStream(bridge, id: "reopen-repl", directory: root.path)
    expect(store.reopenBookmark(.init(bookmarkId: replInfo.id, maxBytes: 1024), stream: replStream) == .bookmarkFailed(.expired),
           "inode-replaced reopen returns failed + expired")
    guard case .bookmarkListed(let afterReplPrune) = store.listBookmarks(), afterReplPrune.isEmpty else {
        expect(false, "inode-replaced bookmark pruned")
        return
    }

    // 9. File replaced with symlink -> expired + pruned!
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
    expect(store.reopenBookmark(.init(bookmarkId: symInfo.id, maxBytes: 1024), stream: symStream) == .bookmarkFailed(.expired),
           "symlink-replaced file returns failed + expired")
    guard case .bookmarkListed(let afterSymPrune) = store.listBookmarks(), afterSymPrune.isEmpty else {
        expect(false, "symlink-replaced bookmark pruned")
        return
    }

    // 10. Direct symlink, ancestor symlink, directory, FIFO, Finder alias, wrong extension, and oversized pick rejected!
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

    for (label, badURL) in [
        ("direct symlink", directLink),
        ("ancestor symlink", ancestorLinkFile),
        ("directory", subDirAsTxt),
        ("FIFO", fifo),
        ("Finder alias", aliasFile),
        ("wrong extension", wrongExtFile),
    ] {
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

    // 11. 32-entry cap enforced cleanly without corrupting existing 32 entries.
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
    // Forget one and verify capacity opens back up.
    expect(store.forgetBookmark(.init(bookmarkId: ids[0])) == .bookmarkForgotten, "forget removes entry")
    expect(store.forgetBookmark(.init(bookmarkId: ids[0])) == .bookmarkForgotten, "forget is idempotent")
    expect(store.canAddBookmark(), "forgetting frees a slot")
    let afterForgetRes = store.createBookmark(for: extra, pick: pick)
    guard case .bookmarkPicked = afterForgetRes.outcome else {
        expect(false, "pick succeeds after forgetting one entry")
        return
    }
    afterForgetRes.rollback?.commit()

    // 12. Corrupt store fails closed without overwriting disk state!
    let corruptDir = root.appendingPathComponent("corrupt-store", isDirectory: true)
    try FileManager.default.createDirectory(at: corruptDir, withIntermediateDirectories: true)
    let corruptStore = MacBookmarkStore(baseDirectory: corruptDir)
    let corruptPayloads: [(String, Data)] = [
        ("invalid JSON", Data("{not valid json".utf8)),
        ("unknown field", Data(#"{"version":1,"bookmarks":[],"extra":true}"#.utf8)),
        ("wrong version", Data(#"{"version":2,"bookmarks":[]}"#.utf8)),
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
        expect(corruptStore.reopenBookmark(.init(bookmarkId: "bm-0123456789abcdef0123456789abcdef", maxBytes: 1024), stream: cStream) == .failed,
               "corrupt store (\(label)) fails reopen")
        expect(corruptStore.forgetBookmark(.init(bookmarkId: "bm-0123456789abcdef0123456789abcdef")) == .failed,
               "corrupt store (\(label)) fails forget")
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

    // A. Primary window: Go rejects PickBookmark with validation -> guaranteed rollback!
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
                if log.matching("action").contains(where: { $0["requestId"] as? String == req }) {
                    return #"{"version":1,"fileId":"bm-val-1","response":{"version":1,"files":"# + pickReq + "}}"
                }
                return #"{"version":1,"response":{"version":1,"announcement":"validation settled"}}"#
            case "file-result":
                if (input["fileResult"] as? [String: Any])?["status"] as? String == "completed" {
                    return #"{"version":1,"error":{"code":"validation","message":"Go rejected bookmark"}}"#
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
        renderer.start(directory: root.path, title: "Val Rollback")
        let host = NSApp.windows.first { $0.delegate === renderer }!
        defer { host.orderOut(nil); renderer.stop() }
        awaitUI("val root toolbar ready") { host.toolbar?.items.contains { $0.label == "Pin" } == true }
        let pinBtn = host.toolbar!.items.first { $0.label == "Pin" }!
        expect(NSApp.sendAction(pinBtn.action!, to: pinBtn.target, from: pinBtn), "trigger Pin")
        awaitUI("picker opened for validation test") { answer != nil }
        answer?(.OK, [sampleURL])
        awaitUI("validation rejection settled with failed fallback") {
            log.matching("file-result").count == 2
        }
        guard case .bookmarkListed(let afterVal) = store.listBookmarks(), afterVal.isEmpty else {
            expect(false, "Go validation rejection rolled back newly persisted bookmark")
            return
        }
    }

    // B. App sheet: close sheet after bookmark persisted, BEFORE file-result is sent -> rollback + zero orphans!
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
                if input["route"] as? String == "/sheet" {
                    return #"{"version":1,"instance":"i-sheet","screen":"# + sheetScreen + "}"
                }
                return #"{"version":1,"instance":"i-root","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if let act = log.matching("action").first(where: { $0["requestId"] as? String == req })?["action"] as? String {
                    if act == "sheet" {
                        return #"{"version":1,"response":{"version":1,"navigation":{"kind":"sheet","route":"/sheet"}}}"#
                    }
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
        // Select file AND immediately end the sheet before worker/main-thread delivery settles!
        let cb = answer!
        answer = nil
        cb(.OK, [sampleURL])
        host.endSheet(sheetWin)
        awaitUI("sheet closed and settled as cancelled") {
            host.attachedSheet == nil &&
                log.matching("file-result").contains {
                    ($0["fileResult"] as? [String: Any])?["status"] as? String == "cancelled"
                }
        }
        guard case .bookmarkListed(let afterSheetClose) = store.listBookmarks(), afterSheetClose.isEmpty else {
            expect(false, "closing app sheet before delivery rolled back newly persisted bookmark")
            return
        }
        holdNextCommand = false
    }

    // C. Secondary window: pick bookmark, close secondary window before delivery -> rollback + zero orphans!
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
                if input["route"] as? String == "/secondary" {
                    return #"{"version":1,"instance":"i-sec","screen":"# + secScreen + "}"
                }
                return #"{"version":1,"instance":"i-root","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if log.matching("action").contains(where: { $0["requestId"] as? String == req }) {
                    return #"{"version":1,"fileId":"bm-sec-1","response":{"version":1,"files":"# + pickReq + "}}"
                }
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
        // Deliver selection and immediately force-close the secondary window!
        cb(.OK, [sampleURL])
        sec.forceCloseAndDisconnect(sync: false)
        awaitUI("secondary window closed") { sec.isClosingOrClosed }
        // Give worker queue a moment to finish any in-flight work and verify zero orphans.
        var drained = false
        DispatchQueue.global().asyncAfter(deadline: .now() + 0.15) { DispatchQueue.main.async { drained = true } }
        awaitUI("worker drained after secondary close") { drained }
        guard case .bookmarkListed(let afterSecClose) = store.listBookmarks(), afterSecClose.isEmpty else {
            expect(false, "closing secondary window rolled back newly persisted bookmark")
            return
        }
    }

    // D. Mid-stream ReopenBookmark cancellation preserves valid bookmark and cleans transfer!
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
        let (streams, _, _) = makeMemoryStreams(
            onWrite: { id, _ in
                if id == "reopen-cancel-1" {
                    stateLock.withLock { isBlocked = true }
                    _ = unblock.wait(timeout: .now() + 5)
                }
            },
            onCancel: { id in
                stateLock.withLock { cancelledIDs.append(id) }
                unblock.signal()
            },
            onRelease: { id in
                stateLock.withLock { releasedIDs.append(id) }
            }
        )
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
                if log.matching("action").contains(where: { $0["requestId"] as? String == req }) {
                    return #"{"version":1,"fileId":"reopen-cancel-1","response":{"version":1,"files":"# + reopenReq + "}}"
                }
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
            host.attachedSheet == nil &&
                log.matching("file-result").contains { ($0["fileResult"] as? [String: String]) == ["status": "cancelled"] } &&
                stateLock.withLock { releasedIDs.contains("reopen-cancel-1") }
        }
        expect(stateLock.withLock { cancelledIDs.contains("reopen-cancel-1") }, "cancel forwarded to stream bridge")
        // Verify valid bookmark was NOT pruned by user cancellation!
        guard case .bookmarkListed(let stillPresent) = store.listBookmarks(),
              stillPresent.count == 1 && stillPresent[0].id == bigInfo.id && stillPresent[0].status == "active" else {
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
    let owner = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 120),
                         styleMask: [.titled], backing: .buffered, defer: false)

    // 1. Direct MacBookmarkPickTask race: worker finishes createBookmark and queues
    // main.async, then cancelForStop() runs BEFORE the main RunLoop pumps.
    do {
        let worker = DispatchQueue(label: "dev.gofastr.test.pick-race")
        var delivered: (MacFileOutcome, MacBookmarkRollbackGuard?)?
        var deliveryCount = 0
        let task = MacBookmarkPickTask(
            picker: NSOpenPanel(),
            owner: owner,
            worker: worker,
            store: store,
            pick: pick
        ) { outcome, rollback in
            deliveryCount += 1
            delivered = (outcome, rollback)
        }
        task.selected(.OK, [docURL])
        // Wait for worker to persist and enqueue main.async WITHOUT pumping RunLoop.
        worker.sync {}
        guard case .bookmarkListed(let beforeCancel) = store.listBookmarks(), beforeCancel.count == 1 else {
            expect(false, "worker persisted bookmark before cancelForStop")
            return
        }
        // Cancel BEFORE main.async runs -> must roll back synchronously right now!
        task.cancelForStop()
        expect(deliveryCount == 1 && delivered?.0 == .cancelled && delivered?.1 == nil,
               "cancelForStop delivers cancelled immediately")
        guard case .bookmarkListed(let afterCancel) = store.listBookmarks(), afterCancel.isEmpty else {
            expect(false, "cancelForStop rolled back persisted bookmark synchronously before main.async")
            return
        }
        // Pump RunLoop so queued main.async drains cleanly with no double delivery or revival.
        RunLoop.current.run(until: Date().addingTimeInterval(0.05))
        expect(deliveryCount == 1, "queued main.async does not double-deliver after cancelForStop")
        guard case .bookmarkListed(let afterPump) = store.listBookmarks(), afterPump.isEmpty else {
            expect(false, "store remains empty after main.async drains")
            return
        }
    }

    // 2. MacFilePanel.cancelAll() while bookmarkPickTask is persisting: must drain
    // in-flight worker persistence and leave zero orphaned bookmarks immediately!
    for i in 0..<20 {
        var selection: MacFilePanel.MultiSelection?
        let panel = MacFilePanel(presentMultiple: { _, _, cb in selection = cb })
        var gotOutcome: MacFileOutcome?
        panel.show(.pickBookmark(pick), on: owner, bookmarkStore: store, bookmarksSupported: true) { outcome, _ in
            gotOutcome = outcome
        }
        expect(selection != nil, "panel presented picker on iteration \(i)")
        let cb = selection!
        selection = nil
        cb(.OK, [docURL])
        // Cancel immediately while worker is persisting (no RunLoop pump!).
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

    // 3. Normal delivery disarms pendingRollback so valid picks are NEVER rolled back!
    do {
        let worker = DispatchQueue(label: "dev.gofastr.test.pick-normal")
        var deliveredOutcome: MacFileOutcome?
        var deliveredGuard: MacBookmarkRollbackGuard?
        let task = MacBookmarkPickTask(
            picker: NSOpenPanel(),
            owner: owner,
            worker: worker,
            store: store,
            pick: pick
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
        // Calling cancelForStop() after normal handoff must NOT roll back the handed-off bookmark.
        task.cancelForStop()
        guardObj.commit()
        guard case .bookmarkListed(let preserved) = store.listBookmarks(),
              preserved.count == 1 && preserved[0].id == info.id else {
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

    // Remove read permission from both ancestor directories (traverse-only 0111).
    expect(chmod(childDir.path, 0o111) == 0, "chmod 0111 child dir")
    expect(chmod(parentDir.path, 0o111) == 0, "chmod 0111 parent dir")
    defer {
        _ = chmod(parentDir.path, 0o755)
        _ = chmod(childDir.path, 0o755)
    }

    let store = MacBookmarkStore(baseDirectory: storeDir)
    let pick = MacFiles.PickBookmark(title: "Pin 0111", extensions: [".txt"], maxBytes: 4096)

    // Pick must succeed via O_SEARCH without needing directory-read permission.
    let created = store.createBookmark(for: readableFile, pick: pick)
    guard case .bookmarkPicked(let info) = created.outcome else {
        expect(false, "pickBookmark succeeds beneath traverse-only 0111 ancestor directories")
        return
    }
    created.rollback?.commit()
    expect(info.name == "note.txt" && info.size == Int64(payload.count), "0111 picked metadata matches")

    // List must report active.
    guard case .bookmarkListed(let listed) = store.listBookmarks(),
          listed.count == 1 && listed[0].id == info.id && listed[0].status == "active" else {
        expect(false, "listBookmarks reports active beneath 0111 ancestors")
        return
    }

    // Reopen must stream exact bytes.
    let (bridge, getFinished, _) = makeMemoryStreams()
    let stream = MacFileStream(bridge, id: "reopen-0111", directory: root.path)
    let reopened = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 4096), stream: stream)
    guard case .bookmarkReopened(let reopenedInfo) = reopened else {
        expect(false, "reopenBookmark succeeds beneath traverse-only 0111 ancestor directories")
        return
    }
    expect(reopenedInfo.id == info.id && getFinished()["reopen-0111"]?.data == payload,
           "reopenBookmark beneath 0111 streamed exact bytes")

    // Symlink beneath 0111 ancestor must STILL be rejected!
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

    // 1. Concurrent coordinated in-place same-length writer must block until reopenBookmark
    // finishes reading ALL chunks, preventing a torn/mixed read!
    let stateLock = NSLock()
    var writeChunkCount = 0
    var chunksSeenWhenWriterEntered = -1
    let writerGroup = DispatchGroup()

    let (bridge, getFinished, _) = makeMemoryStreams(
        chunkSize: 32 << 10,
        onWrite: { id, _ in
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
                        stateLock.withLock {
                            chunksSeenWhenWriterEntered = writeChunkCount
                        }
                        if let fh = try? FileHandle(forWritingTo: target) {
                            try? fh.truncate(atOffset: 0)
                            try? fh.write(contentsOf: newBytes)
                            try? fh.close()
                        }
                    }
                    expect(werr == nil, "coordinated writer succeeded without error")
                }
                // Give an uncoordinated writer ample time to tear between chunk 1 and chunk 2.
                Thread.sleep(forTimeInterval: 0.15)
            }
        }
    )

    let stream1 = MacFileStream(bridge, id: "coord-reopen-1", directory: root.path)
    let reopen1 = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 1 << 20), stream: stream1)
    writerGroup.wait()

    guard case .bookmarkReopened(let reopened1) = reopen1 else {
        expect(false, "coordinated reopen 1 succeeded")
        return
    }
    expect(stateLock.withLock { chunksSeenWhenWriterEntered == 2 },
           "NSFileCoordinator blocked concurrent writer until all chunks were read")
    expect(reopened1.size == Int64(size) && getFinished()["coord-reopen-1"]?.data == oldBytes,
           "reopenBookmark read 100% consistent pre-write bytes with zero tearing")

    // Second reopen after writer completed must read 100% newBytes.
    let stream2 = MacFileStream(bridge, id: "coord-reopen-2", directory: root.path)
    let reopen2 = store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 1 << 20), stream: stream2)
    guard case .bookmarkReopened(let reopened2) = reopen2 else {
        expect(false, "coordinated reopen 2 succeeded")
        return
    }
    expect(reopened2.size == Int64(size) && getFinished()["coord-reopen-2"]?.data == newBytes,
           "subsequent reopenBookmark read 100% consistent post-write bytes")

    // 2. Cancelling a reopenBookmark blocked waiting on an active coordinated writer
    // cancels promptly via coordinator.cancel() and preserves the valid bookmark!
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
    DispatchQueue.global(qos: .userInitiated).asyncAfter(deadline: .now() + 0.08) {
        cancelStream.cancel()
    }
    expect(readDone.wait(timeout: .now() + 5) == .success, "cancelled coordinated reopen unblocked promptly")
    releaseWriter.signal()
    holdGroup.wait()

    expect(cancelOutcome == .cancelled, "cancelling during coordination returns .cancelled")
    guard case .bookmarkListed(let stillValid) = store.listBookmarks(),
          stillValid.count == 1 && stillValid[0].id == info.id && stillValid[0].status == "active" else {
        expect(false, "cancelling during coordination preserves valid bookmark")
        return
    }
}

func openFDCount() -> Int {
    (try? FileManager.default.contentsOfDirectory(atPath: "/dev/fd").count) ?? -1
}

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
        // Oversized failure path (must close fd without leaking or pruning).
        let s2 = MacFileStream(bridge, id: "fd-big-\(i)", directory: root.path)
        expect(store.reopenBookmark(.init(bookmarkId: info.id, maxBytes: 8), stream: s2) == .failed,
               "fd cycle \(i) oversized failed")
        expect(store.forgetBookmark(.init(bookmarkId: info.id)) == .bookmarkForgotten, "fd cycle \(i) forget")
    }

    // Warm up Foundation/NSFileCoordinator one-time descriptors before taking baseline.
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
    let modes = [
        "generic-files-error",
        "named-bookmarks-error",
        "requires-stream-error",
        "omitted-bookmarks-in-contract",
        "contract-omitted",
    ]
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
                if mode == "contract-omitted" {
                    return #"{"version":1,"connection":"legacy-bm"}"#
                }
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
                expect(fileOps == expectedOps,
                       "selective downgrade strips bookmarks while preserving supported files/v1 ops (" + mode + ")")
                expect(ops["clipboard/v1"] == ["read", "write", "read-image", "write-image", "read-files", "write-files"] &&
                       ops["open-url/v1"] == ["open"] &&
                       ops["sharing/v1"] == ["text", "files"] &&
                       ops["print/v1"] == ["pdf"],
                       "selective bookmark downgrade preserves all other operations (" + mode + ")")
                return #"{"version":1,"connection":"legacy-bm","contract":{"version":1,"renderer":"appkit","capabilities":{"files/v1":"available","secondary-windows/v1":"available"},"operations":{"files/v1":["stream","drop","multi-import"]}}}"#
            case "open":
                return #"{"version":1,"instance":"legacy-1","screen":"# + rootScreen + "}"
            case "complete":
                let req = input["requestId"] as? String
                if let action = log.matching("action").first(where: { $0["requestId"] as? String == req })?["action"] as? String {
                    if action == "list" {
                        return #"{"version":1,"fileId":"legacy-list-1","response":{"version":1,"files":"# + listReq + "}}"
                    }
                    if action == "pick" {
                        return #"{"version":1,"fileId":"legacy-pick-1","response":{"version":1,"files":"# + pickReq + "}}"
                    }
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

        // Negotiated bookmarks=false must refuse bookmark requests with status=unsupported.
        let listBtn = host.toolbar!.items.first { $0.label == "List" }!
        expect(NSApp.sendAction(listBtn.action!, to: listBtn.target, from: listBtn), "trigger List on " + mode)
        awaitUI("list refused as unsupported on " + mode) {
            !renderer.isBusy && log.matching("file-result").count == 1
        }
        let listResult = (log.matching("file-result")[0]["fileResult"] as? [String: Any])?["status"] as? String
        expect(listResult == "unsupported", "listBookmarks refused cleanly as unsupported on " + mode)

        let pinBtn = host.toolbar!.items.first { $0.label == "Pin" }!
        expect(NSApp.sendAction(pinBtn.action!, to: pinBtn.target, from: pinBtn), "trigger Pin on " + mode)
        awaitUI("pick refused as unsupported on " + mode) {
            !renderer.isBusy && log.matching("file-result").count == 2
        }
        let pickResult = (log.matching("file-result")[1]["fileResult"] as? [String: Any])?["status"] as? String
        expect(pickResult == "unsupported" && !pickerOpened,
               "pickBookmark refused cleanly as unsupported without opening picker on " + mode)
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

func TestMacBookmarksStoreAndAdapter(t *testing.T) {
	exe := compileMacSwift(t, bookmarkAdapterChecks)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	workDir := t.TempDir()
	out, err := exec.CommandContext(ctx, exe, workDir).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("bookmark adapter checks failed: %v\n%s", err, out)
	}
}

// runtimeBookmarkDriver drives a real GofastrMacRenderer across simulated app
// restarts against a real Go nativeui.NewRuntime and macfilebind over JSON RPC.
const runtimeBookmarkDriver = `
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

final class RuntimeRPC {
    private let lock = NSLock()

    func call(_ request: [String: Any]) throws -> [String: Any] {
        try lock.withLock {
            let encoded = try JSONSerialization.data(withJSONObject: request)
            var line = encoded
            line.append(0x0A)
            FileHandle.standardOutput.write(line)
            guard let responseLine = readLine(strippingNewline: true) else {
                throw MacFailure(message: "RPC pipe closed")
            }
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
    let streams = GofastrMacFileStreams(
        chunkSize: 32 << 10,
        beginImport: { id, dir, name, mediaType in
            _ = try rpc.call(["op": "beginImport", "id": id, "dir": dir, "name": name, "mediaType": mediaType])
        },
        writeImport: { id, data in
            _ = try rpc.call(["op": "writeImport", "id": id, "data": data.base64EncodedString()])
        },
        finishImport: { id in
            _ = try rpc.call(["op": "finishImport", "id": id])
        },
        finishMultiImport: { id in
            _ = try rpc.call(["op": "finishMultiImport", "id": id])
        },
        readExport: { _ in Data() },
        check: { id in
            _ = try rpc.call(["op": "check", "id": id])
        },
        cancel: { id in
            _ = try? rpc.call(["op": "cancel", "id": id])
        },
        release: { id in
            _ = try? rpc.call(["op": "release", "id": id])
        }
    )
    return GofastrMacBackend(
        start: { _ in },
        stop: { _ = try rpc.call(["op": "stop", "session": sessionTag]) },
        root: { "/docs" },
        command: { payload in
            let res = try rpc.call(["op": "command", "session": sessionTag, "payload": payload])
            return res["reply"] as! String
        },
        fileStreams: streams
    )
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

// Session 1: PickBookmark + ListBookmarks.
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

// Session 2 (simulated app restart): ReopenBookmark -> in-place edit -> ReopenBookmark -> MaxBytes overflow -> ForgetBookmark -> Reopen expired.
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

    // Mutate file in place (same inode) via Go RPC.
    _ = try rpc.call(["op": "editInPlace"])

    clickAction("Reopen", in: host)
    awaitUI("s2 in-place edited reopen settled") { containsText(host.contentView!, "Reopened memo.txt (98321 bytes)") && !renderer.isBusy }

    clickAction("Reopen Small", in: host)
    awaitUI("s2 oversized reopen failed cleanly") { containsText(host.contentView!, "File access failed") && !renderer.isBusy }

    // Verify bookmark survived MaxBytes overflow!
    clickAction("List", in: host)
    awaitUI("s2 list still shows 1 active bookmark after MaxBytes failure") { containsText(host.contentView!, "Listed 1 active") && !renderer.isBusy }

    clickAction("Forget", in: host)
    awaitUI("s2 forget settled") { containsText(host.contentView!, "Forgotten") && !renderer.isBusy }

    clickAction("Reopen", in: host)
    awaitUI("s2 reopen after forget settled as expired") { containsText(host.contentView!, "Grant expired") && !renderer.isBusy }
}

_ = try rpc.call(["op": "done"])
`

func TestMacBookmarksRoundTripWithRuntime(t *testing.T) {
	exe := compileMacSwift(t, runtimeBookmarkDriver)
	workDir := t.TempDir()
	dataDir := filepath.Join(workDir, "data")
	storeDir := filepath.Join(workDir, "bookmarks")
	docsDir := filepath.Join(workDir, "docs")
	for _, d := range []string{dataDir, docsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	payload1 := make([]byte, (80<<10)+17) // 81937 bytes (> 2 chunks of 32 KiB)
	for i := range payload1 {
		payload1[i] = byte('a' + (i % 26))
	}
	wantDigest1 := sha256.Sum256(payload1)

	payload2 := make([]byte, (96<<10)+17) // 98321 bytes (in-place edit)
	for i := range payload2 {
		payload2[i] = byte('A' + (i % 26))
	}
	wantDigest2 := sha256.Sum256(payload2)

	docPath := filepath.Join(docsDir, "memo.txt")
	if err := os.WriteFile(docPath, payload1, 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu             sync.Mutex
		savedID        string
		reopenDigests  []string
		reopenSizes    []int64
		expiredSeen    bool
		forgottenSeen  bool
		leakedPathSeen string
	)

	buildRuntime := func() *nativeui.Runtime {
		app, err := nativeui.New("/docs", nativeui.Route{
			Path: "/docs",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				if contract, ok := nativeui.RendererContract(ctx); !ok ||
					contract.Renderer != "appkit" ||
					contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation) != nativeui.SupportAvailable {
					t.Error("appkit contract did not negotiate files/v1 bookmarks")
				}
				return nativeui.Screen{
					Title: "Documents",
					Text:  "Persistent bookmarks",
					Actions: []nativeui.Action{
						{ID: "pick", Label: "Pin", Primary: true},
						{ID: "list", Label: "List"},
						{ID: "reopen", Label: "Reopen"},
						{ID: "reopen-small", Label: "Reopen Small"},
						{ID: "forget", Label: "Forget"},
					},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				"pick": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID: "pick",
						PickBookmark: &files.PickBookmark{
							Title:      "Pin memo",
							Extensions: []string{".txt"},
							MaxBytes:   1 << 20,
						},
					}}, nil
				},
				"list": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID:            "list",
						ListBookmarks: &files.ListBookmarks{},
					}}, nil
				},
				"reopen": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					mu.Lock()
					id := savedID
					mu.Unlock()
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID:             "reopen",
						ReopenBookmark: &files.ReopenBookmark{BookmarkID: id, MaxBytes: 1 << 20},
					}}, nil
				},
				"reopen-small": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					mu.Lock()
					id := savedID
					mu.Unlock()
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID:             "reopen-small",
						ReopenBookmark: &files.ReopenBookmark{BookmarkID: id, MaxBytes: 16},
					}}, nil
				},
				"forget": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					mu.Lock()
					id := savedID
					mu.Unlock()
					return nativeui.Result{Files: &nativeui.FileRequest{
						ID:             "forget",
						ForgetBookmark: &files.ForgetBookmark{BookmarkID: id},
					}}, nil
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
				"reopen-small": func(_ context.Context, _ nativeui.Request, _ nativeui.FileResult) (nativeui.Result, error) {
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
		})
		if err != nil {
			t.Fatal(err)
		}
		rt, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}

	runtimes := map[string]*nativeui.Runtime{
		"s1": buildRuntime(),
		"s2": buildRuntime(),
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, dataDir, storeDir, docPath)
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
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	writeResp := func(resp map[string]any) {
		encoded, err := json.Marshal(resp)
		if err != nil {
			t.Fatalf("marshal RPC reply: %v", err)
		}
		if _, err := stdin.Write(append(encoded, '\n')); err != nil {
			t.Fatalf("write RPC reply: %v", err)
		}
	}

	doneReceived := false
	for scanner.Scan() {
		var req struct {
			Op        string `json:"op"`
			Session   string `json:"session"`
			Payload   string `json:"payload"`
			ID        string `json:"id"`
			Dir       string `json:"dir"`
			Name      string `json:"name"`
			MediaType string `json:"mediaType"`
			Data      string `json:"data"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			t.Fatalf("decode RPC request: %v (%s)", err, scanner.Text())
		}
		switch req.Op {
		case "command":
			// Ensure zero OS paths ever leak onto the wire!
			for _, forbidden := range []string{workDir, docsDir, storeDir, docPath, "file://", "/private/", "/var/"} {
				if strings.Contains(req.Payload, forbidden) {
					mu.Lock()
					leakedPathSeen = req.Payload
					mu.Unlock()
				}
			}
			rt := runtimes[req.Session]
			reply, err := rt.CommandJSON(ctx, req.Payload)
			if err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				var decoded nativeui.Reply
				if err := json.Unmarshal([]byte(reply), &decoded); err == nil && decoded.FileID != "" {
					fid := decoded.FileID
					t.Cleanup(func() { macfilebind.Release(fid) })
				}
				writeResp(map[string]any{"ok": true, "reply": reply})
			}
		case "beginImport":
			if err := macfilebind.BeginImport(req.ID, req.Dir, req.Name, req.MediaType); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "writeImport":
			raw, err := base64.StdEncoding.DecodeString(req.Data)
			if err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else if err := macfilebind.WriteImport(req.ID, raw); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "finishImport":
			if err := macfilebind.FinishImport(req.ID); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "finishMultiImport":
			if err := macfilebind.FinishMultiImport(req.ID); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "check":
			if err := macfilebind.Check(req.ID); err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				writeResp(map[string]any{"ok": true})
			}
		case "cancel":
			macfilebind.Cancel(req.ID)
			writeResp(map[string]any{"ok": true})
		case "release":
			macfilebind.Release(req.ID)
			writeResp(map[string]any{"ok": true})
		case "editInPlace":
			f, err := os.OpenFile(docPath, os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				writeResp(map[string]any{"ok": false, "error": err.Error()})
			} else {
				_, werr := f.Write(payload2)
				cerr := f.Close()
				if werr != nil || cerr != nil {
					writeResp(map[string]any{"ok": false, "error": fmt.Sprintf("%v / %v", werr, cerr)})
				} else {
					writeResp(map[string]any{"ok": true})
				}
			}
		case "stop":
			writeResp(map[string]any{"ok": true})
		case "done":
			doneReceived = true
			writeResp(map[string]any{"ok": true})
			goto finished
		default:
			t.Fatalf("unexpected RPC op %q", req.Op)
		}
	}
finished:
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("bookmark runtime driver failed: %v\nstderr:\n%s", err, stderr.String())
	}
	if !doneReceived {
		t.Fatalf("driver exited before done\nstderr:\n%s", stderr.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if leakedPathSeen != "" {
		t.Fatalf("OS path leaked onto command wire: %s", leakedPathSeen)
	}
	if !strings.HasPrefix(savedID, "bm-") || len(savedID) != 35 {
		t.Fatalf("unexpected saved bookmark ID: %q", savedID)
	}
	if len(reopenDigests) != 2 ||
		reopenDigests[0] != hex.EncodeToString(wantDigest1[:]) ||
		reopenDigests[1] != hex.EncodeToString(wantDigest2[:]) {
		t.Fatalf("reopen digests = %v, want [%s %s]", reopenDigests, hex.EncodeToString(wantDigest1[:]), hex.EncodeToString(wantDigest2[:]))
	}
	if len(reopenSizes) != 2 || reopenSizes[0] != int64(len(payload1)) || reopenSizes[1] != int64(len(payload2)) {
		t.Fatalf("reopen sizes = %v, want [%d %d]", reopenSizes, len(payload1), len(payload2))
	}
	if !forgottenSeen || !expiredSeen {
		t.Fatalf("expected forget (%t) and post-forget expired (%t)", forgottenSeen, expiredSeen)
	}
	if entries, err := os.ReadDir(dataDir); err != nil || len(entries) != 0 {
		t.Fatalf("scratch files survived handle close: %v, %v", entries, err)
	}
}
