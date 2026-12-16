import Foundation

// Records every request the URL loading system hands to TransferProtocol, so
// checks can see exactly which headers reached each URL.
private final class SeenRequests: @unchecked Sendable {
    private let lock = NSLock()
    private var requests: [String: [URLRequest]] = [:]

    func add(_ request: URLRequest) -> Int {
        lock.lock()
        defer { lock.unlock() }
        let path = request.url?.path ?? ""
        requests[path, default: []].append(request)
        return requests[path]!.count
    }

    func last(_ path: String) -> URLRequest? {
        lock.lock()
        defer { lock.unlock() }
        return requests[path]?.last
    }
}

// Records the adapter's follow-or-refuse decision for each redirecting path.
private final class RedirectDecisions: @unchecked Sendable {
    private let lock = NSLock()
    private var followed: [String: Bool] = [:]

    func record(_ path: String, _ follow: Bool) {
        lock.lock()
        defer { lock.unlock() }
        followed[path] = follow
    }

    func decision(_ path: String) -> Bool? {
        lock.lock()
        defer { lock.unlock() }
        return followed[path]
    }
}

// Redirect targets for the header-stripping checks, keyed by the redirecting path.
private let redirectTargets = [
    "/redirect-same": "https://example.org:443/target-same",
    "/redirect-host": "https://cdn.example.net/target-host",
    "/redirect-port": "https://example.org:8443/target-port",
    // Leaves the origin, then comes back to it.
    "/redirect-away": "https://cdn.example.net/redirect-away-back",
    "/redirect-away-back": "https://example.org/target-away",
    "/redirect-http": "http://example.org/target-http",
    "/redirect-user": "https://user@example.org/target-user",
]

// Intercept every request. A short first response leaves a checkpoint for a
// second manager to resume without using a live server.
private final class TransferProtocol: URLProtocol {
    static let finishDownload = DispatchSemaphore(value: 0)
    static let seen = SeenRequests()

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        let url = request.url!
        let attempt = Self.seen.add(request)
        var code = 200
        var headers = ["ETag": "\"one\""]
        var body = "abc"
        if let target = redirectTargets[url.path] {
            let response = HTTPURLResponse(url: url, statusCode: 302, httpVersion: "HTTP/1.1",
                                           headerFields: ["Location": target])!
            client!.urlProtocol(self, wasRedirectedTo: URLRequest(url: URL(string: target)!), redirectResponse: response)
            return
        }
        switch url.path {
        case "/checkpoint":
            headers["Content-Type"] = "application/octet-stream"
        case "/resume", "/bad-range":
            if let range = request.value(forHTTPHeaderField: "Range") {
                precondition(range == "bytes=3-" && request.value(forHTTPHeaderField: "If-Range") == "\"one\"")
                code = 206
                headers["Content-Range"] = url.path == "/resume" ? "bytes 3-5/6" : "bytes 2-4/6"
                headers["Content-Length"] = "3"
                body = "def"
            } else {
                headers["Content-Length"] = "6"
            }
        case "/changed-206-total":
            // The first response stops after 3 of 6 bytes. The resource then changes to the
            // 5-byte "vwxyz", and no response after the first carries an ETag or Last-Modified,
            // so only the changed Content-Range total shows that the 206 is a different version.
            headers.removeValue(forKey: "ETag")
            if request.value(forHTTPHeaderField: "Range") != nil {
                precondition(request.value(forHTTPHeaderField: "If-Range") == "\"one\"")
                code = 206
                headers["Content-Range"] = "bytes 3-4/5"
                headers["Content-Length"] = "2"
                body = "yz"
            } else if attempt > 1 {
                headers["Content-Length"] = "5"
                body = "vwxyz"
            } else {
                headers["ETag"] = "\"one\""
                headers["Content-Length"] = "6"
            }
        case "/changed-206-modified":
            // No response carries an ETag. The first stops after 3 of 6 bytes and its
            // Last-Modified is 60 s before its Date, so the date becomes the validator. The
            // resource then changes to "uvwxyz" with a new Last-Modified and the same 6-byte
            // total, so only the Last-Modified comparison shows that the 206 is a different version.
            headers.removeValue(forKey: "ETag")
            headers["Content-Length"] = "6"
            if request.value(forHTTPHeaderField: "Range") != nil {
                precondition(request.value(forHTTPHeaderField: "If-Range") == "Wed, 21 Oct 2026 07:28:00 GMT")
                // A server that ignores If-Range and answers with bytes of the new version.
                code = 206
                headers["Last-Modified"] = "Wed, 21 Oct 2026 09:00:00 GMT"
                headers["Date"] = "Wed, 21 Oct 2026 09:05:00 GMT"
                headers["Content-Range"] = "bytes 3-5/6"
                headers["Content-Length"] = "3"
                body = "xyz"
            } else if attempt > 1 {
                headers["Last-Modified"] = "Wed, 21 Oct 2026 09:00:00 GMT"
                headers["Date"] = "Wed, 21 Oct 2026 09:05:00 GMT"
                body = "uvwxyz"
            } else {
                headers["Last-Modified"] = "Wed, 21 Oct 2026 07:28:00 GMT"
                headers["Date"] = "Wed, 21 Oct 2026 07:29:00 GMT"
            }
        case "/changed-200", "/changed-206":
            // The first response stops after 3 of 6 bytes. The resource then changes to "uvwxyz".
            if request.value(forHTTPHeaderField: "Range") != nil {
                precondition(request.value(forHTTPHeaderField: "If-Range") == "\"one\"")
                headers["ETag"] = "\"two\""
                if url.path == "/changed-206" {
                    // A server that ignores If-Range and answers with bytes of the new version.
                    code = 206
                    headers["Content-Range"] = "bytes 3-5/6"
                    headers["Content-Length"] = "3"
                    body = "xyz"
                } else {
                    headers["Content-Length"] = "6"
                    body = "uvwxyz"
                }
            } else {
                headers["Content-Length"] = "6"
                if attempt > 1 {
                    headers["ETag"] = "\"two\""
                    body = "uvwxyz"
                }
            }
        case "/retry":
            precondition(request.httpMethod == "PUT" && request.value(forHTTPHeaderField: "Range") == nil)
            code = 503
            body = ""
        case "/excess":
            body = "abcdefg"
        case "/hold":
            return
        default: break
        }
        let response = HTTPURLResponse(url: url, statusCode: code, httpVersion: "HTTP/1.1", headerFields: headers)!
        client!.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
        client!.urlProtocol(self, didLoad: Data(body.utf8))
        if url.path == "/checkpoint" {
            precondition(Self.finishDownload.wait(timeout: .now() + 10) == .success)
        }
        client!.urlProtocolDidFinishLoading(self)
    }
}

private typealias Object = [String: Any]

private final class Checks {
    let queue = TransferManager.serialQueue()
    let base: URL
    var manager: TransferManager!
    var answer: Result<String, Error>!

    init(_ base: URL) throws {
        self.base = base
        try restart()
    }

    func restart() throws {
        manager = try TransferManager(base: base, queue: queue) {
            let configuration = URLSessionConfiguration.ephemeral
            configuration.protocolClasses = [TransferProtocol.self]
            return configuration
        }
    }

    func reply(_ request: Object) throws -> String {
        let data = try JSONSerialization.data(withJSONObject: request)
        let operation = BlockOperation {
            self.answer = Result { try self.manager.perform(String(decoding: data, as: UTF8.self)) }
        }
        queue.addOperations([operation], waitUntilFinished: true)
        let reply = try answer.get()
        for forbidden in [base.path, "https:", "secret", "Authorization", "X-Client", "headers"] {
            precondition(!reply.contains(forbidden))
        }
        return reply
    }

    func call(_ request: Object) throws -> Object {
        let result = try JSONSerialization.jsonObject(with: Data(reply(request).utf8)) as! Object
        return result["transfer"] as? Object ?? result
    }

    func reject(_ request: Object) {
        if (try? call(request)) != nil { fatalError("Invalid request accepted") }
    }

    func wait(_ id: String, _ state: String, bytes: Int? = nil) throws -> Object {
        for _ in 0..<500 {
            let info = try call(["operation": "status", "transferId": id])
            if info["state"] as? String == state, bytes == nil || info["bytesTransferred"] as? Int == bytes {
                return info
            }
            Thread.sleep(forTimeInterval: 0.01)
        }
        fatalError("Transfer did not reach \(state)")
    }

    func request(_ path: String, _ name: String) -> Object {
        ["operation": "enqueue", "url": "https://example.org/" + path + "?secret=query",
         "direction": "download", "localPath": name, "maxBytes": 6]
    }

    // Caller headers reach a same-origin redirect target only. A redirect to another host or
    // port gets none of them, nor does a later hop back to the first origin. The adapter itself
    // refuses a redirect to plain HTTP or to a URL with userinfo.
    func checkRedirects() throws {
        let decisions = RedirectDecisions()
        manager.redirectDecisionForTest = { path, follow in decisions.record(path, follow) }
        defer { manager.redirectDecisionForTest = nil }
        func follow(_ path: String) throws -> String {
            var job = request(path, path)
            job["headers"] = ["Authorization": "Bearer hidden", "X-Api-Key": "key"]
            return try call(job)["id"] as! String
        }
        let same = try follow("redirect-same")
        _ = try wait(same, "completed")
        let kept = TransferProtocol.seen.last("/target-same")!
        precondition(kept.value(forHTTPHeaderField: "Authorization") == "Bearer hidden")
        precondition(kept.value(forHTTPHeaderField: "X-Api-Key") == "key")
        for path in ["redirect-host", "redirect-port", "redirect-away"] {
            let id = try follow(path)
            _ = try wait(id, "completed")
            let stripped = TransferProtocol.seen.last(path.replacingOccurrences(of: "redirect-", with: "/target-"))!
            precondition(stripped.value(forHTTPHeaderField: "Authorization") == nil)
            precondition(stripped.value(forHTTPHeaderField: "X-Api-Key") == nil)
        }
        for path in ["redirect-http", "redirect-user"] {
            let id = try follow(path)
            // Wait for the adapter's redirect delegate to decide, not for a fixed time.
            var tries = 0
            while decisions.decision("/" + path) == nil {
                tries += 1
                precondition(tries < 500, "redirect for \(path) was not offered to the adapter")
                Thread.sleep(forTimeInterval: 0.01)
            }
            precondition(decisions.decision("/" + path) == false, "adapter followed \(path)")
            precondition(TransferProtocol.seen.last(path.replacingOccurrences(of: "redirect-", with: "/target-")) == nil)
            _ = try call(["operation": "cancel", "transferId": id])
        }
        _ = try call(["operation": "cleanup"])
    }

    // A resumed download whose resource changed is downloaded again from byte 0, whether the
    // server answers 200, wrongly sends a 206 with the new ETag, sends a 206 with no validator
    // and a different total, or sends a 206 with a new Last-Modified and the same total when
    // the stored validator is a date. The old prefix is never kept.
    func checkChangedResource(_ files: URL) throws {
        for (path, expected) in [("changed-200", "uvwxyz"), ("changed-206", "uvwxyz"), ("changed-206-total", "vwxyz"),
                                 ("changed-206-modified", "uvwxyz")] {
            let id = try call(request(path, path))["id"] as! String
            let paused = try wait(id, "paused")
            precondition(paused["bytesTransferred"] as? Int == 3)
            _ = try call(["operation": "resume", "transferId": id])
            _ = try wait(id, "completed")
            let saved = try Data(contentsOf: files.appendingPathComponent(path))
            precondition(saved == Data(expected.utf8), "\(path) saved a spliced or stale file")
        }
        _ = try call(["operation": "cleanup"])
    }

    func checkPromotion(_ root: URL) throws {
        let files = FileManager.default
        let target = root.appendingPathComponent("files/checkpoint")
        let temporary = root.appendingPathComponent("checkpoints.tmp")
        let manifest = root.appendingPathComponent("checkpoints.json")
        let old = Data("old".utf8)
        let new = Data("abc".utf8)
        try old.write(to: target)
        let id = try call(request("checkpoint", "checkpoint"))["id"] as! String
        // Block manifest replacement after the data callback has saved its progress.
        _ = try wait(id, "running", bytes: 3)
        try files.createDirectory(at: temporary, withIntermediateDirectories: false)
        TransferProtocol.finishDownload.signal()
        _ = try wait(id, "failed")
        try files.removeItem(at: temporary)
        let unchanged = try Data(contentsOf: target)
        precondition(unchanged == old)
        try restart()
        _ = try call(["operation": "cleanup"])

        // Block only the final save, after the rename has committed the download.
        manager.afterPromoteForTest = {
            try! files.createDirectory(at: temporary, withIntermediateDirectories: false)
        }
        let completedID = try call(request("digest", "checkpoint"))["id"] as! String
        let part = root.appendingPathComponent("staging/" + completedID + ".part")
        func checkVerified(_ info: Object, _ state: String) {
            let sha = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
            precondition(info["id"] as? String == completedID && info["state"] as? String == state)
            precondition(info["bytesTransferred"] as? Int == 3 && info["totalBytes"] as? Int == 3)
            precondition(info["sha256"] as? String == sha && info["error"] == nil)
        }
        func checkManifest(_ data: Data, _ state: String) throws {
            let saved = try JSONSerialization.jsonObject(with: data) as! Object
            let records = saved["records"] as! [Object]
            precondition(records.count == 1)
            checkVerified(records[0]["info"] as! Object, state)
        }
        func checkDestination() throws {
            let contents = try Data(contentsOf: target)
            precondition(contents == new && !files.fileExists(atPath: part.path))
        }
        checkVerified(try wait(completedID, "completed"), "completed")
        try checkDestination()
        let pending = try Data(contentsOf: manifest)
        try checkManifest(pending, "committing")
        try files.removeItem(at: temporary)
        try restart()
        let status = ["operation": "status", "transferId": completedID]
        checkVerified(try call(status), "completed")
        try checkManifest(Data(contentsOf: manifest), "completed")
        try checkDestination()

        // Replay the same checkpoint before rename, then with a mismatched destination.
        try old.write(to: target)
        try new.write(to: part)
        try pending.write(to: manifest)
        try restart()
        checkVerified(try call(status), "completed")
        try checkDestination()
        try old.write(to: target)
        try pending.write(to: manifest)
        try restart()
        _ = try wait(completedID, "failed")
    }

    func checkRestoredStatus(_ root: URL) throws {
        let manifest = root.appendingPathComponent("checkpoints.json")
        var saved = try JSONSerialization.jsonObject(with: Data(contentsOf: manifest)) as! Object
        var records = saved["records"] as! [Object]
        var cancelled = records[0]["info"] as! Object
        precondition(cancelled["state"] as? String == "cancelled")
        cancelled["error"] = "Transfer failed."
        records[0]["info"] = cancelled
        var failed = records[1]["info"] as! Object
        failed["state"] = "failed"
        records[1]["info"] = failed
        var incomplete = records[2]["info"] as! Object
        incomplete["state"] = "completed"
        records[2]["info"] = incomplete
        saved["records"] = records
        try JSONSerialization.data(withJSONObject: saved).write(to: manifest)
        try restart()
        let raw = try reply(["operation": "status", "allowMetered": false])
        let status = try JSONSerialization.jsonObject(with: Data(raw.utf8)) as! Object
        let list = status["transfers"] as! [Object]
        precondition(list.count == 7)
        precondition(list.filter { $0["state"] as? String == "cancelled" && $0["error"] == nil }.count == 6)
        precondition(list.contains { $0["state"] as? String == "failed" && $0["error"] as? String == "Transfer failed." })
        try Data(raw.utf8).write(to: base.appendingPathComponent("status.json"))
    }

    func run() throws {
        let root = base.appendingPathComponent("gofastr-transfers")
        let files = root.appendingPathComponent("files")
        let staging = root.appendingPathComponent("staging")
        let manager = FileManager.default
        for flag: Any in [true, "false", 0, NSNull()] {
            reject(["operation": "status", "allowMetered": flag])
        }
        try checkRedirects()
        try checkChangedResource(files)
        try checkPromotion(root)
        _ = try call(["operation": "cleanup", "allowMetered": false])
        let valid = request("resume", "reports/item")
        for path in ["../escape", "/absolute", "a//b", "a/../b", "a\0b", "a\nb", "a\\b", "a:b", "a/ b",
                     String(repeating: "é", count: 129)] {
            reject(request("hold", path))
        }
        for url in ["http://example.org", "https://user@example.org", "https://example.org:0",
                    "https://example.org:65536", "https://bad host", "https://example.org/%zz"] {
            var bad = valid
            bad["url"] = url
            reject(bad)
        }
        for headers in [["Range": "bytes=2-"], ["Header": "1", "header": "2"], ["X-Test": "\r\n"],
                        ["X-Test": String(repeating: "z", count: 1025)]] {
            var bad = valid
            bad["headers"] = headers
            reject(bad)
        }
        try manager.createSymbolicLink(at: files.appendingPathComponent("link"), withDestinationURL: base)
        reject(request("hold", "link/escape"))
        var oversized = valid
        oversized["maxBytes"] = (64 << 20) + 1
        reject(oversized)
        let id = try call(valid)["id"] as! String
        let paused = try wait(id, "paused")
        precondition(paused["bytesTransferred"] as? Int == 3)
        let orphan = staging.appendingPathComponent("orphan.part")
        try Data().write(to: orphan)
        try restart()
        precondition(!manager.fileExists(atPath: orphan.path))
        _ = try call(["operation": "resume", "transferId": id, "allowMetered": false])
        let completed = try wait(id, "completed")
        precondition(completed["sha256"] as? String == "bef57ec7f53a6d40beb640a780a639c83bc29ac8a9816f1fc6c5c6dcd93c4721")
        let saved = try Data(contentsOf: files.appendingPathComponent("reports/item"))
        precondition(saved == Data("abcdef".utf8))

        let invalid = try call(request("bad-range", "bad-range"))["id"] as! String
        _ = try wait(invalid, "paused")
        _ = try call(["operation": "resume", "transferId": invalid])
        _ = try wait(invalid, "failed")
        precondition(!manager.fileExists(atPath: staging.appendingPathComponent(invalid + ".part").path))
        precondition(!manager.fileExists(atPath: files.appendingPathComponent("bad-range").path))

        var upload = request("retry", "reports/item")
        upload["direction"] = "upload"
        let retry = try call(upload)["id"] as! String
        let reset = try wait(retry, "paused")
        precondition(reset["bytesTransferred"] as? Int == 0)
        _ = try call(["operation": "cancel", "transferId": retry, "allowMetered": false])

        var mismatch = request("digest", "reports/item")
        mismatch["expectedSha256"] = String(repeating: "0", count: 64)
        for job in [request("excess", "reports/item"), mismatch] {
            let failed = try call(job)["id"] as! String
            _ = try wait(failed, "failed")
            let unchanged = try Data(contentsOf: files.appendingPathComponent("reports/item"))
            precondition(unchanged == saved)
            precondition(!manager.fileExists(atPath: staging.appendingPathComponent(failed + ".part").path))
        }
        var auth = request("hold", "private")
        auth["headers"] = ["Authorization": "Bearer hidden", "Proxy-Authorization": "hidden", "X-Client": "test"]
        let held = try call(auth)["id"] as! String
        _ = try call(["operation": "pause", "transferId": held, "allowMetered": false])
        let json = try String(contentsOf: root.appendingPathComponent("checkpoints.json"), encoding: .utf8)
        precondition(!json.contains("hidden") && json.contains("X-Client"))
        try restart()
        _ = try wait(held, "failed")
        try Data().write(to: orphan)
        let cleanup = try call(["operation": "cleanup"])
        precondition(cleanup["removedEntries"] as? Int == 6 && cleanup["removedPartFiles"] as? Int == 1)
        for n in 0..<8 {
            let queued = try call(request("hold", "item\(n)"))["id"] as! String
            _ = try call(["operation": "cancel", "transferId": queued])
        }
        reject(request("hold", "ninth"))
        let list = try call(["operation": "status"])["transfers"] as! [Object]
        precondition(list.count == 8 && list.allSatisfy { $0["state"] as? String == "cancelled" })
        try checkRestoredStatus(root)
    }
}

@main
private enum TransfersChecks {
    static func main() throws {
        try Checks(URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)).run()
    }
}
