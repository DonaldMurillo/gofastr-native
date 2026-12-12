import Foundation

@main
enum CameraChecks {
    static func main() throws {
        let payload = try String(contentsOfFile: CommandLine.arguments[1], encoding: .utf8)
        var config = try IOSCameraConfig.decode(payload)
        precondition(config.lens == .front && config.focus.mode == .point && config.torch == .auto)
        precondition(config.exposure.mode == .locked && config.actions?.map(\.key) == ["action.album"])
        for (field, invalid) in [
            ("front", "external"), ("\"zoom\":10", "\"zoom\":11"), ("\"auto\"", "\"flash\""),
            ("\"point\"", "\"locked\""), ("\"pointX\":0", "\"pointX\":-1"), (",\"pointY\":1", ""),
            ("-4", "-5"), ("320", "641"), ("album", "../private"), ("Album", "A\\nB")
        ] {
            let bad = payload.replacingOccurrences(of: field, with: invalid)
            precondition((try? IOSCameraConfig.decode(bad)) == nil)
        }
        let limits = IOSCameraLimits(minZoom: 1.5, maxZoom: 3, minEV: -2, maxEV: 6, torch: true, point: true)
        precondition(limits.zoomFactor(0) == 1.5 && limits.zoomFactor(10) == 3)
        precondition(limits.bias(-4) == -2 && limits.bias(6) == 4)
        config.adjust(.zoomOut, limits: limits)
        config.adjust(.brighter, limits: limits)
        precondition(config.zoom == 2.5 && config.exposure.compensationEV == -1.5)
        config.adjust(.torch, limits: limits)
        precondition(config.torch == .on)
        config.adjust(.torch, limits: limits)
        precondition(config.torch == .off)
        config.tap(x: 1.1, y: -1)
        config.tap(x: .nan, y: 0.5)
        precondition(config.focus.pointX == 1 && config.focus.pointY == 0)
        let fixed = IOSCameraLimits(minZoom: .nan, maxZoom: 1, minEV: 5, maxEV: 6, torch: false, point: false)
        precondition(fixed.zoom == nil && fixed.exposure == nil)
        config.adjust(.torch, limits: fixed)
        precondition(config.torch == .off)

        var frozen = try IOSCameraConfig.decode(payload.replacingOccurrences(of: "true", with: "false"))
        frozen.adjust(.zoomOut, limits: limits)
        frozen.adjust(.brighter, limits: limits)
        frozen.adjust(.torch, limits: limits)
        frozen.tap(x: 0.5, y: 0.5)
        precondition(frozen.zoom == 10 && frozen.exposure.compensationEV == -4 &&
                     frozen.torch == .auto && frozen.focus.pointX == 0)

        let manager = FileManager.default
        func files() throws -> Set<String> {
            Set(try manager.contentsOfDirectory(atPath: manager.temporaryDirectory.path).filter { $0.hasPrefix("camera-") })
        }
        let before = try files()
        let file = IOSCameraFile()
        precondition(!file.write(Data()) && !file.write(Data(count: IOSCameraFile.maxBytes + 1)))
        let rejected = try files()
        precondition(rejected == before)
        precondition(file.write(Data(count: IOSCameraFile.maxBytes)))
        let created = try files().subtracting(before)
        precondition(created.count == 1 && created.first?.hasSuffix(".jpg") == true)
        file.remove()
        file.remove()
        let after = try files()
        precondition(after == before)
    }
}
