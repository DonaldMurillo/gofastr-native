import Foundation

// Intercept every request. A short first response leaves a checkpoint for a
// second manager to resume without using a live server.
private final class TransferProtocol: URLProtocol {
    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }
    override func stopLoading() {}

    override func startLoading() {
        let url = request.url!
        var code = 200
        var headers = ["ETag": "\"one\""]
        var body = "abc"
        switch url.path {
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

    func call(_ request: Object) throws -> Object {
        let data = try JSONSerialization.data(withJSONObject: request)
        let operation = BlockOperation {
            self.answer = Result { try self.manager.perform(String(decoding: data, as: UTF8.self)) }
        }
        queue.addOperations([operation], waitUntilFinished: true)
        let reply = try answer.get()
        for forbidden in [base.path, "https:", "secret", "Authorization", "X-Client", "headers"] {
            precondition(!reply.contains(forbidden))
        }
        let result = try JSONSerialization.jsonObject(with: Data(reply.utf8)) as! Object
        return result["transfer"] as? Object ?? result
    }

    func reject(_ request: Object) {
        if (try? call(request)) != nil { fatalError("Invalid request accepted") }
    }

    func wait(_ id: String, _ state: String) throws -> Object {
        for _ in 0..<500 {
            let info = try call(["operation": "status", "transferId": id])
            if info["state"] as? String == state { return info }
            Thread.sleep(forTimeInterval: 0.01)
        }
        fatalError("Transfer did not reach \(state)")
    }

    func request(_ path: String, _ name: String) -> Object {
        ["operation": "enqueue", "url": "https://example.org/" + path + "?secret=query",
         "direction": "download", "localPath": name, "maxBytes": 6]
    }

    func run() throws {
        let root = base.appendingPathComponent("gofastr-transfers")
        let files = root.appendingPathComponent("files")
        let staging = root.appendingPathComponent("staging")
        let manager = FileManager.default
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
        _ = try call(["operation": "resume", "transferId": id])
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
        _ = try call(["operation": "cancel", "transferId": retry])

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
        _ = try call(["operation": "pause", "transferId": held])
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
    }
}

@main
private enum TransfersChecks {
    static func main() throws {
        try Checks(URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)).run()
    }
}
