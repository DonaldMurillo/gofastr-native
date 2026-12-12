import Foundation

func rejects(_ body: () throws -> Void) {
    do {
        try body()
        fatalError("Accepted invalid media operation")
    } catch {}
}

for payload in CommandLine.arguments.dropFirst(2) {
    _ = try MediaLibraryRequest(payload)
}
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
for file in [first, second, cancelled, small] {
    file.remove()
    precondition(!FileManager.default.fileExists(atPath: file.url.path))
}
store.clear()
