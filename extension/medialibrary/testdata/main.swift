import Foundation

func rejects(_ body: () throws -> Void) {
    do {
        try body()
        fatalError("Accepted invalid media operation")
    } catch {}
}

var admissionChecks = 0
for payload in CommandLine.arguments.dropFirst(2) {
    let request = try MediaLibraryRequest(payload)
    // Only pick-media needs an admitted action to start. list-albums checks
    // admission where it would prompt, in the UIKit adapter.
    let pick = payload.contains(#""operation":"pick-media""#)
    precondition(request.mayStart(admittedAction: true))
    precondition(request.mayStart(admittedAction: false) == !pick)
    admissionChecks += pick ? 1 : 0
}
precondition(admissionChecks == 1)
for (cancelled, failed) in [(false, false), (true, false), (false, true)] {
    var delivery = MediaLibraryImageDelivery()
    precondition(!delivery.accept(degraded: true, cancelled: false, failed: false))
    precondition(delivery.accept(degraded: cancelled || failed, cancelled: cancelled, failed: failed))
    precondition(!delivery.accept(degraded: false, cancelled: false, failed: false))
    precondition(!delivery.accept(degraded: false, cancelled: true, failed: true))
}
for payload in [
    #"{"operation":"access-status","kind":"audio"}"#,
    #"{"operation":"access-status","kind":"photo","offset":0}"#,
    #"{"operation":"list-albums","kind":"photo","maxAlbums":true}"#,
    #"{"operation":"list-albums","kind":"video","maxAlbums":65}"#,
    #"{"operation":"browse-album","albumId":"album-0123456789abcdef0123456789abcdef","kind":"mixed","limit":33}"#,
    #"{"operation":"browse-album","albumId":"album-0123456789abcdef0123456789abcdef","kind":"mixed","limit":1,"offset":10001}"#,
    #"{"operation":"thumbnail","assetId":"media-0123456789abcdef0123456789abcdef","maxDimension":513,"maxBytes":1}"#,
    #"{"operation":"thumbnail","assetId":"media-0123456789abcdef0123456789abcdef","maxDimension":32,"maxBytes":36865}"#,
    #"{"operation":"pick-media","kind":"mixed","maxItems":17,"maxItemBytes":5,"maxTotalBytes":10}"#,
    #"{"operation":"pick-media","kind":"mixed","maxItems":1,"maxItemBytes":5,"maxTotalBytes":4}"#,
    #"{"operation":"release","assetId":"../photo.jpg"}"#
] {
    rejects { _ = try MediaLibraryRequest(payload) }
}
for raw in ["../Album", "file:///private", "a\\b", "A\nB", String(repeating: "é", count: 49)] {
    precondition(MediaLibraryRequest.title(raw) == "Album")
}
precondition(MediaLibraryRequest.title("  Family  ") == "Family")
precondition(MediaLibraryFormat("video/mp4", matching: "photo") == nil)
precondition(MediaLibraryFormat("image/gif", matching: "mixed") == nil)
let photo = MediaLibraryFormat("image/jpeg", matching: "mixed")!
let video = MediaLibraryFormat("video/quicktime", matching: "video")!
let root = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
let store = MediaLibrarySnapshots(root: root)
let input = root.appendingPathComponent("private-name.jpg")
let data = Data(repeating: 42, count: 65537)
try data.write(to: input)
let budget = try store.prepare(count: 2, total: 70000)
precondition(budget == 70000)
let first = try MediaLibrarySnapshot(in: store, format: photo, limit: data.count)
try first.copy(input) { false }
try first.finish()
let copy = try Data(contentsOf: first.url)
precondition(copy == data)
rejects { _ = try store.prepare(count: 16, total: 1) }
let remaining = try store.prepare(count: 1, total: 256 << 20)
precondition(remaining == (256 << 20) - data.count)
let second = try MediaLibrarySnapshot(in: store, format: video, limit: 4)
try second.append(Data([1, 2]))
rejects { try second.append(Data([3, 4, 5])) }
precondition(second.size == 2)
try second.append(Data([3, 4]))
try second.finish()
let result: [String: Any] = ["operation": "pick-media", "items": [
    photo.item(first.id, bytes: first.size), video.item(second.id, bytes: second.size)
]]
let json = try JSONSerialization.data(withJSONObject: result)
print(String(decoding: json, as: UTF8.self))
let cancelled = try MediaLibrarySnapshot(in: store, format: photo, limit: data.count)
rejects { try cancelled.copy(input) { true } }
rejects { try cancelled.finish() }
let small = try MediaLibrarySnapshot(in: store, format: photo, limit: data.count - 1)
rejects { try small.copy(input) { false } }
store.commit([first, second])
store.rollback([cancelled, small])
precondition(store.release(first.id) == 1 && store.release(first.id) == 0)
precondition(store.release(nil) == 1)
for file in [first, second, cancelled, small] {
    precondition(!FileManager.default.fileExists(atPath: file.url.path))
}

func snapshot(source: String? = nil) throws -> MediaLibrarySnapshot {
    let file = try MediaLibrarySnapshot(in: store, format: photo, limit: 3, sourceID: source)
    try file.append(Data([1, 2, 3]))
    try file.finish()
    return file
}

// Queue the real delivery callback without draining main until the selection
// changes. The authorization status stays limited throughout.
func drainMain(until done: () -> Bool) {
    let deadline = Date().addingTimeInterval(2)
    while !done() && Date() < deadline { RunLoop.main.run(until: Date().addingTimeInterval(0.01)) }
    precondition(done())
}

for operation in ["thumbnail", "browse-album", "list-albums", "pick-media"] {
    var visible: Set<String> = ["kept", "removed"]
    let contributors: Set<String> = operation == "thumbnail" ? ["removed"] : visible
    let catalog = MediaLibraryCatalog(current: { .partial }, visibleCount: { ids in
        precondition(Thread.isMainThread && ids == contributors)
        return ids.intersection(visible).count
    }, discardInvisible: {
        store.discardInvisible { visible.contains($0) }
    })
    catalog.albums.insert(["album": "selected"])
    catalog.assets.insert(["handle": "removed"])
    let stale = try snapshot(source: "removed")
    let kept = try snapshot(source: "kept")
    let scoped = try snapshot()
    store.commit([stale, kept, scoped])
    let batch = operation == "pick-media" ? [try snapshot(source: "removed")] : []
    var result: String?
    catalog.deliver(access: .partial, contributors: contributors, active: { true }, denied: {
        store.rollback(batch)
        result = "denied"
    }) {
        store.commit(batch)
        result = operation
    }
    precondition(result == nil)
    visible.remove("removed")
    drainMain { result != nil }
    precondition(result == "denied")
    precondition(catalog.albums.values.isEmpty && catalog.assets.values.isEmpty)
    precondition(Set(store.staged.keys) == [kept.id, scoped.id])
    for file in [stale] + batch { precondition(!FileManager.default.fileExists(atPath: file.url.path)) }
    precondition(store.release(nil) == 2)
}

for count: Int? in [nil, 1] {
    let catalog = MediaLibraryCatalog(current: { .partial }, visibleCount: { _ in count }, discardInvisible: {})
    var delivered: Bool?
    catalog.deliver(access: .partial, contributors: ["photo"], active: { true }, denied: { delivered = false }) {
        delivered = true
    }
    drainMain { delivered != nil }
    precondition(delivered == (count == 1))
}
let pickerOnly = MediaLibraryCatalog(current: { fatalError() }, visibleCount: { _ in fatalError() },
                                     discardInvisible: { fatalError() })
var picked = false
pickerOnly.deliver(access: nil, contributors: [], active: { true }, denied: { fatalError() }) { picked = true }
drainMain { picked }

#if os(Linux)
// Root bypasses directory write permissions. Exercise unlink failures as a
// regular user so the budget reflects the actual files left on disk.
if geteuid() != 0 {
    let file = try snapshot()
    let abandoned = try snapshot()
    store.commit([file])
    let files = FileManager.default
    try files.setAttributes([.posixPermissions: 0o500], ofItemAtPath: store.directory.path)
    defer { try? files.setAttributes([.posixPermissions: 0o700], ofItemAtPath: store.directory.path) }
    precondition(store.release(file.id) == 0 && store.staged[file.id] === file)
    precondition(files.fileExists(atPath: file.url.path))
    let reduced = try store.prepare(count: 1, total: 256 << 20)
    precondition(reduced == (256 << 20) - 6)
    store.rollback([abandoned])
    precondition(files.fileExists(atPath: abandoned.url.path))
    precondition(store.release(nil) == 0 && store.staged[file.id] === file)
    try files.setAttributes([.posixPermissions: 0o700], ofItemAtPath: store.directory.path)
    store.rollback([])
    precondition(!files.fileExists(atPath: abandoned.url.path))
    let retryBudget = try store.prepare(count: 1, total: 256 << 20)
    precondition(retryBudget == (256 << 20) - 3)
    precondition(store.release(file.id) == 1 && store.staged.isEmpty)
    precondition(!files.fileExists(atPath: file.url.path))
    let restored = try store.prepare(count: 16, total: 256 << 20)
    precondition(restored == 256 << 20)
}
#endif
store.clear()
