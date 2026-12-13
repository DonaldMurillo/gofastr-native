import Foundation

// The Foundation-only host operation references this renderer failure.
enum MobileServiceFailure: Error { case invalid }

@main
enum HealthPolicyChecks {
    static func main() throws {
        let scope = #"{"type":"steps","access":"read"}"#
        let write = #"{"type":"weight","access":"write"}"#
        for operation in ["status", "authorize"] {
            func request(_ items: String) -> HealthRequest? {
                HealthRequest(#"{"operation":"\#(operation)","scopes":[\#(items)]}"#)
            }
            guard case .permissions(let action, let scopes) = request(scope + "," + write) else { fatalError() }
            precondition(action == operation && scopes.count == 2)
            precondition(scopes.allSatisfy { $0.permission["state"] == "unavailable" })
            precondition(request("") == nil && request(scope + "," + scope) == nil)
            precondition(request(#"{"type":"sleep","access":"read","extra":true}"#) == nil)
            precondition(request(#"{"type":"workout","access":"read"}"#) == nil)
            precondition(request(#"{"type":"steps","access":"share"}"#) == nil)
        }

        func read(_ type: String = "heart-rate", from: String = "2026-01-01T00:00:00.125Z",
                  to: String = "2026-01-01T00:00:01Z", limit: String = "1", extra: String = "") -> HealthRequest? {
            HealthRequest(#"{"operation":"read","type":"\#(type)","startTime":"\#(from)","endTime":"\#(to)","maxRecords":\#(limit)\#(extra)}"#)
        }
        precondition(read("workout") == nil && read(extra: #","scopes":[]"#) == nil)
        for limit in ["0", "-1", "65", "1.5", "true", #""1""#] {
            precondition(read(limit: limit) == nil)
        }
        for date in ["1969-12-31T23:59:59Z", "2026-01-01", "2025-02-29T00:00:00Z",
                     "2026-01-01T00:00:01Z", "2026-01-01T00:00:02Z"] {
            precondition(read(from: date) == nil)
        }
        precondition(read("sleep", to: "2026-02-01T01:00:00.125+01:00", limit: "64") != nil)
        precondition(read("steps", to: "2026-02-01T00:00:00.125000001Z") == nil)
        precondition(HealthKind.steps.accepts(1_000_000) && !HealthKind.steps.accepts(1.5))
        precondition(!HealthKind.sleep.accepts(44_641) && !HealthKind.weight.accepts(1001))
        precondition(!HealthKind.weight.accepts(.infinity) && !HealthKind.heartRate.accepts(.nan))

        var stops = 0, replies = 0
        let old = HealthPending { result in
            guard case .cancelled = result else { fatalError() }
            replies += 1
        }!
        old.stopQuery = { stops += 1 }
        precondition(HealthPending { _ in fatalError() } == nil)
        HealthPending.cancel()
        HealthPending.cancel()
        let current = HealthPending { result in
            guard case .completed = result else { fatalError() }
            replies += 1
        }!
        old.finish(.failed(nil))
        current.finish(.completed("{}"))
        current.finish(.failed(nil))
        precondition(stops == 1 && replies == 2)

        guard case .read(let night) = read("sleep", from: "2026-01-01T00:00:00Z", to: "2026-01-01T08:00:00Z"),
              case .read(let morning) = read(from: "2026-01-01T08:00:00Z", to: "2026-01-01T09:00:00Z")
        else { fatalError() }
        let cutoff = night.end.date
        let stageStart = cutoff.addingTimeInterval(-15 * 60)
        let pulse = HealthRead(kind: .heartRate, start: night.start, end: night.end, limit: 1)
        precondition(night.sampleTimes(startDate: stageStart, endDate: cutoff) != nil)
        precondition(night.sampleTimes(startDate: stageStart, endDate: cutoff.addingTimeInterval(1)) == nil)
        precondition(night.sampleTimes(startDate: cutoff, endDate: cutoff) == nil)
        precondition(pulse.sampleTimes(startDate: cutoff, endDate: cutoff) == nil)
        precondition(morning.sampleTimes(startDate: cutoff, endDate: cutoff) != nil)

        guard case .read(let query) = read(from: "2026-01-01T00:00:00.100Z", to: "2026-01-01T00:00:01.100Z"),
              case .read(let sleep) = read("sleep", from: "2026-01-01T07:45:00.100Z", to: "2026-01-01T08:00:00.100Z")
        else { fatalError() }
        let format = HealthInstant.formatter()
        func sample(_ date: Date, value: Double = 71.5) -> [String: Any]? {
            query.record(id: UUID(), startDate: date, endDate: date.addingTimeInterval(0.25), value: value, format: format)
        }
        precondition(sample(query.start.date.addingTimeInterval(-0.01)) == nil && sample(query.end.date) == nil)
        precondition(sample(query.end.date.addingTimeInterval(-0.125)) != nil)
        precondition(sample(query.start.date, value: 301) == nil && sample(query.start.date, value: -1) == nil)
        let record = sample(query.start.date)!
        precondition(Set(record.keys) == ["type", "id", "startTime", "endTime", "value", "unit"])
        precondition(record["startTime"] as? String == "2026-01-01T00:00:00.100000000Z")
        precondition(record["endTime"] as? String == "2026-01-01T00:00:00.100000000Z")
        let stage = sleep.record(id: UUID(), startDate: sleep.start.date, endDate: sleep.end.date, value: 15, format: format)!
        precondition(stage["startTime"] as? String == "2026-01-01T07:45:00.100000000Z")
        precondition(stage["endTime"] as? String == "2026-01-01T08:00:00.100000000Z")
        for sample in [record, stage] {
            let data = try JSONSerialization.data(withJSONObject: ["operation": "read", "records": [sample]])
            print(String(decoding: data, as: UTF8.self))
        }
    }
}
