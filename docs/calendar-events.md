# Calendar events

Send a `device/calendar.Request` as `nativeui.ServiceRequest{Calendar: &request}`
from an explicit Go action with a registered service continuation.

| Operation | Effect | iOS (`--calendar`) | Android |
| --- | --- | --- | --- |
| `status` | Report authorization without prompting | Yes | Unsupported |
| `add` | Save a new event to the default or a specified writable calendar | Yes | Unsupported |
| `read` | Return up to `Limit` events in `[From, To)` | Yes | Unsupported |
| `edit` | Open the system editor prefilled for a new event | Yes | Yes |
| `calendars` | List up to 100 writable event calendars | Yes | Unsupported |
| `update` | Update an existing nonrecurring event and optionally move it | Yes | Unsupported |
| `delete` | Remove an existing nonrecurring event | Yes | Unsupported |

WebView reports the service as unsupported. Check operation support before
offering an action. Availability describes features of the renderer. The
service reports permission and provider outcomes when the action runs.

```go
contract, ok := nativeui.RendererContract(ctx)
canOpenEditor := ok && contract.OperationSupport(nativeui.CapabilityCalendar, string(calendar.Edit)) == nativeui.SupportAvailable
canChooseDestination := ok && contract.OperationSupport(nativeui.CapabilityCalendar, string(calendar.Calendars)) == nativeui.SupportAvailable
canUpdate := ok && contract.OperationSupport(nativeui.CapabilityCalendar, string(calendar.Update)) == nativeui.SupportAvailable
canDelete := ok && contract.OperationSupport(nativeui.CapabilityCalendar, string(calendar.Delete)) == nativeui.SupportAvailable
```

Older renderers may advertise `calendar/v1` without operation details.
Discovery needs no permission prompt.

## System editor

The editor shows the supplied title, dates, all-day flag, location and notes.
The user can select a writable calendar in the editor. On iOS, a request can
also set `CalendarIdentifier` to preselect a destination.

| Go result | Meaning |
| --- | --- |
| `completed` with `calendar.EditorSaved` | EventKitUI reported a save |
| `cancelled` | EventKitUI reported cancellation or no changes |
| `completed` with `calendar.EditorDeleted` | EventKitUI reported a deletion |
| `completed` with `calendar.EditorClosed`, an empty outcome or no calendar payload | The editor closed and the save outcome is unknown |

Editor results carry no event identifier. Android returns the last outcome
because calendar apps can report the same activity result after save and
discard. Closing the iOS editor without a delegate action also leaves the
save outcome unknown. The gallery Device tab, Notes editor and
device-features demo send `edit` requests.

## Writable calendars and existing events

On iOS 17 and later, the system editor can create a new event without granting
the app calendar access when the request leaves the destination open. Direct
`add` to the default calendar needs write-only access. Listing calendars,
specifying a destination, reading, updating and deleting need full access.
iOS 16 uses the legacy calendar permission. Use `status` to check the current
authorization.

Use `Result.Calendars` from `calendars` to offer writable destinations. Pass the
chosen opaque identifier in `Request.CalendarIdentifier` for `add`, `edit`
or `update` after discovering `calendars` support. With no destination,
`add` uses the default and `update` keeps the current calendar.

A `read` result marks events eligible for `update` and `delete` with
`Event.CanModify`. Provider permissions and contents can change. For either
operation pass the selected event's identifier in `Request.Identifier`. An
`update` also takes an `Event` containing the replacement title, dates,
all-day flag, location and notes. Leave `Event.Identifier` and
`Event.CanModify` empty in requests. Other EventKit fields on the stored event
are retained. Read-only and recurring entries cannot be updated or deleted
by these operations. If a provider rejects a change or an identifier has
become stale, the request reports a terminal error. A successful `add` or
`update` returns the saved event's identifier, which can change when an event
moves.

## Event bounds

Titles are required plain text of at most 200 UTF-8 bytes. Locations and notes
can contain up to 200 and 2000 bytes respectively, without control characters.
Dates use RFC 3339 timestamps. End may equal start for timed events. All-day
`edit` and `update` requests need midnight boundaries in their own offsets
with an exclusive end on a later date. iOS applies those wall dates in the
device's time zone. Android passes UTC midnight of each wall date to its
`ACTION_INSERT` handler.

## Acceptance

Executable Go and Swift checks cover the editor outcomes, writable calendar
contract, authorization requirements, all-day dates and negotiated operations.
The generated native iOS host builds and links against the iOS SDK and Go
bindings. iOS editor and provider runtime acceptance, including simulator,
hardware and accessibility, is **NOT RUN**. See the
[UIKit service notes](../render/ios/docs/services.md#calendar-events).

The Android SDK and JDK checks cover the adapter and its RFC 3339 parser. An
earlier epoch-millisecond revision passed an Android API 34 emulator test
with Etar 1.0.57. It showed the prefilled event and saved the expected row.
Emulator acceptance on the current wire, Google Calendar, hardware and
accessibility are **NOT RUN**.
