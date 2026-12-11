# Calendar events

Send a `device/calendar.Request` as `nativeui.ServiceRequest{Calendar: &request}`
from an explicit Go action with a registered service continuation.

| Operation | Effect | iOS (`--calendar`) | Android native |
| --- | --- | --- | --- |
| `status` | Report authorization without prompting | Yes | With `--calendar` |
| `add` | Save a new event to a writable calendar | Yes | With `--calendar` |
| `read` | Return up to `Limit` events overlapping `[From, To)` | Yes | With `--calendar` |
| `edit` | Open the system editor prefilled for a new event | Yes | Yes |
| `calendars` | List up to 100 writable event calendars | Yes | With `--calendar` |
| `update` | Update an existing nonrecurring event | Yes, including moves | With `--calendar`, in the current calendar |
| `delete` | Remove an existing nonrecurring event | Yes | With `--calendar` |

Trusted iOS WKWebView builds with `--calendar --calendar-usage` advertise the
same seven operations through `gofastrServices`. Plain browsers and Android
WebView report the service as unsupported. Check operation support before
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

## Android provider access

Build with `--renderer native --calendar` to declare Android's
`READ_CALENDAR` and `WRITE_CALENDAR` permissions and advertise the provider
operations. The stock Android inspection profile describes the default build
and advertises `edit`. The installed app's Hello reports the operations it
was built with. Calendar apps, accounts, work profiles and device policy
determine which provider rows the app can use. See the
[Android Calendar Provider guide](https://developer.android.com/identity/providers/calendar-provider).

`status` checks Android's grants without opening a dialog or querying the
provider. It reports `full` when both permissions are granted, `restricted`
when device policy blocks either missing grant, and `writeOnly` when only
write is granted and policy allows read access. Otherwise, a known denial or
prior decision for a missing grant yields `denied`, and an unknown decision
yields `notDetermined`. The wire has no `readOnly` state, so when Android
grants only read, the status describes the missing write grant. A read can
still succeed in that state.

Send `read` or `calendars` from an explicit user action to request read
access if needed. `add`, `update` and `delete` request any missing read or
write grants so they can check the calendar before writing. Android may
require users to restore a grant in system settings. A refused grant or
provider security rejection returns `denied`. An interrupted permission
request returns `cancelled`.
A missing provider returns `unsupported`, and a provider with no matching
rows returns an empty read or calendar list.

`read` queries occurrences, including recurring events, from visible
calendars that grant access to event details. The window is at most 366 days.
It returns up to 20 events by default or up to 100 at the requested limit,
ordered by start time. A zero-duration event at
`From` is included. A positive-duration event ending at `From` is outside
the window. Recurring occurrences can share an event identifier. The
adapter examines up to 1,000 rows per read or calendar list and skips rows
whose text or dates exceed the wire bounds.

Use `Result.Calendars` to offer provider calendars with contributor access
or higher. Pass the chosen opaque identifier in `Request.CalendarIdentifier`
for `add`. With no destination, Android uses the sole writable calendar
or a unique writable primary calendar. If the choice is ambiguous, ask the
user to pick a destination. Missing or read-only destinations fail without
selecting a replacement. An `add` returns an opaque event identifier only
after the provider returns a new event row URI. This confirms a provider
insert. Account sync is provider-dependent. A failed call can leave the
save outcome unknown if the provider lost its reply, so inspect the calendar
before retrying. Treat identifiers as local to the provider and device.

Read results set `Event.CanModify` for active, standalone events on writable
calendars when the calendar owner is the organizer or guests can edit the event.
For `update` and `delete`, pass the opaque event identifier in
`Request.Identifier`. An update replaces the title, dates, all-day flag,
location and notes. Omit `CalendarIdentifier` or pass the event's current
writable calendar. Recurring events and exceptions are ineligible. Android
updates in place because changing the calendar ID can disrupt account sync.
See the [Android Events API](https://developer.android.com/reference/android/provider/CalendarContract.Events).

The adapter rechecks event eligibility before each write. A successful update
returns the same identifier. A successful delete returns an empty calendar
result. Both require the provider to confirm one affected row. If a write
fails, inspect the calendar before retrying.

## iOS writable calendars and existing events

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
device's time zone. Android requires the same bounds for all-day `add`,
uses UTC midnight of each wall date for provider writes and the editor, and
returns UTC midnight for all-day occurrences. Timed Android events use
millisecond precision. Direct timed inserts and conversions from all-day to timed use
the device's time zone. Updates to timed events keep their existing time
zones when the event stays timed.

## Acceptance

Executable Go and Swift checks cover the editor outcomes, writable calendar
contract, authorization requirements, all-day dates and negotiated operations.
The generated native iOS host builds and links against the iOS SDK and Go
bindings. iOS editor and provider runtime acceptance, including simulator,
hardware and accessibility, is **NOT RUN**. See the
[UIKit service notes](../render/ios/docs/services.md#calendar-events).

The generated Android host compiles against the Android SDK and Go bindings.
An executable JDK fixture runs the adapter against a controlled provider and
permission controller. It covers scoped prompting, denial and interruption,
missing providers, bounded reads, calendar selection, all-day dates, event
eligibility and confirmation of provider writes. It also exercises concurrent
eligibility changes and activity disposal during a pending write. An earlier
epoch-millisecond editor revision passed on an Android API 34 emulator with
Etar 1.0.57. It showed the prefilled event and saved the expected row. The
Android 14 emulator exited before boot on two attempts. Current-wire editor
and provider runtime acceptance, Google Calendar, hardware and accessibility
are **NOT RUN**.
