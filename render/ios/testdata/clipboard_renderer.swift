import UIKit

private struct ClipboardRequests: Decodable {
    let read: MobileServiceRequest
    let write: MobileServiceRequest
    let readFiles: MobileServiceRequest
    let writeFiles: MobileServiceRequest
}

private enum Phase: String, CaseIterable {
    case foreground, delayedReply, beforeRunner, duringValidation
}

private final class Pasteboard: MobilePasteboard {
    let png: Data
    var fileItems: [[String: Data]]
    private(set) var typeChecks = 0
    private(set) var reads = 0
    private(set) var writes: [Data] = []
    private(set) var fileItemCountCalls = 0
    private(set) var fileItemTypeCalls = 0
    private(set) var fileSuggestedNameCalls = 0
    private(set) var fileDataReads = 0
    private(set) var fileWrites: [[[String: Data]]] = []

    init(png: Data, fileItems: [[String: Data]]) {
        self.png = png
        self.fileItems = fileItems
    }

    func hasType(_ type: String) -> Bool {
        precondition(type == "public.png")
        typeChecks += 1
        return true
    }

    func data(forPasteboardType type: String) -> Data? {
        precondition(type == "public.png")
        reads += 1
        return png
    }

    func setData(_ data: Data, forPasteboardType type: String) {
        precondition(type == "public.png")
        writes.append(data)
    }

    func setString(_ text: String) { preconditionFailure("Unexpected text write") }

    var itemCount: Int {
        fileItemCountCalls += 1
        return fileItems.count
    }

    func itemTypes(at index: Int) -> [String] {
        fileItemTypeCalls += 1
        return Array(fileItems[index].keys)
    }

    func itemSuggestedNames() -> [String?] {
        fileSuggestedNameCalls += 1
        return []
    }

    func data(forPasteboardType type: String, at index: Int) -> Data? {
        fileDataReads += 1
        return fileItems[index][type]
    }

    func setItems(_ items: [[String: Data]]) {
        fileWrites.append(items)
        fileItems = items
    }
}

private final class ClipboardBackend {
    private let lock = NSLock()
    private let admittedReply: String
    private let holdReply: Bool
    private var actionID: String?
    private var completeRequested = false
    private var results: [[String: Any]] = []
    let releaseReply = DispatchSemaphore(value: 0)
    let releaseResult = DispatchGroup()

    init(request: MobileServiceRequest, holdReply: Bool) throws {
        let service = try JSONSerialization.jsonObject(with: JSONEncoder().encode(request))
        admittedReply = try Self.encode([
            "version": 1, "revision": 0, "serviceId": "clipboard-instance",
            "response": ["version": 1, "service": service],
        ])
        self.holdReply = holdReply
        releaseResult.enter()
    }

    var awaitingReply: Bool { lock.withLock { completeRequested } }
    var settlements: [[String: Any]] { lock.withLock { results } }

    func command(_ json: String) throws -> String {
        let command = try JSONSerialization.jsonObject(with: Data(json.utf8)) as! [String: Any]
        precondition(command["instance"] as? String == "screen")
        switch command["kind"] as? String {
        case "action":
            precondition(command["action"] as? String == "clipboard")
            lock.withLock { actionID = command["requestId"] as? String }
        case "complete":
            let isAction = lock.withLock {
                guard actionID == command["requestId"] as? String else { return false }
                completeRequested = true
                return true
            }
            if isAction {
                if holdReply { precondition(releaseReply.wait(timeout: .now() + 10) == .success) }
                return admittedReply
            }
        case "service-result":
            precondition(command["serviceId"] as? String == "clipboard-instance")
            lock.withLock { results.append(command["serviceResult"] as! [String: Any]) }
            precondition(releaseResult.wait(timeout: .now() + 10) == .success)
        default:
            preconditionFailure("Unexpected renderer command")
        }
        return #"{"version":1,"revision":0}"#
    }

    private static func encode(_ fields: [String: Any]) throws -> String {
        String(decoding: try JSONSerialization.data(withJSONObject: fields), as: UTF8.self)
    }
}

private final class UniqueUIKitPasteboard: MobilePasteboard {
    let pasteboard: UIPasteboard
    private(set) var suggestedNameCalls = 0
    private(set) var itemDataReadCalls = 0

    init(pasteboard: UIPasteboard) {
        self.pasteboard = pasteboard
    }

    func resetCounts() {
        suggestedNameCalls = 0
        itemDataReadCalls = 0
    }

    func hasType(_ type: String) -> Bool {
        pasteboard.types.contains(type)
    }

    func data(forPasteboardType type: String) -> Data? {
        pasteboard.data(forPasteboardType: type)
    }

    func setData(_ data: Data, forPasteboardType type: String) {
        pasteboard.items = [[type: data]]
    }

    func setString(_ text: String) {
        if text.isEmpty {
            pasteboard.items = []
        } else {
            pasteboard.string = text
        }
    }

    var itemCount: Int {
        pasteboard.numberOfItems
    }

    func itemTypes(at index: Int) -> [String] {
        guard index >= 0, index < pasteboard.numberOfItems,
              let sets = pasteboard.types(forItemSet: IndexSet(integer: index)),
              let types = sets.first else {
            return []
        }
        return types
    }

    func itemSuggestedNames() -> [String?] {
        suggestedNameCalls += 1
        return pasteboard.itemProviders.map(\.suggestedName)
    }

    func data(forPasteboardType type: String, at index: Int) -> Data? {
        itemDataReadCalls += 1
        guard index >= 0, index < pasteboard.numberOfItems,
              let values = pasteboard.data(forPasteboardType: type, inItemSet: IndexSet(integer: index)) else {
            return nil
        }
        return values.first
    }

    func setItems(_ items: [[String: Data]]) {
        pasteboard.setItems(items.map { $0 as [String: Any] }, options: [:])
    }
}

@main
private enum ClipboardRendererChecks {
    static func main() throws {
        let requests = try JSONDecoder().decode(ClipboardRequests.self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
        let png = Data(base64Encoded: requests.write.clipboard!.image!.data)!
        let seededFile = requests.writeFiles.clipboard!.files![0]
        let seededFileData = Data(base64Encoded: seededFile.data)!
        let fileItems: [[String: Data]] = [[
            "com.adobe.pdf": seededFileData,
            MobileClipboardFiles.filenameTypeIdentifier: Data(seededFile.name.utf8),
            MobileClipboardFiles.mediaTypeIdentifier: Data(seededFile.mediaType.utf8),
        ]]
        for request in [requests.read, requests.write, requests.readFiles, requests.writeFiles] {
            for phase in Phase.allCases {
                try check(request, png: png, fileItems: fileItems, expectedFile: seededFile, phase: phase)
            }
        }
        verifyRealUIKitPasteboard(readFiles: requests.readFiles.clipboard!)
    }

    private static func verifyRealUIKitPasteboard(readFiles: MobileClipboardRequest) {
        let rawPasteboard = UIPasteboard.withUniqueName()
        defer { UIPasteboard.remove(withName: rawPasteboard.name) }
        let pasteboard = UniqueUIKitPasteboard(pasteboard: rawPasteboard)
        let adapter = MobileClipboardAdapter(pasteboard: pasteboard, isForeground: { true })

        // 1. Safari/Mail/Notes rich-text selection (UIKit synthesizes com.apple.rtfd alongside public.rtf) -> unsupported with zero reads.
        rawPasteboard.setItems([[
            "com.apple.webarchive": Data("<plist/>".utf8),
            "public.html": Data("<p>hello</p>".utf8),
            "public.rtf": Data("{\\rtf1 hello}".utf8),
            "public.utf8-plain-text": "hello",
        ]], options: [:])
        let richTypes = rawPasteboard.types(forItemSet: IndexSet(integer: 0))?.first ?? []
        precondition(richTypes.contains("public.rtf"), "real UIPasteboard missing public.rtf: \(richTypes)")
        pasteboard.resetCounts()
        let richResult = adapter.perform(readFiles, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(richResult.status == "unsupported" && richResult.clipboard == nil, "rich text must return unsupported, got \(richResult.status)")
        precondition(pasteboard.itemDataReadCalls == 0 && pasteboard.suggestedNameCalls == 0, "rich text must not read item data or itemProviders")

        // 2. write-files -> read-files round-trip for text/rtf succeeds even when UIKit synthesizes com.apple.rtfd.
        let rtfPayload = Data("{\\rtf1 doc}".utf8)
        let rtfDoc = MobileFileExport(name: "doc.rtf", mediaType: "text/rtf", data: rtfPayload.base64EncodedString())
        let rtfWrite = MobileClipboardRequest(operation: "write-files", files: [rtfDoc])
        let rtfWriteResult = adapter.perform(rtfWrite, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(rtfWriteResult.status == "completed" && rtfWriteResult.clipboard == nil, "rtf write-files failed")
        pasteboard.resetCounts()
        let rtfReadResult = adapter.perform(readFiles, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(rtfReadResult.status == "completed", "rtf read-files failed: \(rtfReadResult.status)")
        precondition(rtfReadResult.clipboard?.files == [rtfDoc], "rtf round-trip mismatch")
        precondition(pasteboard.suggestedNameCalls == 0, "explicit filename metadata must not access itemProviders")

        // 3. Safari web link -> unsupported with zero reads.
        rawPasteboard.setItems([[
            "public.url": URL(string: "https://example.com")!,
            "public.url-name": "Example Domain",
            "public.utf8-plain-text": "https://example.com",
        ]], options: [:])
        pasteboard.resetCounts()
        let linkResult = adapter.perform(readFiles, admittedAction: true, allowImage: true, allowFiles: true)
        precondition(linkResult.status == "unsupported" && linkResult.clipboard == nil, "web link must return unsupported")
        precondition(pasteboard.itemDataReadCalls == 0 && pasteboard.suggestedNameCalls == 0, "web link must not read item data or itemProviders")

        // 4. Standalone com.apple.rtfd package and com.apple.application-bundle -> failed with zero reads.
        for forbiddenType in ["com.apple.rtfd", "com.apple.application-bundle"] {
            rawPasteboard.setItems([[forbiddenType: Data("pkg".utf8)]], options: [:])
            pasteboard.resetCounts()
            let res = adapter.perform(readFiles, admittedAction: true, allowImage: true, allowFiles: true)
            precondition(res.status == "failed" && res.clipboard == nil, "\(forbiddenType) must fail")
            precondition(pasteboard.itemDataReadCalls == 0 && pasteboard.suggestedNameCalls == 0, "\(forbiddenType) must fail before data or itemProviders reads")
        }
    }

    private static func check(
        _ request: MobileServiceRequest,
        png: Data,
        fileItems: [[String: Data]],
        expectedFile: MobileFileExport,
        phase: Phase
    ) throws {
        let op = request.clipboard!.operation!
        let label = "\(op)/\(phase.rawValue)"
        let isImageRead = op == "read-image"
        let isImageWrite = op == "write-image"
        let isFileRead = op == "read-files"
        let isFileWrite = op == "write-files"
        let backend = try ClipboardBackend(request: request, holdReply: phase == .delayedReply)
        let wire = DispatchQueue(label: "clipboard-check.service-wire")
        let runnerQueue = DispatchQueue(label: "clipboard-check.runner")
        let pasteboard = Pasteboard(png: png, fileItems: fileItems)
        let validationStarted = DispatchSemaphore(value: 0)
        let releaseValidation = DispatchSemaphore(value: 0)
        let adapter = MobileClipboardAdapter(
            pasteboard: pasteboard,
            isForeground: { true },
            decode: { data, width, height in
                validationStarted.signal()
                if phase == .duringValidation { precondition(releaseValidation.wait(timeout: .now() + 10) == .success, label) }
                return MobileClipboardPNG.defaultDecode(data, width: width, height: height)
            },
            onFileValidation: {
                validationStarted.signal()
                if phase == .duringValidation { precondition(releaseValidation.wait(timeout: .now() + 10) == .success, label) }
            }
        )
        let foreground = MobileForegroundCoordinator(serviceWireQueue: wire, serviceRunnerQueue: runnerQueue,
                                                     clipboardAdapter: adapter)
        let host = MobileHost(GofastrNativeBackend(start: { _ in }, stop: {}, root: { "/clipboard" },
            render: { _, _ in preconditionFailure("Unexpected render") }, dispatch: { _, _, _ in preconditionFailure("Unexpected legacy dispatch") },
            command: backend.command), foreground: foreground)
        let renderer = GofastrNativeRenderer(host: host)
        let opened = try JSONDecoder().decode(MobileReply.self, from: Data(#"""
            {"version":1,"instance":"screen","revision":0,"screen":{"route":"/clipboard","title":"Clipboard",
             "list":{"rows":[{"id":"item","title":"Item","destination":"","trailingActions":[{"id":"clipboard","label":"Clipboard"}]}]}}}
            """#.utf8))
        let screen = NativeScreenController(opened.screen!, host: host, reply: opened)
        screen.loadViewIfNeeded()
        let table = screen.view.subviews.compactMap { $0 as? UITableView }.first!
        let action = screen.tableView(table, trailingSwipeActionsConfigurationForRowAt: IndexPath(row: 0, section: 0))!.actions[0]

        if phase == .beforeRunner { wire.suspend() }
        action.handler(action, table) { accepted in precondition(accepted, label) }
        wait("\(label) action completion") { backend.awaitingReply }
        switch phase {
        case .foreground, .delayedReply:
            break
        case .beforeRunner:
            wait("\(label) task installation") { foreground.isActive }
        case .duringValidation:
            wait("\(label) off-main validation") { validationStarted.wait(timeout: .now()) == .success }
            precondition(foreground.isActive && backend.settlements.isEmpty, label)
        }

        if phase != .foreground {
            renderer.suspend()
            precondition(!host.active, label)
            renderer.resume()
            precondition(host.active, label)
        }
        switch phase {
        case .foreground: break
        case .delayedReply: backend.releaseReply.signal()
        case .beforeRunner: wire.resume()
        case .duringValidation: releaseValidation.signal()
        }

        wait("\(label) service settlement") { !backend.settlements.isEmpty }
        // Keep the task retained by the coordinator until the queued work and its callbacks drain.
        wire.sync {}
        drainMain()
        runnerQueue.sync {}
        drainMain()
        runnerQueue.sync {}
        drainMain()
        runnerQueue.sync {}
        drainMain()
        wire.sync {}
        drainMain()

        precondition(foreground.isActive == (phase != .delayedReply), "\(label): unexpected task installation")
        let results = backend.settlements
        precondition(results.count == 1, "\(label): duplicate service-result")
        if phase != .foreground {
            precondition(results[0]["status"] as? String == "cancelled" && results[0]["clipboard"] == nil, label)
            precondition(pasteboard.writes.isEmpty && pasteboard.fileWrites.isEmpty, "\(label): late pasteboard write")
        } else {
            precondition(results[0]["status"] as? String == "completed", label)
            if isImageRead {
                let clipboard = results[0]["clipboard"] as? [String: [String: String]]
                precondition(clipboard?["image"]?["data"] == png.base64EncodedString(), label)
            } else if isImageWrite {
                precondition(results[0]["clipboard"] == nil && pasteboard.writes == [png], label)
            } else if isFileRead {
                let clipboard = results[0]["clipboard"] as? [String: [[String: String]]]
                let files = clipboard?["files"] ?? []
                precondition(files.count == 1 && files[0]["name"] == expectedFile.name &&
                             files[0]["mediaType"] == expectedFile.mediaType &&
                             files[0]["data"] == expectedFile.data, label)
            } else if isFileWrite {
                precondition(results[0]["clipboard"] == nil && pasteboard.fileWrites.count == 1, label)
                precondition(pasteboard.fileWrites[0] == fileItems, label)
            }
        }
        let expectedImageReads = isImageRead && (phase == .foreground || phase == .duringValidation) ? 1 : 0
        precondition(pasteboard.typeChecks == expectedImageReads && pasteboard.reads == expectedImageReads, "\(label): unexpected image pasteboard access")
        if isFileRead && (phase == .beforeRunner || phase == .delayedReply) {
            precondition(pasteboard.fileItemCountCalls == 0 && pasteboard.fileItemTypeCalls == 0 &&
                         pasteboard.fileSuggestedNameCalls == 0 && pasteboard.fileDataReads == 0, "\(label): unexpected file pasteboard access")
        }
        if isFileRead && phase == .foreground {
            precondition(pasteboard.fileSuggestedNameCalls == 0, "\(label): explicit filename metadata should not query itemProviders")
        }
        if isFileWrite {
            precondition(pasteboard.fileItemCountCalls == 0 && pasteboard.fileItemTypeCalls == 0 &&
                         pasteboard.fileSuggestedNameCalls == 0 && pasteboard.fileDataReads == 0, "\(label): write-files must not read pasteboard")
        }
        if phase == .beforeRunner || phase == .delayedReply {
            precondition(validationStarted.wait(timeout: .now()) == .timedOut, "\(label): unexpected off-main validation")
        }
        backend.releaseResult.leave()
        wait("\(label) renderer idle") { !screen.navigationBlocked }
        precondition(backend.settlements.count == 1, "\(label): duplicate service-result")
    }

    private static func drainMain() {
        var drained = false
        DispatchQueue.main.async { drained = true }
        wait("main queue fence") { drained }
    }

    private static func wait(_ message: String, until condition: () -> Bool) {
        let deadline = Date().addingTimeInterval(5)
        while !condition() {
            precondition(Date() < deadline, "Timed out waiting for \(message)")
            RunLoop.main.run(until: Date().addingTimeInterval(0.001))
        }
    }
}
