# UIKit device services and live collections

## Snapshots and speech

UIKit advertises [network status](../../../docs/network-status.md) and
[device and battery reads](../../../docs/deviceinfo.md) without prompting.
[Speech](../../../docs/speech.md) uses separate capabilities for synthesis and
dictation. The speech sheet holds the foreground slot until capture or playback
stops and UIKit dismisses it. A permission sheet can temporarily make the scene
inactive. Wait for it to become active before continuing authorization or
starting audio. Cancel on backgrounding and ignore retired provider callbacks.

## Barcode scanner

`GofastrScanner.swift` implements the typed `scanner/v1` sheet using
AVFoundation metadata capture. It stops capture before returning the first
accepted value, cancellation, background or interruption outcome. Permission
is requested only on sheet appearance. Camera hardware and nonblank camera
purpose text gate capability discovery. Simulator-only QR generation and
Vision decoding, bounds, and the standalone XCUITest command are documented in
[scanner](../../../docs/scanner.md). Hardware camera acceptance: **NOT RUN**.

## Calendar events

The opt-in native build flag `--calendar` enables `calendar/v1`.
`--calendar-usage` overrides the default purpose text used for
`NSCalendarsFullAccessUsageDescription`,
`NSCalendarsWriteOnlyAccessUsageDescription`, and legacy
`NSCalendarsUsageDescription`. Disabled builds advertise unavailable.
Android advertises available but implements only `edit`.

`device/calendar.Request` supports status (no prompt), add, and read. The
Android-only `edit` operation (system editor) validates here and returns
unsupported; see [calendar events](../../../docs/calendar-events.md).
On iOS 17+, add requests write-only access and read requests full access;
older systems use legacy event access. Denied access returns a denied outcome.
Adds save once to the default calendar for new events. EventKit work runs on
a private serial queue. Cancellation before execution prevents a save; once
execution starts the observed save outcome is returned, never replayed.

Titles are required plain text, at most 200 UTF-8 bytes; locations are at most
200 bytes and notes at most 2000 bytes without control characters. Dates use
RFC3339 timestamps; end may equal start. Reads require an increasing range of
at most 366 days and return at most 100 events (default 20). Invalid or oversized
external records are omitted. Results carry event identifiers, never OS paths.
Trace records contain capability/status metadata, not event content.

Foundation executable wire checks and UIKit compilation cover the adapter.
The opt-in `scripts/ios_calendar_smoke.py` XCUITest installs the device-features
example, grants calendar access with simctl, adds a sample event, verifies full
authorization, and reads the event title/start back on screen. This passed on
an iPhone 17 simulator with iOS 26.5. The read-result screenshot showed
`GoFastr sample event` followed by its RFC3339 start timestamp.
Permission-prompt, hardware, lifecycle, and accessibility acceptance: NOT RUN.

## Push notifications (iOS)

Build a native app with `--push` to opt into `push/v1`. Without the
Info.plist opt-in the capability is unavailable. Simulator entitlements include
`aps-environment=development`; device signing requires an explicit App ID and a
profile granting APNs, and preserves that profile's development/production value.
The simulator embeds APNs entitlements in the executable's
`__TEXT,__entitlements` section rather than its macOS code signature.

`device/push.Request` supports `register`, `unregister`, and `status` on iOS.
The Android-only inbox operations `next` and `acknowledge` complete as
unsupported, because iOS opens a tapped notification's route directly.
Register asks for alert, sound and badge permission, then registers with APNs.
It settles once on the app-delegate token/failure callback or a 45-second timeout;
denial returns denied without a token. Status never prompts or registers.
Unregister stops remote registration and clears the in-memory token. It does
not revoke notification permission. Generated native delegates forward callbacks
to `GofastrPush.didRegister(deviceToken:)` and `didFailToRegister(error:)`;
custom hosts must forward those callbacks and call `GofastrPush.prepare()`
at launch before creating the window.

Completed state includes permission, OS registration, `provider: "apns"`, and
an optional lowercase hex token (1–256 bytes). A registered app may have no observed token after a
process restart; explicitly register to obtain the current token. Never treat
tokens as identity, log them, or assume they are permanent. Send updated tokens
to an authenticated application server. Environment is optional, read from the
embedded provisioning profile's APNs entitlement when readable; simulators may
omit it.

A default remote-notification tap with a validated local route in the top-level
`gofastr.route` key uses the same pending/cold-tap navigation as local reminders.
Foreground pushes with routes show banner and sound without navigating.
Missing/invalid routes and non-default actions forward to the previous delegate.
Routes remain subject to normal Go routing and authorization.
Pending taps retry after the renderer resumes, once navigation is active again;
this applies to both remote pushes and local reminders.

For the Notes example, open Settings → Push notifications. Register for push
and Push status display permission/token results in rows with accessibility IDs
`native.row.push-permission`, `native.row.push-token`, and
`native.row.push-environment`. A separate `native.row.push-result` row shows
the operation status and any failure message, without treating it as permission.
The permission row labels `registered` as the OS remote-registration flag, and
the token row says when no token was received in this process, so a timed-out
Register followed by Status does not read as a successful registration.
Action IDs are `native.action.push-register`
and `native.action.push-status`. Build with:

```sh
GOWORK=off go run ./cmd/gofastr-native build --platform ios-sim --renderer native --pkg ./examples/notes/notesnative --push --out dist/mobile/ios-push
```

Save this APNs payload as `payload.json`:

```json
{
  "aps": {"alert": {"title": "Notes", "body": "Open push settings"}, "sound": "default"},
  "gofastr.route": "/settings/push"
}
```

Install and launch the built app on a booted simulator, background it, then send:

```sh
xcrun simctl push <udid> <bundle-id> payload.json
```

Tap the notification to open push settings. This exercises simulated payload
delivery, not APNs token issuance or provider authentication.
Real APNs delivery on hardware: **NOT RUN**.

Simulator verification on iOS 26.5: Notes installed and launched; permission
authorization and no-prompt status displayed authorized/registered state with
no observed token. A simulated remote payload displayed a banner. A foreground
payload displayed a banner without navigating. A warm default tap from the
background opened push settings in the same process after renderer resume.
On an iOS 27.0 simulator, a cold-launch default tap opened the routed note.
Token issuance and hardware delivery remain **NOT RUN**.

## Device service overview

Implementation notes, November 5, 2026. These are library/protocol verification
notes, not real microphone, notification, or share-provider acceptance results.
The frozen cross-worker contract is `../../../docs/mobile-services-plan.md`.
Android native remains deferred. All imports are Apple system frameworks.

## Reusable public runner

### In-app browser

`device/browser.Request` is carried by `ServiceRequest.Browser` and negotiated
as `browser/v1`. UIKit advertises it as available; Android and WebView report
unavailable. URLs must be absolute HTTP/HTTPS, at most 2048 UTF-8 bytes, with a
host, no credentials, whitespace or control characters. `ReaderMode` requests
Reader when available. `DismissLabel` is `done` (the default), `close` or `cancel`.

The runner presents `SFSafariViewController` on main with accessibility identifier
`gofastr.browser`. Dismissing it completes the service without device content;
an initial page-load failure leaves the browser open and does not settle it.
Host cancellation remains cancellation. Settlement is one-shot, after dismissal.
Starter's About screen exposes **Open docs** and shows the returned status.

`TestBrowserUI` uses XCTest UI automation against an installed native Starter
app, with `GOFASTR_BROWSER_UI_DEVICE` selecting a simulator. It opens About,
taps Open docs, checks the Safari controller, taps Done, and checks the
Go continuation's Browser completed screen. Three consecutive runs passed on
iOS 26.5. Safari chrome requires a hittable-control wait and a center-coordinate
tap; an ordinary element tap did not dismiss it in the simulator UI test.
Set `GOFASTR_BROWSER_UI_RESULTS` to retain an XCTest result bundle including
Safari-open and completed-screen screenshots. The default Go test run skips
this opt-in simulator test.
Physical-device and VoiceOver acceptance: NOT RUN.

### External web URLs

The native UIKit runner exposes `ServiceRequest.OpenURL` as `open-url/v1`.
It settles from the `UIApplication.open` callback on main. A true callback
reports `completed` and a false callback reports `failed`. See
[iOS web links](../../../docs/ios-web-links.md) for typed requests, associated
domains, and device acceptance.

`GofastrServiceRunner` is ordinary Swift source, embedded unchanged by
`sources.go`, with no gomobile binding imports or application-specific code:

```swift
public init(presenter: UIViewController, openRoute: @escaping (String) -> Bool)
public static func capabilities() -> [String: String]
public func perform(requestJSON: String, completion: @escaping (String) -> Void)
public func cancel()
```

Pass the admitted `nativeui.ServiceRequest` JSON, not a transport command or the
application's declared continuation ID. Completion is `ServiceResult` JSON.
Calls are main-thread operations; off-main perform/cancel calls are marshalled
to main, and completions return on main after owned UI dismissal and temporary
share-file cleanup. Static capabilities are availability facts, never permission
grants. A nonempty `NSMicrophoneUsageDescription` is required for `audio/v1`.
Retain the runner until completion and cancel it when its host is retired.

The runner bounds JSON to 4 MiB of UTF-8 and serializes decoding, share-file
I/O, recorded-file reads, and encoding work off-main. Each invocation settles
once; cancelled preparation and late permission/provider callbacks cannot invoke
the continuation again. Concurrent perform calls fail instead of replacing an
active task. Only completed audio includes `file` and `durationMillis`.
Outcome messages are bounded to 512 UTF-8 bytes with control characters removed.

## Native transport ownership

The host negotiates notifications/sharing/clipboard/audio availability alongside
legacy `share/v1` and `live/v1`. `MobileForegroundCoordinator` reserves the same
slot for presentations, files/photos, and services, and retains input/VoiceOver
focus between chained foreground tasks. The native renderer consumes the opaque
`serviceId` issued by `complete`, performs the OS operation once, submits a fresh
`requestId` with `service-result`, and observes it through `complete`. Never use
`ServiceRequest.id` as the transport identity. Never repeat a service-result
write or OS operation to recover an uncertain result. Existing read-only
completion recovery remains the only retry path. Per-screen observed service
IDs prevent duplicate OS execution.

Editor controls are not reconstructed on service return. Current values and
revision accompany settlement; dirty buffers, marked text, caret and disabled
field values retain the existing renderer policy. Device work is not a reason
to clear editor dirty state or commit a cancelled attachment.

## Reminders and notification taps

Schedule parses exact Gregorian `YYYY-MM-DD` / `HH:MM` in `TimeZone.current`.
Round-tripping the calendar components rejects invalid dates and nonexistent
DST wall times. A time must be strictly future both before permission and after
the permission sheet returns. Repeated fall-back times use Calendar's selected
occurrence. Requests are one-shot `UNCalendarNotificationTrigger`s; permission
is requested only by schedule. Status and cancellation do not prompt. Status
returns permission plus `scheduled`/`not scheduled`; cancellation removes the
identifier's pending and delivered notifications. Identifiers use a private
`gofastr.notification.` prefix in this app's notification-center namespace.
If cancellation arrives while UN is adding a request, settlement waits for that
callback and removes the accepted request before reporting cancellation; a late
add cannot silently leave a reminder scheduled after a cancelled result.

The process-wide `MobileNotificationRouter` owns the UN delegate, forwards
unrelated notifications to the prior delegate, and routes only default taps
with a validated local `gofastr.route`. Foreground delivery shows a banner and
sound, never navigation. Warm and cold taps use the same `openRoute` callback;
when the callback returns false, the most recent tap is retained and retried
after activation, renderer appearance, or foreground settlement. Nothing is
opened merely because a reminder fires. Native renderer construction installs
the delegate and its existing `openURL(_:)` path handles queued startup routes
and dirty-editor navigation policy.

## Sharing and clipboard

Sharing accepts at most four files, each at most 1 MiB, combined decoded bytes
at most 1 MiB, and text at most 64 KiB. It rejects malformed base64 and unsafe
filenames. Share files live in an operation-private 0700 temporary directory
with 0600 files; case-insensitive duplicate names are uniquified. Completion,
failure, explicit cancellation, and late cancelled preparation all clean up
temporary files. `UIActivityViewController` completion distinguishes completed,
cancelled, and failed; presenting a sheet is not evidence of sharing. iPad
popover anchoring uses the presenter. Clipboard is write-only and is executed
only for an explicitly admitted clipboard request, including intentional clear.

## Recording and saved playback

The recording sheet has explicit Record, Pause/Resume, Stop, Play/Pause preview,
Use recording, and Cancel controls. Permission is requested on Record, not on
capability discovery. Recording is mono AAC in M4A (16 kHz / 32 kbps), capped by
the requested maximum (default 60 seconds / 1 MiB). Recorder duration and 100 ms
file-size monitoring bound acquisition; an oversized final file fails rather
than truncating or committing it. Final FileHandle reads are capped at max+1,
container signatures and duration are checked, and AVAudioPlayer must decode a
finite duration before Use recording is enabled. Only that explicit button
returns audio bytes. Pause does not commit or start another service.

Cancellation, audio interruption, and background departure stop recording and
preview, release the session, invalidate callbacks, and remove temporary files.
No background recording or speech recognition is configured. Files never pass
an OS path into Go. Request/attachment signature checks understand AAC/M4A,
PCM/float WAV, Ogg/Opus and WebM/Opus; decoding support is device-dependent, and
unsupported playback fails honestly instead of treating MIME as proof.

`Attachment.audio` uses the typed `{file, durationMillis}` document. Its card
has independent play/pause and seek controls; bounded bytes, not remote URLs,
initialize the player off-main. Departure, background and interruption release
players. Updating image/attachment metadata does not replace an editor session.

## Visible live lists

Only the visible, active application's live list can issue `watch`; forms and
hidden navigation/tab controllers do not watch. Watches have a separate serial
operation queue so the Go maximum-ten-second read cannot starve the existing
four-operation action/checkpoint pool. Cancellation invalidates a generation,
cancels queued work, and sends a read-only list checkpoint to cancel an executing
Go watch. No new command kind or arbitrary backend cancellation API is required.
Navigation, queries, actions, foreground tasks, retirement, and backgrounding
cancel observation. A cancelled/obsolete completion cannot refresh a new query.
Pending or uncertain editor/mutation outcomes also suspend observation; live
read retry must never become a path around an unknown mutation outcome.

Changed versions refresh using current query controls; only matching-generation
responses replace list data. The prior instance is closed after successful
replacement. Selection is intersected with valid returned row IDs, and scroll is
restored by first-visible row ID/offset (clamped old offset if the row vanished).
Loading, failed, cancelled, retry, and pause-live controls are exposed as
`native.list.status`, `native.list.retry`, and `native.list.cancel`. Cancelling a
fetch discards/ closes any late opened instance; it does not cancel a write or
erase existing items/selection. Errors never auto-replay an action. The initial
synchronous gomobile render/open has no transport cancellation primitive: its
late result is invalidated and closed, not falsely claimed to be interrupted.

## Parent bootstrap requirements

- Package `NSMicrophoneUsageDescription` through the parent's
  `--microphone-usage` option. Missing/empty text intentionally reports audio
  unavailable instead of requesting microphone permission or crashing.
- Hosted WebView bootstrap must retain one runner initialized early in launch
  with its actual presenter and validated local-route callback, install the
  trusted-main-frame reply-capable `gofastrServices` handler, and call the runner
  only for admitted user actions. Reply to `capabilities` without prompting, and
  decode completion JSON into the bridge response object. Cancel on retirement.
- Initialize the runner/native renderer during launch before notification
  response delivery; preserve its UN delegate (or forward responses to it).
  Return false from hosted `openRoute` while bootstrap/navigation is unsafe so
  the tap remains cached. Native startup and appearance flush that cache.
- Keep UIKit, AVFoundation, UserNotifications, and existing framework sources
  in the parent's Swift bind/link inputs. No production dependency is needed.
- Background refresh needs `GofastrBackgroundRefresh.register(ready:run:cancel:)`
  in `didFinishLaunching`, before launch returns, plus the Info.plist entries in
  `docs/background-refresh.md` at the repository root. The runner reports the
  `refresh` service `unsupported` until both are present. Keep BackgroundTasks in
  the link inputs.

## Regression commands and limits

```sh
go test ./cmd/gofastr-native ./render/ios
go vet ./cmd/gofastr-native ./render/ios
```

`TestServicesSwiftWireBoundsAndOneShotLifecycle` compiles and executes optimized
Swift Foundation code against actual Go-generated DTOs, checks local/DST/past
time validation, malformed/oversized transfers, private duplicate share files,
audio containers/duration/read bounds, failed-result byte stripping, one-shot
settlement, stale generations, and preserved valid selection. The Swift result
is decoded and accepted by the actual Go audio validator. Existing full-source
UIKit typechecking and optimized simulator-target library linking cover all new
source without Go bindings; a separate client module typechecks the public
runner interface. Offline AVAudioFile AAC/M4A encoding and AVAudioPlayer decoding
also execute and round-trip through Go's validator without recording a microphone.
These tests do not grant OS permission, record a real
microphone, tap a real notification, or finish a share provider. Parent E2E/GUI
acceptance must verify those, plus cold launch, VoiceOver, IME and real playback.

### Next-time lessons

- Scope: `ios/services`. Go omits false `ServiceRequest.commit`; decode it as
  optional while leaving required legacy wire flags strict. Next time, generate
  Swift fixtures from Go instead of assuming optional JSON flags are serialized.
- Scope: `ios/live`. A watch must not occupy the action/checkpoint worker pool;
  cancellation needs both generation invalidation and a Go checkpoint to release
  the long-poll wait. Next time, test stale callbacks before adding automatic retry.
- Scope: `ios/live`. Restored/retained controllers can outlive retired watch
  instances. Use the bounded read-only policy in [mobile reliability](../../../docs/design/mobile-reliability.md),
  not a hidden action retry or connection reset that invalidates dirty editors.
- Scope: `ios/audio`. AVAudioRecorder writes may buffer until Stop; size polling
  alone cannot validate the final transfer. Next time, bound the final read and
  decode the actual container before exposing a successful recording result.
- Scope: `ios/services`. Swift JSON encoding can escape base64 slashes and
  control text, expanding an admitted 1 MiB file plus 64 KiB text beyond 1.6 MiB.
  Next time, bound the wire envelope separately from decoded content limits.

## Contact picker

The iOS [contact picker](../../../docs/contacts-services.md) supports explicit single or multiple
selection with requested fields only, through `contacts/v1`. The native and
WebView hosts reuse the service runner. No Contacts authorization or
`NSContactsUsageDescription` is needed for the system picker. Android does
not advertise this capability. Native picker GUI acceptance: NOT RUN.
