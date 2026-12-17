import Foundation
import CoreFoundation

// Keep fractional seconds separate from Date so rounding cannot admit a
// window longer than 31 days or move a heart-rate result across its boundary.
struct HealthInstant: Comparable {
    let seconds: Int64
    let nanos: Int

    static func < (lhs: Self, rhs: Self) -> Bool {
        (lhs.seconds, lhs.nanos) < (rhs.seconds, rhs.nanos)
    }

    static func formatter() -> DateFormatter {
        let format = DateFormatter()
        format.locale = Locale(identifier: "en_US_POSIX")
        format.calendar = Calendar(identifier: .gregorian)
        format.timeZone = TimeZone(secondsFromGMT: 0)
        format.dateFormat = "yyyy-MM-dd'T'HH:mm:ssXXXXX"
        format.isLenient = false
        return format
    }

    init?(_ raw: String, format: DateFormatter) {
        guard raw.utf8.count <= 64,
              raw.range(of: #"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}([.,][0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})\z"#,
                        options: .regularExpression) != nil else { return nil }
        let zone = raw.suffix(raw.hasSuffix("Z") ? 1 : 6)
        let fraction = raw.dropLast(zone.count).dropFirst(20)
        guard let date = format.date(from: String(raw.prefix(19)) + zone), date.timeIntervalSince1970 >= 0,
              let nanos = Int((fraction + "000000000").prefix(9)) else { return nil }
        self.seconds = Int64(date.timeIntervalSince1970)
        self.nanos = nanos
    }

    init?(_ date: Date) {
        let time = date.timeIntervalSince1970
        guard time >= 0, time < 253402300800 else { return nil } // RFC3339 ends in year 9999.
        seconds = Int64(time)
        nanos = Int(((time - Double(seconds)) * 1e9).rounded())
    }

    var date: Date { Date(timeIntervalSince1970: Double(seconds) + Double(nanos) / 1e9) }

    func string(_ format: DateFormatter) -> String {
        let whole = format.string(from: Date(timeIntervalSince1970: Double(seconds)))
        return String(whole.dropLast()) + String(format: ".%09dZ", nanos)
    }
}

enum HealthKind: String {
    case steps, weight, sleep
    case heartRate = "heart-rate"

    var unit: String {
        switch self {
        case .steps: return "count"
        case .heartRate: return "bpm"
        case .weight: return "kg"
        case .sleep: return "min"
        }
    }

    func accepts(_ value: Double) -> Bool {
        guard value.isFinite, value >= 0 else { return false }
        switch self {
        case .steps: return value <= 1_000_000 && value.rounded() == value
        case .heartRate: return value <= 300
        case .weight: return value <= 1000
        case .sleep: return value <= 31 * 24 * 60
        }
    }
}

struct HealthScope: Hashable {
    let kind: HealthKind
    let access: String

    // HealthKit hides read decisions even after authorization completes.
    // Write scopes are unsupported.
    var permission: [String: String] {
        ["type": kind.rawValue, "access": access, "state": "unavailable"]
    }
}

struct HealthRead {
    let kind: HealthKind
    let start: HealthInstant
    let end: HealthInstant
    let limit: Int

    // Heart rate is a point at the sample start, even when its source interval ends later.
    var sampleStarts: Range<HealthInstant> { start..<end }
    var sampleEnds: PartialRangeThrough<HealthInstant>? { kind == .heartRate ? nil : ...end }

    private func instant(_ date: Date) -> HealthInstant? {
        // Date can round a fractional boundary. Restore the requested nanoseconds.
        if date == end.date { return end }
        if date == start.date { return start }
        return HealthInstant(date)
    }

    func sampleTimes(startDate: Date, endDate: Date) -> (start: HealthInstant, end: HealthInstant)? {
        guard endDate >= startDate, let first = instant(startDate), sampleStarts.contains(first) else { return nil }
        guard let ends = sampleEnds else { return (first, first) }
        guard let finish = instant(endDate), ends.contains(finish) else { return nil }
        return (first, finish)
    }

    func record(id: UUID, startDate: Date, endDate: Date, value: Double, format: DateFormatter) -> [String: Any]? {
        guard kind.accepts(value), let times = sampleTimes(startDate: startDate, endDate: endDate) else { return nil }
        return ["id": id.uuidString, "type": kind.rawValue, "unit": kind.unit, "value": value,
                "startTime": times.start.string(format), "endTime": times.end.string(format)]
    }
}

enum HealthRequest {
    case permissions(String, [HealthScope])
    case read(HealthRead)
    case write

    init?(_ payload: String) {
        guard payload.utf8.count <= MobileServiceExtensionOperation.maximumPayloadBytes,
              let json = try? JSONSerialization.jsonObject(with: Data(payload.utf8)) as? [String: Any],
              let operation = json["operation"] as? String else { return nil }
        switch operation {
        case "status", "authorize":
            guard json.count == 2, let items = json["scopes"] as? [[String: String]],
                  (1...8).contains(items.count) else { return nil }
            var scopes: [HealthScope] = []
            for item in items {
                guard item.count == 2, let kind = HealthKind(rawValue: item["type"] ?? ""),
                      let access = item["access"], access == "read" || access == "write" else { return nil }
                let scope = HealthScope(kind: kind, access: access)
                guard !scopes.contains(scope) else { return nil }
                scopes.append(scope)
            }
            self = .permissions(operation, scopes)
        case "read":
            let format = HealthInstant.formatter()
            guard json.count == 5, let type = json["type"] as? String, let kind = HealthKind(rawValue: type),
                  let from = json["startTime"] as? String, let start = HealthInstant(from, format: format),
                  let to = json["endTime"] as? String, let end = HealthInstant(to, format: format),
                  start < end, (end.seconds - start.seconds, end.nanos) <= (31 * 86400, start.nanos),
                  let number = json["maxRecords"] as? NSNumber, CFGetTypeID(number) != CFBooleanGetTypeID(),
                  let limit = number as? Int, (1...64).contains(limit) else { return nil }
            self = .read(HealthRead(kind: kind, start: start, end: end, limit: limit))
        case "write":
            // Go validates the record. This adapter never requests sharing access or saves it.
            guard json.count == 2, let record = json["record"] as? [String: Any],
                  let type = record["type"] as? String, HealthKind(rawValue: type) != nil else { return nil }
            self = .write
        default: return nil
        }
    }
}

// Only main owns the pending operation. A late callback cannot settle a
// replacement request, even if the system authorization sheet stayed open.
final class HealthPending {
    private static var active: HealthPending?
    private let respond: (MobileServiceExtensionResult) -> Void
    var stopQuery: (() -> Void)?

    init?(_ respond: @escaping (MobileServiceExtensionResult) -> Void) {
        precondition(Thread.isMainThread)
        guard Self.active == nil else { return nil }
        self.respond = respond
        Self.active = self
    }

    func finish(_ result: MobileServiceExtensionResult) {
        precondition(Thread.isMainThread)
        guard Self.active === self else { return }
        Self.active = nil
        respond(result)
    }

    static func cancel() {
        precondition(Thread.isMainThread)
        guard let pending = active else { return }
        pending.stopQuery?()
        pending.finish(.cancelled)
    }
}

#if canImport(UIKit)
import UIKit
import HealthKit

private extension HealthKind {
    var sampleType: HKSampleType {
        switch self {
        case .steps: return HKQuantityType(.stepCount)
        case .heartRate: return HKQuantityType(.heartRate)
        case .weight: return HKQuantityType(.bodyMass)
        case .sleep: return HKCategoryType(.sleepAnalysis)
        }
    }

    func value(of sample: HKSample) -> Double? {
        switch self {
        case .steps: return (sample as? HKQuantitySample)?.quantity.doubleValue(for: .count())
        case .heartRate: return (sample as? HKQuantitySample)?.quantity.doubleValue(for: HKUnit.count().unitDivided(by: .minute()))
        case .weight: return (sample as? HKQuantitySample)?.quantity.doubleValue(for: .gramUnit(with: .kilo))
        case .sleep:
            guard let category = sample as? HKCategorySample,
                  let stage = HKCategoryValueSleepAnalysis(rawValue: category.value),
                  HKCategoryValueSleepAnalysis.allAsleepValues.contains(stage) else { return nil }
            return sample.endDate.timeIntervalSince(sample.startDate) / 60
        }
    }
}

private extension HealthRead {
    var predicate: NSPredicate {
        let starts = HKQuery.predicateForSamples(withStart: sampleStarts.lowerBound.date,
                                                end: sampleStarts.upperBound.date, options: .strictStartDate)
        guard let ends = sampleEnds else { return starts }
        // HealthKit's strictEndDate excludes an interval finishing exactly at the cutoff.
        let finishes = NSPredicate(format: "%K <= %@", HKPredicateKeyPathEndDate, ends.upperBound.date as NSDate)
        var filters = [starts, finishes]
        if kind == .sleep {
            filters.append(HKCategoryValueSleepAnalysis.predicateForSamples(equalTo: HKCategoryValueSleepAnalysis.allAsleepValues))
        }
        return NSCompoundPredicate(andPredicateWithSubpredicates: filters)
    }

    func records(_ samples: [HKSample]) -> [[String: Any]] {
        let format = HealthInstant.formatter()
        return samples.prefix(limit).sorted {
            ($0.startDate, $0.endDate, $0.uuid.uuidString) < ($1.startDate, $1.endDate, $1.uuid.uuidString)
        }.compactMap { sample in
            guard sample.sampleType == kind.sampleType, let value = kind.value(of: sample) else { return nil }
            return record(id: sample.uuid, startDate: sample.startDate, endDate: sample.endDate, value: value, format: format)
        }
    }
}

enum GofastrHealth: MobileServiceExtensionFactory {
    static let name = "gofastr.health/v1"
    private static let store = HKHealthStore()

    private static var available: Bool {
        guard HKHealthStore.isHealthDataAvailable(),
              let usage = Bundle.main.object(forInfoDictionaryKey: "NSHealthShareUsageDescription") as? String else { return false }
        return !usage.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    static func capabilities() -> [String: String] {
        [name: available ? "available" : "unavailable"]
    }

    static func cancel() { HealthPending.cancel() }

    /// Direct calls without a context count as not admitted.
    static func perform(payload: String, presenter: UIViewController?, respond: @escaping (MobileServiceExtensionResult) -> Void) {
        perform(payload: payload, presenter: presenter, context: .unadmitted, respond: respond)
    }

    /// Like Android, authorize shows the HealthKit prompt only from an
    /// admitted action. status and read never prompt.
    static func perform(payload: String, presenter: UIViewController?, context: MobileServiceExtensionContext,
                        respond: @escaping (MobileServiceExtensionResult) -> Void) {
        precondition(Thread.isMainThread)
        guard available else { respond(.unsupported(nil)); return }
        guard let request = HealthRequest(payload) else { respond(.failed("Invalid health request.")); return }
        guard let pending = HealthPending(respond) else { respond(.failed("A health request is pending.")); return }
        switch request {
        case .write:
            pending.finish(.unsupported("HealthKit access is read-only."))
        case .permissions(let operation, let scopes):
            let result = encode(["operation": operation, "permissions": scopes.map(\.permission)])
            let types = Set<HKObjectType>(scopes.filter { $0.access == "read" }.map { $0.kind.sampleType })
            guard operation == "authorize", !types.isEmpty else { pending.finish(result); return }
            guard context.canPresent,
                  presenter?.viewIfLoaded?.window?.windowScene?.activationState == .foregroundActive else {
                pending.finish(.cancelled)
                return
            }
            store.requestAuthorization(toShare: nil, read: types) { [weak pending] success, error in
                DispatchQueue.main.async { [weak pending] in
                    pending?.finish(success && error == nil ? result : failure(error))
                }
            }
        case .read(let read):
            let order = [HKSampleSortIdentifierStartDate, HKSampleSortIdentifierEndDate].map {
                NSSortDescriptor(key: $0, ascending: true)
            }
            let query = HKSampleQuery(sampleType: read.kind.sampleType, predicate: read.predicate,
                                      limit: read.limit, sortDescriptors: order) { [weak pending] _, samples, error in
                let result: MobileServiceExtensionResult
                if let samples, error == nil {
                    result = encode(["operation": "read", "records": read.records(samples)])
                } else {
                    result = failure(error)
                }
                DispatchQueue.main.async { [weak pending] in pending?.finish(result) }
            }
            pending.stopQuery = { store.stop(query) }
            store.execute(query)
        }
    }

    private static func encode(_ value: [String: Any]) -> MobileServiceExtensionResult {
        guard let data = try? JSONSerialization.data(withJSONObject: value),
              data.count <= MobileServiceExtensionOperation.maximumResultBytes else { return .failed(nil) }
        return .completed(String(decoding: data, as: UTF8.self))
    }

    private static func failure(_ error: Error?) -> MobileServiceExtensionResult {
        switch (error as? HKError)?.code {
        case .errorUserCanceled: return .cancelled
        case .errorHealthDataUnavailable, .errorHealthDataRestricted: return .unsupported(nil)
        default: return .failed("HealthKit could not complete the request.")
        }
    }
}
#endif
