import Foundation

enum MobileCalendarFailure: Error {
    case invalid, missingEvent, missingCalendar, readOnly, recurring, missingSavedIdentifier
}

struct MobileCalendarEvent: Codable {
    var identifier: String?
    var title: String
    var start: String
    var end: String
    var allDay: Bool
    var location: String?
    var notes: String?
    var canModify: Bool?

    static func date(_ value: String) -> Date? {
        guard value.range(of: #"^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})$"#, options: .regularExpression) != nil,
              !value.hasPrefix("0000-"), !value.hasPrefix("0001-01-01T00:00:00") else { return nil }
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return formatter.date(from: value) ?? ISO8601DateFormatter().date(from: value)
    }

    static func plain(_ value: String, _ maximum: Int) -> Bool {
        value.utf8.count <= maximum && !value.unicodeScalars.contains(where: CharacterSet.controlCharacters.contains)
    }

    func validate(result: Bool = false) throws {
        guard Self.nonblank(title, 200), Self.plain(location ?? "", 200), Self.plain(notes ?? "", 2000),
              let start = Self.date(start), let end = Self.date(end), end >= start,
              result ? Self.validID(identifier ?? "") : (identifier ?? "").isEmpty && canModify != true else { throw MobileCalendarFailure.invalid }
    }

    func allDayDates(in zone: TimeZone) throws -> (Date, Date) {
        // All-day requests carry wall dates in their own offsets. EventKit
        // takes floating dates as midnight in the device's current zone.
        func localDate(_ value: String) throws -> Date {
            guard value.range(of: #"^\d{4}-\d{2}-\d{2}T00:00:00(\.0+)?(Z|[+-]\d{2}:\d{2})$"#, options: .regularExpression) != nil else {
                throw MobileCalendarFailure.invalid
            }
            let parts = value.prefix(10).split(separator: "-").compactMap { Int($0) }
            guard parts.count == 3 else { throw MobileCalendarFailure.invalid }
            var calendar = Calendar(identifier: .gregorian)
            calendar.timeZone = zone
            let components = DateComponents(year: parts[0], month: parts[1], day: parts[2])
            guard let date = calendar.date(from: components),
                  calendar.dateComponents([.year, .month, .day], from: date) == components else { throw MobileCalendarFailure.invalid }
            return date
        }

        let begin = try localDate(start)
        let until = try localDate(end)
        guard until > begin else { throw MobileCalendarFailure.invalid }
        return (begin, until)
    }

    static func nonblank(_ value: String, _ maximum: Int) -> Bool {
        plain(value, maximum) && !value.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    static func validID(_ value: String) -> Bool { nonblank(value, 512) }
}

struct MobileCalendarRequest: Codable {
    var operation: String
    var event: MobileCalendarEvent?
    var from: String?
    var to: String?
    var limit: Int?
    var identifier: String?
    var calendarIdentifier: String?
    var effectiveLimit: Int { (limit ?? 0) == 0 ? 20 : limit ?? 20 }

    static func operations(enabled: Bool) -> [String] {
        enabled ? ["status", "add", "read", "edit", "calendars", "update", "delete"] : []
    }

    enum Access: Equatable { case none, writeOnly, full }

    func access(editorCanSaveWithoutPermission: Bool) -> Access {
        if operation == "status" || operation == "edit" && (calendarIdentifier ?? "").isEmpty && editorCanSaveWithoutPermission { return .none }
        if operation == "add", (calendarIdentifier ?? "").isEmpty { return .writeOnly }
        return .full
    }

    func validate() throws {
        guard operation == "read" || from == nil && to == nil && (limit ?? 0) == 0 else { throw MobileCalendarFailure.invalid }
        if operation == "update" || operation == "delete" {
            guard MobileCalendarEvent.validID(identifier ?? "") else { throw MobileCalendarFailure.invalid }
        } else if !(identifier ?? "").isEmpty { throw MobileCalendarFailure.invalid }

        switch operation {
        case "add", "edit", "update":
            guard let event, (calendarIdentifier ?? "").isEmpty || MobileCalendarEvent.validID(calendarIdentifier ?? "") else {
                throw MobileCalendarFailure.invalid
            }
            try event.validate()
            if event.allDay, operation != "add" { _ = try event.allDayDates(in: TimeZone(secondsFromGMT: 0)!) }
        case "status", "calendars", "delete", "read":
            guard event == nil, (calendarIdentifier ?? "").isEmpty else { throw MobileCalendarFailure.invalid }
            if operation == "read" {
                guard let from, let to, let start = MobileCalendarEvent.date(from), let end = MobileCalendarEvent.date(to),
                      end > start, end.timeIntervalSince(start) <= 366 * 86400,
                      (0...100).contains(limit ?? 0) else { throw MobileCalendarFailure.invalid }
            }
        default: throw MobileCalendarFailure.invalid
        }
    }

    func accept(_ result: MobileCalendarResult) throws {
        try validate()
        guard operation == "status" || result.authorization == nil,
              operation == "add" || operation == "update" || result.identifier == nil,
              operation == "edit" || result.editorOutcome == nil,
              operation == "calendars" || result.calendars == nil,
              operation == "read" || result.events == nil else { throw MobileCalendarFailure.invalid }

        switch operation {
        case "status":
            guard ["full", "writeOnly", "denied", "restricted", "notDetermined"].contains(result.authorization ?? "") else { throw MobileCalendarFailure.invalid }
        case "add", "update":
            guard MobileCalendarEvent.validID(result.identifier ?? "") else { throw MobileCalendarFailure.invalid }
        case "calendars":
            let destinations = result.calendars ?? []
            guard destinations.count <= 100, Set(destinations.map(\.identifier)).count == destinations.count,
                  destinations.allSatisfy({ MobileCalendarEvent.validID($0.identifier) && MobileCalendarEvent.nonblank($0.title, 200) }) else {
                throw MobileCalendarFailure.invalid
            }
        case "read":
            guard (result.events?.count ?? 0) <= effectiveLimit,
                  let from = from.flatMap(MobileCalendarEvent.date), let to = to.flatMap(MobileCalendarEvent.date) else { throw MobileCalendarFailure.invalid }
            for event in result.events ?? [] {
                try event.validate(result: true)
                guard let start = MobileCalendarEvent.date(event.start), let end = MobileCalendarEvent.date(event.end),
                      start < to, end >= from else { throw MobileCalendarFailure.invalid }
            }
        default: break
        }
    }
}

struct MobileCalendarDestination: Codable {
    var identifier: String
    var title: String
}

enum MobileCalendarEditorOutcome: String, Codable {
    case saved, deleted, closed
}

enum MobileCalendarEditorAction {
    case saved, cancelled, deleted, closed

    var status: String { self == .cancelled ? "cancelled" : "completed" }
    var calendar: MobileCalendarResult? {
        switch self {
        case .cancelled: return nil
        case .saved: return MobileCalendarResult(editorOutcome: .saved)
        case .deleted: return MobileCalendarResult(editorOutcome: .deleted)
        case .closed: return MobileCalendarResult(editorOutcome: .closed)
        }
    }
}

struct MobileCalendarResult: Codable {
    var authorization: String?
    var identifier: String?
    var events: [MobileCalendarEvent]?
    var calendars: [MobileCalendarDestination]?
    var editorOutcome: MobileCalendarEditorOutcome?

    var wire: [String: Any] {
        guard let data = try? JSONEncoder().encode(self),
              let value = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return [:] }
        return value
    }
}

#if canImport(UIKit)
import UIKit
import EventKit
import EventKitUI

final class GofastrCalendar: NSObject, EKEventEditViewDelegate {
    private let queue = DispatchQueue(label: "gofastr.native.calendar", qos: .userInitiated)
    private var settlement = MobileServiceSettlement()
    private var completion: ((MobileServiceResult) -> Void)?
    private weak var editor: EKEventEditViewController?
    private var submitted = false

    static var enabled: Bool {
        Bundle.main.object(forInfoDictionaryKey: "GofastrCalendar") as? Bool == true &&
        ["NSCalendarsFullAccessUsageDescription", "NSCalendarsWriteOnlyAccessUsageDescription", "NSCalendarsUsageDescription"].allSatisfy {
            !(Bundle.main.object(forInfoDictionaryKey: $0) as? String ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        }
    }

    func cancel() {
        guard let token = settlement.active, !submitted else { return }
        if editor != nil { editorFinished(.closed, token: token) }
        else { finish(token, MobileServiceResult(status: "cancelled")) }
    }

    private static func authorization() -> String {
        let status = EKEventStore.authorizationStatus(for: .event)
        if #available(iOS 17.0, *) {
            if status == .fullAccess { return "full" }
            if status == .writeOnly { return "writeOnly" }
        }
        switch status {
        case .authorized: return "full"
        case .denied: return "denied"
        case .restricted: return "restricted"
        default: return "notDetermined"
        }
    }

    func perform(_ request: MobileCalendarRequest, presentEditor: @escaping (UIViewController) -> Bool,
                 completion: @escaping (MobileServiceResult) -> Void) {
        precondition(Thread.isMainThread)
        guard Self.enabled else { completion(MobileServiceResult(status: "unsupported")); return }
        do { try request.validate() }
        catch { completion(Self.failure(error)); return }
        guard let token = settlement.begin() else { completion(MobileServiceResult(status: "failed")); return }
        self.completion = completion

        let authorization = Self.authorization()
        if request.operation == "status" {
            finish(token, MobileServiceResult(status: "completed", calendar: MobileCalendarResult(authorization: authorization)))
            return
        }

        guard UIApplication.shared.applicationState != .background else {
            finish(token, MobileServiceResult(status: "cancelled"))
            return
        }
        let store = EKEventStore()
        let editorCanSaveWithoutPermission: Bool
        if #available(iOS 17.0, *) { editorCanSaveWithoutPermission = true }
        else { editorCanSaveWithoutPermission = false }
        let access = request.access(editorCanSaveWithoutPermission: editorCanSaveWithoutPermission)
        if access == .none || authorization == "full" || access == .writeOnly && authorization == "writeOnly" {
            authorized(request, token: token, store: store, presentEditor: presentEditor)
            return
        }
        if authorization == "denied" || authorization == "restricted" {
            finish(token, MobileServiceResult(status: "denied", message: "Calendar access was denied."))
            return
        }
        let granted: (Bool, Error?) -> Void = { [weak self] allowed, error in
            DispatchQueue.main.async {
                guard let self, self.settlement.active == token else { return }
                if let error { self.finish(token, Self.failure(error)); return }
                guard allowed else {
                    self.finish(token, MobileServiceResult(status: "denied", message: "Calendar access was denied."))
                    return
                }
                self.authorized(request, token: token, store: store, presentEditor: presentEditor)
            }
        }
        if #available(iOS 17.0, *) {
            if access == .writeOnly { store.requestWriteOnlyAccessToEvents(completion: granted) }
            else { store.requestFullAccessToEvents(completion: granted) }
        } else { store.requestAccess(to: .event, completion: granted) }
    }

    private func authorized(_ request: MobileCalendarRequest, token: UUID, store: EKEventStore,
                            presentEditor: (UIViewController) -> Bool) {
        guard UIApplication.shared.applicationState != .background else {
            finish(token, MobileServiceResult(status: "cancelled"))
            return
        }
        if request.operation == "edit" {
            do {
                let event = EKEvent(eventStore: store)
                if let identifier = request.calendarIdentifier, !identifier.isEmpty { event.calendar = try Self.destination(identifier, in: store) }
                try Self.prefill(event, from: request, floatingAllDay: true)
                let editor = EKEventEditViewController()
                editor.eventStore = store
                editor.event = event
                editor.editViewDelegate = self
                self.editor = editor
                if !presentEditor(editor) {
                    finish(token, MobileServiceResult(status: "failed", message: "The calendar editor has no available foreground presenter."))
                }
            } catch { finish(token, Self.failure(error)) }
            return
        }

        // Once submitted, a provider write may commit even if the host leaves.
        submitted = true
        queue.async { [weak self] in
            let result: MobileServiceResult
            do {
                let calendar = try Self.execute(request, store: store)
                try request.accept(calendar)
                result = MobileServiceResult(status: "completed", calendar: calendar)
            } catch { result = Self.failure(error) }
            DispatchQueue.main.async { self?.finish(token, result) }
        }
    }

    func eventEditViewController(_ controller: EKEventEditViewController, didCompleteWith action: EKEventEditViewAction) {
        guard editor === controller, let token = settlement.active else { return }
        switch action {
        case .saved: editorFinished(.saved, token: token)
        case .canceled: editorFinished(.cancelled, token: token)
        case .deleted: editorFinished(.deleted, token: token)
        @unknown default: editorFinished(.closed, token: token)
        }
    }

    private func editorFinished(_ action: MobileCalendarEditorAction, token: UUID) {
        finish(token, MobileServiceResult(status: action.status, calendar: action.calendar))
    }

    private static func prefill(_ event: EKEvent, from request: MobileCalendarRequest, floatingAllDay: Bool) throws {
        guard let input = request.event else { throw MobileCalendarFailure.invalid }
        event.title = input.title
        event.isAllDay = input.allDay
        if input.allDay && floatingAllDay {
            let (start, end) = try input.allDayDates(in: .current)
            event.timeZone = nil
            event.startDate = start
            event.endDate = end
        } else {
            event.startDate = MobileCalendarEvent.date(input.start)
            event.endDate = MobileCalendarEvent.date(input.end)
        }
        event.location = input.location
        event.notes = input.notes
    }

    private static func destination(_ identifier: String?, in store: EKEventStore) throws -> EKCalendar {
        let target: EKCalendar?
        if let identifier, !identifier.isEmpty { target = store.calendar(withIdentifier: identifier) }
        else { target = store.defaultCalendarForNewEvents }
        guard let target, target.allowedEntityTypes.contains(.event) else { throw MobileCalendarFailure.missingCalendar }
        guard target.allowsContentModifications else { throw MobileCalendarFailure.readOnly }
        return target
    }

    private static func recurring(_ event: EKEvent) -> Bool {
        event.hasRecurrenceRules || event.isDetached
    }

    private static func execute(_ request: MobileCalendarRequest, store: EKEventStore) throws -> MobileCalendarResult {
        switch request.operation {
        case "calendars":
            let writable = store.calendars(for: .event).lazy.filter(\.allowsContentModifications)
            let calendars = writable.compactMap { calendar -> MobileCalendarDestination? in
                guard MobileCalendarEvent.validID(calendar.calendarIdentifier), MobileCalendarEvent.nonblank(calendar.title, 200) else { return nil }
                return MobileCalendarDestination(identifier: calendar.calendarIdentifier, title: calendar.title)
            }.prefix(100)
            return MobileCalendarResult(calendars: Array(calendars))
        case "add":
            let event = EKEvent(eventStore: store)
            event.calendar = try destination(request.calendarIdentifier, in: store)
            try prefill(event, from: request, floatingAllDay: false)
            return try save(event, store: store)
        case "update", "delete":
            guard let identifier = request.identifier, let event = store.event(withIdentifier: identifier) else {
                throw MobileCalendarFailure.missingEvent
            }
            guard !recurring(event) else { throw MobileCalendarFailure.recurring }
            guard event.calendar?.allowsContentModifications == true else { throw MobileCalendarFailure.readOnly }
            if request.operation == "delete" {
                try store.remove(event, span: .thisEvent, commit: true)
                return MobileCalendarResult()
            }
            if let identifier = request.calendarIdentifier, !identifier.isEmpty {
                event.calendar = try destination(identifier, in: store)
            }
            try prefill(event, from: request, floatingAllDay: true)
            return try save(event, store: store)
        case "read": return try read(request, store: store)
        default: throw MobileCalendarFailure.invalid
        }
    }

    private static func save(_ event: EKEvent, store: EKEventStore) throws -> MobileCalendarResult {
        try store.save(event, span: .thisEvent, commit: true)
        guard let identifier = event.eventIdentifier, MobileCalendarEvent.validID(identifier) else {
            throw MobileCalendarFailure.missingSavedIdentifier
        }
        return MobileCalendarResult(identifier: identifier)
    }

    private static func read(_ request: MobileCalendarRequest, store: EKEventStore) throws -> MobileCalendarResult {
        guard let from = request.from.flatMap(MobileCalendarEvent.date), let to = request.to.flatMap(MobileCalendarEvent.date) else { throw MobileCalendarFailure.invalid }
        let predicate = store.predicateForEvents(withStart: from, end: to, calendars: nil)
        let formatter = ISO8601DateFormatter()
        formatter.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let allDayFormatter = ISO8601DateFormatter()
        allDayFormatter.timeZone = .current
        var events: [MobileCalendarEvent] = []
        store.enumerateEvents(matching: predicate) { event, stop in
            guard let identifier = event.eventIdentifier, let start = event.startDate, let end = event.endDate else { return }
            let dates = event.isAllDay ? allDayFormatter : formatter
            let value = MobileCalendarEvent(identifier: identifier, title: event.title ?? "", start: dates.string(from: start),
                                            end: dates.string(from: end), allDay: event.isAllDay, location: event.location,
                                            notes: event.notes, canModify: event.calendar?.allowsContentModifications == true && !recurring(event))
            guard (try? value.validate(result: true)) != nil, let wireStart = MobileCalendarEvent.date(value.start),
                  let wireEnd = MobileCalendarEvent.date(value.end), wireStart < to, wireEnd >= from else { return }
            events.append(value)
            if events.count >= request.effectiveLimit { stop.pointee = true }
        }
        return MobileCalendarResult(events: events)
    }

    private static func failure(_ error: Error) -> MobileServiceResult {
        switch error {
        case MobileCalendarFailure.invalid:
            return MobileServiceResult(status: "failed", message: "The calendar request or result was invalid.")
        case MobileCalendarFailure.missingEvent:
            return MobileServiceResult(status: "failed", message: "The calendar event is no longer available.")
        case MobileCalendarFailure.missingCalendar:
            return MobileServiceResult(status: "failed", message: "The destination calendar is no longer available.")
        case MobileCalendarFailure.readOnly:
            return MobileServiceResult(status: "failed", message: "The calendar is read-only.")
        case MobileCalendarFailure.recurring:
            return MobileServiceResult(status: "unsupported", message: "This operation requires a nonrecurring event.")
        case MobileCalendarFailure.missingSavedIdentifier:
            return MobileServiceResult(status: "failed", message: "The calendar reported a save but returned no usable event identifier.")
        case let error as EKError where error.code == .eventStoreNotAuthorized:
            return MobileServiceResult(status: "denied", message: "Calendar access was denied.")
        case let error as EKError where error.code == .eventNotMutable || error.code == .calendarReadOnly:
            return MobileServiceResult(status: "failed", message: "The calendar provider rejected the change to a read-only item.")
        default:
            return MobileServiceResult(status: "failed", message: "The calendar provider could not complete the operation.")
        }
    }

    private func finish(_ token: UUID, _ result: MobileServiceResult) {
        guard settlement.finish(token) else { return }
        editor?.editViewDelegate = nil
        editor = nil
        submitted = false
        let callback = completion
        completion = nil
        callback?(result)
    }
}
#endif
