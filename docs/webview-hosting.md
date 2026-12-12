# How a WebView request reaches Go

This applies to the WebView host, which runs a whole GoFastr web app inside
the phone app's process.

- **Boot-time GETs** (the first document, stylesheets, scripts, images) go
  through the platform's interception API: `WKURLSchemeHandler` on iOS,
  `shouldInterceptRequest` on Android. The shell hands each one to `Handle`
  or `Open`.
- **Runtime requests** (client navigation, RPCs, form saves, islands) go
  through `window.__gofastr_transport`, which `bridge.js` installs. It sends
  the method, URL, headers and base64 body as JSON over the native channel to
  `Host.Bridge`:
  - iOS: a `WKScriptMessageHandlerWithReply` named `gofastr`. Both the main
    frame and the attached WebView's current URL must match the app origin
    (scheme, host and port). A scheme match alone is insufficient.
  - Android: a `WebMessageChannel` port posted to the app origin after each
    page load, instead of `addJavascriptInterface`.
- **Native POST forms** the runtime leaves alone are sent the same way with
  `navigate: true`. The shell shows the answer as the next document:
  `loadSimulatedRequest` on iOS, `loadDataWithBaseURL` on Android.
- **Redirects** are followed in Go (the Fetch Standard's limit of 20), and
  the reply carries the final URL and a `redirected` flag, which the runtime
  reads.
- **Cookies** stay in a Go cookie jar. `Set-Cookie` never reaches the
  WebView.

The bridge buffers: a bridged request returns its whole body at once, capped
at 64 MiB. A long-lived stream (SSE) or a large download goes through the
interception path and `Open`, which hands chunks over as they arrive.

## iOS native services

The generated iOS WKWebView host exposes a reply-capable `gofastrServices`
script message handler backed by `GofastrServiceRunner`. Every message must
come from the trusted app main frame whose security origin and current
`WKWebView.url` match the app origin; subframes and other origins are refused.

Discovery replies to `{ kind: "capabilities" }` without prompting and returns
both capability support and an `operations` map (also queryable directly with
`{ kind: "operations" }`). Each operation is negotiated into Go's renderer
hello:

| Capability | Operations | Availability |
| --- | --- | --- |
| `browser/v1` | `open` | Always available (`SFSafariViewController`) |
| `network/v1` | `status` | Always available (`NWPathMonitor`, one-shot snapshot) |
| `deviceinfo/v1` | `info`, `battery` | Always available (`UIDevice` / `ProcessInfo`) |
| `calendar/v1` | `status`, `add`, `read`, `edit`, `calendars`, `update`, `delete` | Opt-in via `--calendar --calendar-usage` |
| `location/v1` | `status`, `authorize`, `current`, `track` | Opt-in via `--location --location-usage` |
| `notifications/v1` | `status`, `schedule`, `cancel` | Always available (one-shot local reminders) |
| `contacts/v1` | `single-phone`, `single-email`, `single-postal`, `session` | Always available (`CNContactPickerViewController`) |
| `sharing/v1` | `text`, `files` | Always available (`UIActivityViewController`) |
| `clipboard/v1` | `write` | Always available (explicit text write only) |
| `audio/v1` | — | Opt-in via `--microphone-usage` |

`iap/v1` and UIKit-only services (speech, AR, APNs push, secure storage,
widgets, incoming shares, Sign in with Apple / OAuth, background refresh,
external URL handoff, and native scanner/extensions) remain explicitly refused
and are never advertised by the iOS WebView bridge. Unsupported operations
within bridged capabilities (such as `network/v1` `observe`, `deviceinfo/v1`
`locale`/`thermal`, repeating reminders, and clipboard reads or image writes)
are refused explicitly.

Service execution is bound to Go-admitted actions in the current document
generation. `mobilehost.Host.Bridge` attaches typed `iosService` admission and
retirement metadata on validated `/_mobile/actions` `complete` and
`service-result` exchanges; `GoBridge` strips that field before handing the
reply to JavaScript and forwards it to `GofastrWebViewServices.observeGoReply`.
Each `perform` message must supply the Go-issued `serviceId` along with a
service kind, operation, and canonical payload matching the unconsumed Go
admission for the current document generation, and the host executes the
Go-admitted payload once before consuming the ID so replays and forged or
tampered page calls are refused. Only one native service may run at a time;
concurrent calls are rejected without cancelling the active task.

At provisional navigation start the host revokes pending admissions, rejects
the previous document's pending reply once and cancels the active runner.
The outgoing page can still run JavaScript, so both the Go and native service
handlers refuse new messages until that same navigation commits or fails.
The committed page, or the surviving page after failure or cancellation,
gets a fresh generation. Late callbacks cannot settle on it, though an
EventKit write already received by the OS can still commit.

`GoBridge` also checks the document generation and current origin when a Go
reply returns to the main thread, before admitting a service or showing a
native form response. A provisional navigation revokes earlier replies even
if the load fails and WebKit keeps the original page. This does not undo or
retry work already sent to Go.

### iOS Simulator verification

From the repository root, select a booted iOS Simulator by UDID:

```sh
GOFASTR_UIKIT_DEVICE="$UDID" GOWORK=off go test -count=1 -v -timeout=10m -run '^TestWKWebViewServicesMounted$' ./render/ios
```

The mounted tests use the generated `GoWebViewController` and `GoBridge`,
the WebView JavaScript adapters, real WebKit frames and the UIKit service
runner. A local scheme handler serves test documents; fixture bindings supply
startup and Go replies, including admission and retirement metadata. The
separate `TestIOSServiceAdmissionThroughGoBridge` Go test exercises metadata
production and service-result settlement in `mobilehost.Host.Bridge`.

On iOS 26.5 the page received device, battery, network and calendar status
results and exercised location status without prompting. The tests present
the system contact picker and in-app browser and invoke their delegates for
Cancel and Done. They check dismissal, picker release, foreground reuse,
retirement, replay, late callbacks, current and stale form replies, and
rejection of a same-origin iframe and main frames with a different host or
port. A held same-origin load checks that neither handler accepts outgoing
messages before commit and that cancellation restores both handlers without
reviving an unused admission. Physical hardware, system button taps, contact
selection, permission prompts, calendar writes, location fixes and VoiceOver:
**NOT RUN** by this suite.

## Android native snapshots

The generated Android WebView host supports these foreground service operations
when the installed WebView has AndroidX's `WEB_MESSAGE_LISTENER` feature.
Each operation is negotiated through the existing renderer hello.

| Capability | Operation | Availability |
| --- | --- | --- |
| `deviceinfo/v1` | `info` | Package manager available |
| `deviceinfo/v1` | `battery` | Power service available |
| `deviceinfo/v1` | `locale` | Activity resources and configuration available |
| `deviceinfo/v1` | `thermal` | Power service available on Android 10 (API 29+) |
| `network/v1` | `status` | `--network-status` and a connectivity service |
| `contacts/v1` | `single-phone` | System Contact Picker or legacy phone row picker |
| `notifications/v1` | `status` | Notification service available |
| `notifications/v1` | `schedule`, `cancel` | Notification and alarm services available |
| `clipboard/v1` | `read`, `write` | Clipboard service available (plain text up to 64 KiB; reads require a focused foreground window) |
| `sharing/v1` | `text` | Exported `ACTION_SEND` `text/plain` target resolves |
| `open-url/v1` | `open` | Validated `http://` / `https://` `ACTION_VIEW` handoff (`unsupported` if no handler resolves) |
| `browser/v1` | `open` | Installed browser with Custom Tabs service |
| `app-settings/v1` | `open-app` | Exported system app-details settings activity resolves |

`--network-status` declares `ACCESS_NETWORK_STATE`. The device, battery,
locale, and thermal reads require no permissions. Discovery checks provider
availability without reading snapshots, accessing clipboard contents, launching
activities, or requesting permission. The host exposes the same fields as the
[device](deviceinfo.md) and [network](network-status.md) Go types.
The [contact picker](contacts-services.md) reads the selected contact through
the temporary URI grant. The manifest declares narrow `<queries>` entries for
contact pickers, Custom Tabs, system app settings, and `text/plain` sharing,
and omits broad contact or package-visibility permissions.

`iap/v1`, `ar/v1`, `speech-recognition/v1`, `bluetooth-le/v1`,
`secure-storage/v1`, clipboard image operations, file sharing, event
subscriptions (`observe*`), repeating reminders, and unknown operations remain
explicitly refused and are never advertised by the Android WebView bridge.

The AndroidX listener uses the exact app origin. Each callback must come
from the main frame and carry the challenge issued after that document commits.
The host starts an operation only after Go's `complete` returns the matching
opaque service ID and validated Go payload for that document. Each ID permits
one operation, and only one privileged service may run at a time.
Backgrounding cancels pending non-interactive operations. Clipboard reads
additionally require the active focused WebView window and cancel if window
focus is lost before or during the read. A contact pick, text share chooser,
or Custom Tab can continue while its Android activity covers the WebView; the
host checks the document again on return, disposes active pickers or Custom
Tabs on navigation, Go retirement, or teardown, and drops late results for a
replaced document.
[AndroidX listener API](https://developer.android.com/reference/androidx/webkit/WebViewCompat.WebMessageListener)

### Local reminders

Go supplies the reminder identifier, text, device-local date and time, and
registered tap route. The service channel sends only the operation and the
admitted ID. The user confirms the operation in the service dialog.

Only **Schedule reminder** can request Android 13+ notification permission.
Status reports the stored reminder and whether Android permits its
notifications. Cancel can remove the reminder even while notifications are
disabled. A dismissal, denial, expired request, stopped activity or replaced
document during the permission prompt cannot schedule a reminder.

The Android host keeps up to 64 pending reminders per app. Scheduling the same
identifier replaces its alarm. The manifest declares notification and boot
permissions. The receiver restores future alarms after a restart or app update.
Alarms are one-shot and inexact, so Android can delay delivery. A notification
tap opens its local route, subject to the screen's departure check when the app
is already open.

The CLI downloads pinned AndroidX WebKit 1.7.0 and its dependencies from Google
Maven, verifies their SHA-256 hashes, and keeps them in the build output's work
directory. The minimum build SDK is API 33 and the minimum app SDK is API 24.
The WebView's installed engine determines feature availability at runtime.
[AndroidX WebKit releases](https://developer.android.com/jetpack/androidx/releases/webkit)

