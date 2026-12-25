package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/internal/swiftcheck"
)

func TestFileStreamsSwiftContracts(t *testing.T) {
	t.Parallel()
	requireSwift(t)
	directory := t.TempDir()
	sources := swiftSources(t, directory, Sources, rendererSourceFiles...)
	compileRunChecks(t, directory, "file-streams-checks", "import Foundation\n"+draftDTOs(t)+fileStreamsChecks,
		"file stream checks do not compile", "file stream or multi-file import regression", sources, nil)
}

func TestFileStreamsUIKitSimulatorCompile(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	sources := swiftDirectorySources(t, directory, Sources)
	ofm := make(map[string]map[string]string, len(sources))
	for _, s := range sources {
		ofm[s] = map[string]string{"object": s + ".o"}
	}
	ofmData, err := json.Marshal(ofm)
	if err != nil {
		t.Fatal(err)
	}
	ofmPath := filepath.Join(directory, "output-file-map.json")
	if err := os.WriteFile(ofmPath, ofmData, 0o600); err != nil {
		t.Fatal(err)
	}
	arguments := uikitSimulatorArguments(t, directory, "-parse-as-library", "-O", "-whole-module-optimization",
		"-num-threads", strconv.Itoa(swiftcheck.Jobs()), "-emit-object", "-module-name", "GofastrNative",
		"-output-file-map", ofmPath)
	arguments = append(arguments, sources...)
	requireXcrun(t, "UIKit renderer with file streams fails optimized simulator compilation", arguments...)
}

func TestFileStreamsSourceContracts(t *testing.T) {
	requireTokenMap(t, map[string][]string{
		"GofastrNative.swift": {
			`if backend.fileStreams != nil { operations["files/v1"] = ["stream", "multi-import", "bookmarks", "folder-import"] }`,
			"negotiation.connect(send:",
			"if !preservePermissionPrompts { host.foreground.suspendFileStreams() }",
			"host.foreground.cancelFileStream(ownedBy: self)",
			"host.foreground.cancel(ownedBy: self)",
			"let exportInstance = files.streamExport == nil ? nil : instance",
			"guard let target = privacyRevoked ? settlementInstance : instance else { return }",
			`fields.removeValue(forKey: "values")`, `if !statusOnly && host.supportsDraftNumbers && !numbers.isEmpty`,
			"guard settlementInstance != nil || self?.privacyRevoked == false else { return }",
			"host.command(fields, afterPrivacyLock: privacyRevoked)",
			"fileGeneration: fileGeneration, exportInstance: exportInstance",
			"self.finishForeground(foregroundID, restoreFocus: false) {}",
			"if self.ownerClosed {",
			"self.finishClosedForeground(foregroundID)",
			"fileGeneration != host.filePresentationGeneration",
			"fileRejection: fileRejection, fileGeneration: fileGeneration",
			"fileResult(fileID, result: MobileFileResult(status: .cancelled), streamed: true)",
			"fileResult(fileID, result: MobileFileResult(status: .failed), streamed: files.isStream)",
		},
		"GofastrFileController.swift": {
			"picker.allowsMultipleSelection = true",
			"forOpeningContentTypes: try MobileFileAccess.contentTypes(forExtensions: multiPick.extensions), asCopy: false",
			"func suspendForBackground()",
			"func isStreamOwned(by controller: UIViewController) -> Bool",
			"stream.runMultiImport(urls, pick: multiPick)",
			"guard self.source?.viewIfLoaded?.window != nil else",
			"stream?.cancel()",
			"stream?.discard()",
		},
		"GofastrFiles.swift": {
			"url.startAccessingSecurityScopedResource()",
			"url.stopAccessingSecurityScopedResource()",
			"O_RDONLY | O_NOFOLLOW | O_NONBLOCK",
			"info.st_mode & S_IFMT == S_IFREG",
		},
		"GofastrForeground.swift": {
			"func suspendFileStreams()",
			"func cancelFileStream(ownedBy source: UIViewController)",
			"fileScratchDirectory()",
		},
	}, "%s lost a file-stream contract")
}

const fileStreamsChecks = `
private final class StreamBox<Value> {
    var value: Value?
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

    init(chunkSize: Int = 16) {
        self.chunkSize = chunkSize
    }

    var bridge: GofastrIOSFileStreams {
        GofastrIOSFileStreams(
            chunkSize: chunkSize,
            beginImport: { [self] id, _, name, mediaType in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil else { throw MobileFileAccess.Failure.invalid }
                    beginCalls += 1
                    openFile = (name, mediaType, Data())
                }
            },
            writeImport: { [self] id, data in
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
            },
            finishImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard let current = openFile else { throw MobileFileAccess.Failure.invalid }
                    finishImportCalls += 1
                    finishedFiles.append(ImportedFile(name: current.name, mediaType: current.mediaType, data: current.data))
                    openFile = nil
                }
            },
            finishMultiImport: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    guard openFile == nil, !finishedFiles.isEmpty, !multiFinished else { throw MobileFileAccess.Failure.invalid }
                    finishMultiCalls += 1
                    multiFinished = true
                }
            },
            readExport: { [self] id in
                let (callIndex, chunk): (Int, Data) = try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                    readExportCalls += 1
                    let next = exportChunks.isEmpty ? Data() : exportChunks.removeFirst()
                    return (readExportCalls, next)
                }
                onReadExport?(callIndex)
                return chunk
            },
            check: { [self] id in
                try lock.withLock {
                    guard !cancelledIDs.contains(id), !releasedIDs.contains(id) else { throw CocoaError(.userCancelled) }
                }
                onCheck?()
            },
            cancel: { [self] id in
                lock.withLock { cancelledIDs.append(id) }
            },
            release: { [self] id in
                lock.withLock {
                    releasedIDs.append(id)
                    openFile = nil
                    if !multiFinished { finishedFiles.removeAll() }
                }
            }
        )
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
            for rejection in [
                #"nativeui: invalid operation for capability "files/v1""#,
                #"nativeui: invalid capability "table/v1""#,
                #"nativeui: invalid operation for capability "clipboard/v1""#,
                #"nativeui: invalid capability "store-review/v1""#,
                #"nativeui: invalid capability "progress/v1""#,
                #"nativeui: invalid capability "list-reorder/v1""#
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

        // 1. Modern Go runtime accepts both stream and multi-import in one round-trip.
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

        // 2. Older Go runtime rejecting multi-import selectively downgrades ONLY files/v1 back to ["stream"].
        for rejectMessage in [
            "nativeui: invalid operation for capability \"files/v1\"",
            "nativeui: invalid operations for capability \"files/v1\"",
            "nativeui: multi-file import requires streamed files"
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

        // 3. Chained downgrade: rejects lifecycle/v1 first, then rejects multi-import.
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

        // 4. Very old Go runtime failing with "nativeui: invalid command" strips operations and lifecycle/v1.
        do {
            var sent: [[String: Any]] = []
            var settled: MobileReply?
            MobileHelloNegotiation(capabilities: baseCaps, operations: baseOps).connect(send: { payload, cb in
                sent.append(payload)
                let hello = payload["hello"] as! [String: Any]
                if hello["operations"] != nil {
                    cb(.failure(NSError(domain: "GoFastr", code: 1, userInfo: [NSLocalizedDescriptionKey: "nativeui: invalid command"])))
                } else {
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

        for invalidJSON in [
            #"{"id":"both","multiPick":{"title":"A","maxFiles":2,"maxBytes":10,"maxTotalBytes":20},"streamPick":{"title":"B","maxBytes":10}}"#,
            #"{"id":"zero-files","multiPick":{"title":"A","maxFiles":0,"maxBytes":10,"maxTotalBytes":20}}"#,
            #"{"id":"too-many","multiPick":{"title":"A","maxFiles":33,"maxBytes":10,"maxTotalBytes":20}}"#,
            #"{"id":"zero-bytes","multiPick":{"title":"A","maxFiles":2,"maxBytes":0,"maxTotalBytes":20}}"#,
            #"{"id":"zero-total","multiPick":{"title":"A","maxFiles":2,"maxBytes":10,"maxTotalBytes":0}}"#,
            #"{"id":"bad-ext","multiPick":{"title":"A","extensions":["txt"],"maxFiles":2,"maxBytes":10,"maxTotalBytes":20}}"#,
            #"{"id":"bad-title","multiPick":{"title":"","maxFiles":2,"maxBytes":10,"maxTotalBytes":20}}"#,
            #"{"id":"bad-export","streamExport":{"name":"../secret.txt","mediaType":"text/plain"}}"#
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

        // 1. Ordered multi-file chunked import with 0-byte file and balanced security scopes.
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

            // Verify settled wire payload contains zero OS paths or file payloads.
            let wire = MobileFileResult(status: status).wire
            let json = String(decoding: try JSONSerialization.data(withJSONObject: wire), as: UTF8.self)
            precondition(wire.count == 1 && wire["status"] as? String == "completed")
            precondition(!json.contains(dir.path) && !json.contains("second.TXT"))
        }

        // 2. Empty selection and > maxFiles rejected whole without calling finishMultiImport.
        for urls in [[URL](), [secondURL, emptyURL, firstURL, secondURL]] {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-count", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport(urls, pick: pick) }
            precondition(status == .failed)
            precondition(!mock.multiFinished && mock.beginCalls == 0 && mock.releasedIDs == ["t-count"])
            spy.assertBalanced("count rejection")
        }

        // 3. Extension mismatch mid-batch rejects whole batch, cleans up earlier files, pairs scopes.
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

        // 4. Per-file byte cap rejects whole batch and releases scratch.
        do {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-maxbytes", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([emptyURL, largeURL], pick: pick) }
            precondition(status == .failed)
            precondition(!mock.multiFinished && mock.releasedIDs == ["t-maxbytes"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced("per-file maxBytes")
        }

        // 5. Combined maxTotalBytes cap (40 + 40 = 80 > 65, while each <= 50) rejects whole batch.
        do {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-total", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([secondURL, secondURL], pick: pick) }
            precondition(status == .failed)
            precondition(!mock.multiFinished && mock.releasedIDs == ["t-total"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced("combined maxTotalBytes")
        }

        // 6. Symlink, directory, and non-file URL refusal with balanced scopes and full cleanup.
        for (label, badURL, expected) in [
            ("symlink", symlinkURL, MobileFileStatus.unsupported),
            ("directory", subdirURL, MobileFileStatus.unsupported),
            ("remote URL", URL(string: "https://example.invalid/doc.txt")!, MobileFileStatus.failed)
        ] {
            let mock = MockStreamBridge(chunkSize: 16)
            let spy = ScopeSpy()
            let stream = MobileFileStream(mock.bridge, id: "t-\(label)", directory: dir.path, scopeAccess: spy.access)
            let status = background { stream.runMultiImport([firstURL, badURL], pick: pick) }
            precondition(status == expected, "\(label): got \(status), want \(expected)")
            precondition(!mock.multiFinished && mock.releasedIDs == ["t-\(label)"] && mock.finishedFiles.isEmpty)
            spy.assertBalanced(label)
        }

        // 7. Mid-stream cancellation (backgrounding / owner loss) stops copy, balances scopes, cleans scratch.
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
            // Idempotent discard/cancel.
            precondition(!stream.cancel())
            stream.discard()
            precondition(mock.releasedIDs == ["t-cancel"])
        }

        // 8. Export publishes a clean copy and removes its staging directory on cancellation.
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
