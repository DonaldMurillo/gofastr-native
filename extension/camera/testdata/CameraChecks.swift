import Foundation

@main
enum CameraChecks {
    static func main() throws {
        let payload = try String(contentsOfFile: CommandLine.arguments[1], encoding: .utf8)
        var config = try IOSCameraConfig.decode(payload)
        precondition(config.lens == .front && config.focus.mode == .point && config.torch == .auto)
        precondition(config.exposure.mode == .locked && config.actions?.map(\.key) == ["action.album"])
        let flags: [(String, KeyPath<IOSCameraConfig, Bool>)] = [
            ("allowZoom", \.allowZoom), ("allowTorch", \.allowTorch),
            ("allowFocus", \.allowFocus), ("allowExposure", \.allowExposure)
        ]
        for (name, key) in flags {
            let field = "\"\(name)\":true,"
            precondition(payload.contains(field) && config[keyPath: key])
            for replacement in ["", "\"\(name)\":null,", "\"\(name)\":false,"] {
                let decoded = try IOSCameraConfig.decode(payload.replacingOccurrences(of: field, with: replacement))
                for (other, path) in flags {
                    precondition(decoded[keyPath: path] == (other != name))
                }
            }
            for invalid in ["\"true\"", "1", "0", "[]", "{}"] {
                let bad = payload.replacingOccurrences(of: field, with: "\"\(name)\":\(invalid),")
                precondition((try? IOSCameraConfig.decode(bad)) == nil)
            }
        }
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

        precondition(IOSCameraPhotoPriority(exposureLocked: true) == .speed)
        precondition(IOSCameraPhotoPriority(exposureLocked: false) == .systemDefault)

        let manager = FileManager.default
        func files() throws -> Set<String> {
            Set(try manager.contentsOfDirectory(atPath: manager.temporaryDirectory.path).filter { $0.hasPrefix("camera-") })
        }
        let before = try files()
        let bytes = Data(count: 1 << 20)
        let still = IOSCameraStill(jpeg: bytes)
        precondition(still?.jpeg == bytes)
        let during = try files()
        precondition(during == before)
        precondition(IOSCameraStill(jpeg: Data()) == nil)
        precondition(IOSCameraStill(jpeg: Data(count: bytes.count + 1)) == nil)
        let after = try files()
        precondition(after == before)
    }
}
