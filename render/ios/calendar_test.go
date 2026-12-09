package ios

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/calendar"
)

func TestCalendarSwiftContract(t *testing.T) {
	requireSwift(t)
	directory := t.TempDir()
	source := swiftSources(t, directory, Sources, "GofastrCalendar.swift")
	now := time.Date(2026, 1, 1, 12, 0, 0, 123456789, time.UTC)
	lunch := &calendar.Event{Title: "Lunch", Start: now, End: now.Add(time.Hour), Location: "Office", Notes: "Bring lunch"}
	day := time.Date(2026, 3, 8, 0, 0, 0, 0, time.FixedZone("UTC+14", 14*3600))
	requests := []calendar.Request{
		{Operation: calendar.Status},
		{Operation: calendar.Add, Event: lunch},
		{Operation: calendar.Read, From: now, To: now.Add(time.Hour)},
		{Operation: calendar.Edit, Event: lunch},
		{Operation: calendar.Calendars},
		{Operation: calendar.Update, Identifier: "event-1", CalendarIdentifier: "work", Event: lunch},
		{Operation: calendar.Delete, Identifier: "event-1"},
		{Operation: calendar.Edit, CalendarIdentifier: "work", Event: &calendar.Event{Title: "Away", AllDay: true, Start: day, End: day.AddDate(0, 0, 1)}},
	}
	data, err := json.Marshal(requests)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(directory, "wire.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	compileRunChecks(t, directory, "calendar", calendarChecks, "calendar compile", "calendar contract", source, []string{path})
}

func TestCalendarSourceContract(t *testing.T) {
	calendar := readSource(t, Sources, "GofastrCalendar.swift")
	requireTokens(t, calendar, "missing calendar write guards",
		"guard !recurring(event) else { throw MobileCalendarFailure.recurring }",
		"guard event.calendar?.allowsContentModifications == true else { throw MobileCalendarFailure.readOnly }",
		"guard target.allowsContentModifications else { throw MobileCalendarFailure.readOnly }")
	requireTokens(t, calendar, "missing calendar permission or callback guards",
		`if operation == "status" || operation == "edit" && (calendarIdentifier ?? "").isEmpty && editorCanSaveWithoutPermission { return .none }`,
		"if #available(iOS 17.0, *) { editorCanSaveWithoutPermission = true }",
		"else { editorCanSaveWithoutPermission = false }",
		"let access = request.access(editorCanSaveWithoutPermission: editorCanSaveWithoutPermission)",
		"if access == .writeOnly { store.requestWriteOnlyAccessToEvents(completion: granted) }",
		"guard let self, self.settlement.active == token else { return }",
		"guard editor === controller, let token = settlement.active else { return }",
		"guard settlement.finish(token) else { return }")
	native := readSource(t, Sources, "GofastrNative.swift")
	requireTokens(t, native, "calendar capability discovery must advertise the request's supported operations",
		`operations["calendar/v1"] = MobileCalendarRequest.operations(enabled: true)`)
}

const calendarChecks = `
import Foundation
@main struct Checks {
 static func main() throws {
  let requests = try JSONDecoder().decode([MobileCalendarRequest].self, from: Data(contentsOf: URL(fileURLWithPath: CommandLine.arguments[1])))
  for request in requests { try request.validate() }
  precondition(requests[2].effectiveLimit == 20)
  precondition(MobileCalendarResult(authorization: "full").wire["authorization"] as? String == "full")
  precondition(MobileCalendarResult(events: []).wire["events"] != nil)
  try requests[0].accept(MobileCalendarResult(authorization: "full"))
  try requests[1].accept(MobileCalendarResult(identifier: "event-1"))
  try requests[2].accept(MobileCalendarResult(events: []))
  try requests[3].accept(MobileCalendarResult())
  precondition(requests[3].event?.title == "Lunch" && requests[3].event?.location == "Office" && requests[3].event?.notes == "Bring lunch")
  precondition(requests[1].access(editorCanSaveWithoutPermission: true) == .writeOnly)
  precondition(requests[3].access(editorCanSaveWithoutPermission: true) == .none)
  precondition(requests[3].access(editorCanSaveWithoutPermission: false) == .full)
  precondition(requests[7].access(editorCanSaveWithoutPermission: true) == .full)
  for request in requests[4...6] { precondition(request.access(editorCanSaveWithoutPermission: true) == .full) }
  precondition(MobileCalendarRequest.operations(enabled: false).isEmpty)
  precondition(Set(MobileCalendarRequest.operations(enabled: true)) == Set(requests.map(\.operation)))

  let saved = MobileCalendarEditorAction.saved
  precondition(saved.status == "completed" && saved.calendar?.wire["editorOutcome"] as? String == "saved")
  precondition(saved.calendar?.wire["identifier"] == nil)
  try requests[3].accept(saved.calendar!)
  let cancelled = MobileCalendarEditorAction.cancelled
  precondition(cancelled.status == "cancelled" && cancelled.calendar == nil)
  let closed = MobileCalendarEditorAction.closed
  precondition(closed.status == "completed" && closed.calendar?.wire["editorOutcome"] as? String == "closed")
  let deleted = MobileCalendarEditorAction.deleted
  precondition(deleted.status == "completed" && deleted.calendar?.wire["editorOutcome"] as? String == "deleted")

  let work = MobileCalendarDestination(identifier: "work", title: "Work")
  try requests[4].accept(MobileCalendarResult(calendars: [work]))
  try requests[5].accept(MobileCalendarResult(identifier: "moved-event"))
  try requests[6].accept(MobileCalendarResult())
  do { try requests[4].accept(MobileCalendarResult(calendars: [work, work])); fatalError("Accepted duplicate destinations") } catch {}
  do { try requests[5].accept(MobileCalendarResult(editorOutcome: .saved)); fatalError("Accepted editor outcome for a direct update") } catch {}
  do { try requests[6].accept(MobileCalendarResult(identifier: "event-1")); fatalError("Accepted an identifier on delete") } catch {}

  let (start, end) = try requests[7].event!.allDayDates(in: TimeZone(identifier: "America/New_York")!)
  precondition(start == MobileCalendarEvent.date("2026-03-08T00:00:00-05:00"))
  precondition(end == MobileCalendarEvent.date("2026-03-09T00:00:00-04:00"))
  var nonMidnight = requests[7]
  nonMidnight.event?.start = "2026-03-08T01:00:00+14:00"
  do { try nonMidnight.validate(); fatalError("Accepted non-midnight all-day date") } catch {}
  do { try requests[3].accept(MobileCalendarResult(identifier: "event-1")); fatalError("Accepted editor identifier") } catch {}
  do { try requests[0].accept(MobileCalendarResult()); fatalError("Accepted missing authorization") } catch {}
  do { try requests[1].accept(MobileCalendarResult(identifier: "event-1", events: [])); fatalError("Accepted unrelated events") } catch {}
  for wire in [
   #"{"operation":"add"}"#,
   #"{"operation":"edit"}"#,
   #"{"operation":"read","from":"2026-01-01T00:00:00Z","to":"2026-01-01T00:00:00Z"}"#,
   #"{"operation":"status","limit":1}"#,
   #"{"operation":"unknown"}"#
  ] {
   let request = try JSONDecoder().decode(MobileCalendarRequest.self, from: Data(wire.utf8))
   do { try request.validate(); fatalError("Accepted invalid request") } catch {}
  }
  var bad = requests[1]
  bad.event?.title = String(repeating: "x", count: 201)
  do { try bad.validate(); fatalError("Accepted oversized title") } catch {}
 }
}
`
