# WebRTC call and huddle stage

`extension/rtc` (`gofastr.rtc/v1`) provides a compiled WebRTC voice/video call
and multi-party huddle stage component across UIKit, native Android, and mobile
WebView. Adapters speak GoFastr's `battery/rtc` `/rtc/signal` WebSocket wire
protocol (`snapshot`, `roster`, `join`, `leave`, `signal` `offer`/`answer`/`ice`,
`status`, `iceServers`).

```go
wsURL := rtc.BuildSignalWSURL("https://chat.example.com", "/rtc/signal?room=call-1")
sigSession, closeSig, err := rtc.RegisterSignaling(rtc.SignalingConfig{
	WSURL:     wsURL,
	AuthToken: bearerToken,
})
if err != nil {
	return err
}
defer closeSig()

comp, err := rtc.Block("call_stage", rtc.Session{
	ID:               "call-1",
	Room:             "call-1",
	Title:            "Team Huddle",
	Mode:             rtc.ModeHuddle,
	Kind:             rtc.KindAudio,
	State:            rtc.StateActive,
	ViewerID:         "u-1",
	ViewerName:       "Alex Rivera",
	SignalingSession: sigSession,
	LeaveEvent:       "leave_call",
	EndAllEvent:      "end_all_call",
}, map[string]string{
	"leave_call":   "/calls/1/leave",
	"end_all_call": "/calls/1/end",
})
```

Register `rtc.Definition()` with `nativeui.NewWithExtensions`. For WebView apps
using `SignalingSession`, mount `rtc.WebViewHandler()` at `rtc.WebViewPath`
(`/_rtc/signal`) for `POST` requests next to the renderer's action route:

```go
app.Router().Post(rtc.WebViewPath, rtc.WebViewHandler())
```

## Schema and bounds

`Session` fields carried in `extension.Component.Payload`:

| Field | JSON key | Rules |
| --- | --- | --- |
| `ID` | `id` | Required safe token (`behavior.SafeToken`), at most 128 bytes. |
| `Room` | `room` | Plain single-line UTF-8, no control characters, at most 256 bytes. |
| `Title` | `title` | Plain single-line UTF-8, no control characters, at most 256 bytes. |
| `Mode` | `mode` | `""`, `"direct"`, or `"huddle"`. |
| `Kind` | `kind` | `""`, `"audio"`, or `"video"`. |
| `State` | `state` | `""`, `"ringing"`, `"active"`, `"connecting"`, or `"ended"`. |
| `StartedAt` / `AnsweredAt` | `startedAt` / `answeredAt` | Non-negative Unix seconds. |
| `ViewerID` / `ViewerName` | `viewerId` / `viewerName` | Plain single-line UTF-8, at most 128 bytes. |
| `ConnectionLabel` | `connectionLabel` | Plain single-line UTF-8, at most 128 bytes. |
| `ServerURL` | `serverUrl` | Optional display/metadata `https://` or loopback `http://` URL without userinfo or credential query parameters (never used as an engine WebView base URL). |
| `WSURL` | `wsUrl` | Optional credential-free `wss://` (or loopback `ws://`) URL without userinfo, fragments, or credential query parameters (`token`, `access_token`, `auth`, `key`, `secret`, `password`, `jwt`, `session`, `bearer`). |
| `SignalingSession` | `signalingSession` | Optional opaque Go signaling token (`rtc-<hex>`, validated as `behavior.SafeToken`). |
| `StartVideo` / `CanEndAll` / `OfflineMode` | `startVideo` / `canEndAll` / `offlineMode` | Boolean flags. |
| `Outgoing` | `outgoing` | The viewer started this call. While it rings, the stage offers **Join** instead of **Answer** and **Decline**. |
| `JoinToken` | `joinToken` | Joins as soon as the stage appears. See [Joining without a second tap](#joining-without-a-second-tap). |
| `ScreenShare` | `screenShare` | Boolean, off by default. Adds the share control. See [Screen sharing](#screen-sharing). |
| `MicrophoneChoice` | `microphoneChoice` | Boolean, off by default. Adds the microphone control. See [Choosing the microphone](#choosing-the-microphone). |
| `LeaveEvent` / `EndAllEvent` | `leaveEvent` / `endAllEvent` | Safe token destination keys; when set, `Block` requires matching routes in `destinations` (and rejects undeclared keys). |
| `Participants` | `participants` | At most 32 entries (`MaxParticipants`), unique safe IDs, plain single-line names, non-negative `joinedAt`. |

`Block` validates the component identity, `Session`, destinations (routes up to
4096 bytes), and the 2 MiB component payload cap (`extension.MaxComponentPayload`).
Unknown JSON fields are rejected on decode.

## Go-owned signaling and credential trust model

Component payloads and WebSocket URLs never carry bearer tokens or secrets:

- `BuildSignalWSURL(serverURL, signalPath)` converts `https://`/`wss://` to
  `wss://` and loopback `http://`/`ws://` (`localhost`, `127.0.0.1`, `::1`) to
  `ws://`, rejects userinfo, non-loopback plaintext schemes, host overrides,
  forbidden URL characters, and any credential query parameter, and strips URL
  fragments.
- `RegisterSignaling(SignalingConfig{WSURL, AuthToken})` validates `WSURL`,
  refuses cleartext `ws://` whenever `AuthToken` is non-empty, stores
  `AuthToken` exclusively in Go process memory behind a random opaque
  `rtc-<hex>` token (capped at 32 active sessions), and dials the remote
  signaling server using Go's standard library with
  `Authorization: Bearer <AuthToken>` in the WebSocket HTTP upgrade header.
- **Native iOS and Android (`extension/rtc/rtcbind`)**: bound by `gomobile`
  beside the app package (`"bind": ["rtcbind"]`). On iOS, `cmd/gofastr-native`
  wires `GofastrRTCComponent.bridge` (`IOSRTCBridge`) to `RtcbindConnect`,
  `RtcbindSend`, `RtcbindPoll`, and `RtcbindClose`. On Android, `GofastrRTC`
  calls `rtcbind.Rtcbind`.
- **WebView (`WebViewPath` / `WebViewHandler`)**: `rtc.js` posts same-origin
  JSON (`credentials: "same-origin"`, `redirect: "manual"`) to `/_rtc/signal`
  with `{op: "connect"|"send"|"poll"|"close", session, message}` (and
  `keepalive: true` on `close`). `WebViewHandler` enforces `POST`-only (`405`),
  bounded body size (`413`), strict JSON decoding (`400`), and
  `Cache-Control: no-store`.
- **Opaque hidden WebRTC engine origin**: on both iOS (`WKWebView` with
  `websiteDataStore = .nonPersistent()`) and Android (`WebView` with third-party
  cookies disabled and DOM storage disabled), the hidden WebRTC media engine
  loads inline HTML under the opaque origin `https://rtc.gofastr.local/`—never
  under `serverUrl`—and only grants media capture permissions to main-frame
  requests matching `https://rtc.gofastr.local`.

## Explicit Answer and Join gate

Without a new `JoinToken`, mounting or updating `gofastr.rtc/v1` never calls
`getUserMedia` or opens signaling, also when `state` is `"ringing"`,
`"connecting"` or `"active"`:

- When `state` is `"ringing"`, all three adapters start in an incoming-call gate
  with explicit **Answer** (and **Answer Video** for video calls) and
  **Decline** controls.
- Otherwise, adapters start in a ready-to-join gate with an explicit **Join
  Call** or **Join Huddle** control alongside **Leave**/**End**.
- Media capture and signaling begin only after the user explicitly taps
  **Answer**, **Answer Video**, **Join Call**, or **Join Huddle**.
- Signaling connects after the microphone is ready or refused. A room sends its
  people and their offers as soon as you connect, and an answer without the
  microphone would carry no sound.
- On iOS, `WKWebView`'s media capture permission delegate requires all three of:
  an explicit user join, main-frame origin match on `https://rtc.gofastr.local`,
  and the required `Info.plist` purpose string (`NSMicrophoneUsageDescription`,
  plus `NSCameraUsageDescription` when video is requested).
- On Android, suspending (`suspend()`) stops and releases all media tracks,
  tears down the engine `WebView`, closes the Go signaling session, and restores
  `AudioManager` routing. On iOS, entering the background similarly tears down
  the `WKWebView`, stops tracks, closes Go signaling, and deactivates
  `AVAudioSession`.

### Joining without a second tap

When the person starts, answers or joins a call with a button in your app, get a
token in that button's action handler with `rtc.NewJoinToken(sessionID)`. Keep it
with the call and pass it as `Session.JoinToken` each time you render the stage.
The stage then joins when it appears, or at once if it is already showing the
call, with the camera if `StartVideo` is set.

Make the token synchronously inside the action handler. The stage checks that
the request that issued it is still the latest foreground action. Another tap
cannot authorize a delayed answer from an earlier action. If multiple handlers
are running when the token is requested, the stage waits for a manual join.

A token stands for one tap:

- The stage uses it up when it first sees it. After **Leave**, a pause in the
  background, going back to the stage or a reload, joining again takes a tap: on
  the stage's own button, or on your button, which gets a new token.
- It is also used up when the stage opens while the app is in the background, or
  when the app was there since the person's last action. A slow answer to a tap
  then does not open the microphone when the person comes back. The same goes for
  a page that was loaded again, or an activity Android made again, in between.
- On WebView it needs `localStorage`. When site data is blocked or full, the
  person taps **Join** on the stage.
- It works for one `ID`, for two minutes, in the process that made it. `Block`
  leaves out any other token. A route Android restores after a restart does not
  join by itself.

Do not make tokens, or start calls, in the stage's `Screen` function: Go renders a
screen again before each of its actions, so **End** would start another call. For the same reason, register
the signaling session once per call and pass the same `SignalingSession` each
time. A new one disconnects a running call.

To show that the other person hung up, give the stage's route a `Watch` and return
a different screen once the call is over. The room closes the connection with code
`1000` both when a call ends and when the person joins from another device. The
stage then says so. It releases the microphone and camera whenever signaling
closes for good, also when reconnecting gave up.

## Screen sharing

Set `Session.ScreenShare` to let the person share their screen. Without it no
adapter shows a control, so existing apps do not change.

```go
session.ScreenShare = true
```

| Adapter | What is shared | What the build needs |
| --- | --- | --- |
| Native Android | The whole screen, through MediaProjection. | `--android-screen-share` |
| UIKit | This app only, through ReplayKit. The control reads **Share this app**. | Nothing more |
| WebView | What the browser's `getDisplayMedia` offers. | A browser that has it |

Where sharing is not possible the control is not shown: an Android app built
without the flag, a simulator without ReplayKit capture, and the WebView of an
Android or iOS app, which has no `getDisplayMedia`.

The rooms are those of GoFastr's `battery/rtc`, and phones behave like its
browser client:

- One video track is on the wire: the screen while sharing, else the camera,
  else none. The screen takes the camera's place with `replaceTrack`, and with
  remove and add where that fails.
- The status is exactly `{"muted":bool,"video":bool,"sharing":bool}`. `video`
  means the camera is on and `sharing` means the screen is shared. Earlier
  versions also sent `screen` and `speaking`, which nobody read.
- A picture is shown while the status says that `video` or `sharing` is on. Only
  someone whose status has no `video` is judged by the frames that arrive.
- The camera rests while the screen is shared and comes back after a stop if it
  was on. Its button is disabled meanwhile.

While sharing, the dock reads **Stop sharing** and a banner says that others see
the screen. Sharing also stops when the system's own control stops it, when the
call ends or closes, when the app turns `ScreenShare` off, and when the stage is
removed.

### Android

`--android-screen-share` adds to the manifest, and only then:
`FOREGROUND_SERVICE`, `FOREGROUND_SERVICE_MEDIA_PROJECTION` and
`FOREGROUND_SERVICE_MICROPHONE`, the service
`dev.gofastr.rtc.GofastrRTCScreen$CaptureService` with type
`mediaProjection|microphone`, and the translucent
`GofastrRTCScreen$ConsentActivity`. The service and activity are declared only
when the app also compiles `gofastr.rtc/v1`.

- The system asks for consent each time. On Android 14 and later the request is
  for the whole display, the foreground service starts before the projection,
  and its callback is registered before the virtual display. A projection is
  used once.
- The service shows a notification with **Stop sharing** for as long as it runs.
  The microphone type is added when the app holds `RECORD_AUDIO`, so the others
  still hear the person behind another app.
- From Android 13 the notification and its **Stop sharing** action do not show
  in the drawer unless the person has allowed the app's notifications. The stage
  does not ask for that permission. **Stop sharing** in the call always works,
  and so does the system's own control where Android shows one.
- When a share is stopped from the notification while another app is in front,
  the camera is not opened there. It comes back when the person returns to the
  call.
- The media engine is a hidden WebView without `getDisplayMedia`. The service
  draws the screen into an `ImageReader`, encodes JPEG on its own thread and
  keeps one frame for the engine. The engine page takes it through its script
  bridge, draws it on a canvas and sends the canvas as the video track (a
  `MediaStreamTrackGenerator` where the WebView has one, else
  `canvas.captureStream`).
- A screen sends frames only while it changes. The newest frame that came too
  early is kept and sent when the next one is due, so the others see the last
  picture and not the one before it.
- Limits: at most 1280 pixels on the longest side (`MaxScreenShareEdge`), 8
  frames a second (`MaxScreenShareFPS`) and 512 KiB a frame
  (`MaxScreenShareFrameBytes`), tried at JPEG quality 60 and then 35. There is no
  queue: of the frames that come early, or while the engine still has the one
  before, only the newest waits and the others are dropped. Memory is two
  bitmaps of the frame size, one waiting screen image, one encoded frame and
  one base64 copy.
- Turning the phone, or a resize of the captured content on Android 14, resizes
  the virtual display.
- A running share keeps the call when the app is paused, because sharing is for
  showing another app. So does the consent dialog, which also pauses the app,
  for at most a minute. Every other pause still ends the call. When a share
  ends while the app is behind another one, the call ends as it would have.
  A join token is still not used in the background.

### iOS

ReplayKit's in-app capture gives the frames of this app while it is in front.
They take the same path as on Android, with the same limits, and the share ends
when the app goes to the background, as the call does.

Sharing the whole screen is not built. It needs a broadcast upload extension,
which runs in its own process with about 50 MB of memory and can reach the app
only through an App Group. The stage's media engine is a `WKWebView` in the
app, so the app would have to stay running behind other apps, take each frame
from the App Group and hand it to the page. Today the stage releases the engine
when the app enters the background, and whether WebKit keeps a page running,
capturing the microphone and encoding video there is not something a build or
a simulator can show. It needs a run on a phone before it can be offered.

### Watching

When someone else shares (`sharing` in their status), all three adapters show
their picture whole (`object-fit: contain`), never mirrored, in the largest
tile, with a caption such as "Sam is sharing their screen". The stage says so
once in its notice, which is a live region. Pinch to zoom up to four times, drag
to move, double tap to zoom in and out. The WebView adapter also has **Zoom in**
and **Zoom out** buttons. The picture follows the stage when the phone is turned.
In the native adapters the shared screen replaces the other camera tiles while
it is shown.

## Choosing the microphone

Set `Session.MicrophoneChoice` to let the person choose. Without it no adapter
shows a control, nothing is remembered or applied, and Android routes sound
with the speaker switch alone, as before.

```go
session.MicrophoneChoice = true
```

The stage lists the microphones by name, marks the one in use and switches
during a call. The call stays up and someone who is muted stays muted. With one
microphone there is no control. The choice is kept on the phone for the next
call. If the chosen microphone is gone, the call uses the default one and says
"The microphone you chose is not available. Using the default microphone."
Listing never opens a microphone.

- **WebView**: `enumerateDevices` and a `deviceId` constraint; the new track
  replaces the old one on every connection. A browser gives names only after
  the person has allowed the microphone once, so before that there is nothing
  to choose until they join. The choice is in `localStorage`.
- **Android**: from Android 12 the communication devices
  (`getAvailableCommunicationDevices`, `setCommunicationDevice`); before that
  the inputs, with Bluetooth through `startBluetoothSco`. Before Android 12 a
  plugged headset always takes the call, so the phone is not offered beside it.
  The speaker belongs to the phone: turning it on uses the phone's microphone,
  and choosing a headset turns it off. The choice is in the app's preferences.
- **iOS**: `AVAudioSession.availableInputs` and `setPreferredInput`. iOS lists
  inputs only while the audio session has a recording category. The stage sets
  that when the person joins and not before, because the app's other sound
  would move to the earpiece. So the control shows before joining only if the
  session already records, as after an earlier call. The choice is in
  `UserDefaults` and is applied when the call starts. A remembered headset that
  is connected then also turns the speaker off, as on Android.

## Older and newer sides

`Block` and the Go validation reject unknown payload fields. The adapters do
not: an adapter from before `screenShare` and `microphoneChoice` ignores them
and shows no control, and a new adapter with an older Go side gets neither and
shows none. A
phone on the earlier status still works with a new one: it reads `sharing`, and
a new phone reads both `sharing` and the earlier `screen`.

## Runtime bounds

All three adapters and the Go signaling client enforce fixed upper bounds:

- Signaling message frame size: 64 KiB (`MaxSignalingMessageBytes`)
- Inbound and outbound signaling queues: 64 messages (`MaxSignalingQueue`)
- SDP size: 64 KiB; ICE candidate size: 4 KiB; pending ICE queue per peer: 64
- Per-peer signal processing queue depth: 64
- Concurrent peer connections: 16 (`MaxPeers`)
- Reconnect retries: at most 5 (`MaxSignalingRetries`), resetting only after a
  valid server message is received (never blindly on socket open) and stopping
  immediately on terminal close codes (`1000`, `4003`, `4401`, `4403`, `4404`,
  `4409`, `4410`)

## OS permissions and build flags

- **Screen sharing on Android** needs `--android-screen-share`; see
  [Screen sharing](#android). An app built without it declares none of its
  permissions, service or activity.
- **Android (`gofastr-native.extension.json`)**: declares
  `android.permission.RECORD_AUDIO`, `android.permission.CAMERA`,
  `android.permission.MODIFY_AUDIO_SETTINGS`, and `android.permission.INTERNET`.
  Runtime `RECORD_AUDIO` and `CAMERA` permissions are requested through
  `ExtensionHost.requestExtensionPermissions` only after the user joins.
- **iOS (`gofastr-native.extension.json` and CLI flags)**: declares
  `NSMicrophoneUsageDescription` and `NSCameraUsageDescription` in
  `ios.usageDescriptions`. Because iOS builds require app-supplied camera and
  microphone purpose strings, pass `--microphone-usage` (and `--camera-usage`
  for video calls) to `gofastr-native build` / `run`. At runtime,
  `GofastrRTC.swift` checks `Info.plist` via `hasPurpose` before granting
  capture and shows a clear status notice if either purpose string is missing.
- **WebView builds**: `gofastr-native.extension.json` declares `"camera"` under
  `webview.permissions`; microphone access on WebView shells is opt-in per app
  via `--microphone-usage` (and `--camera-usage` for custom camera purpose text).

## Platform differences and accessibility

- **UIKit full-screen modal overlay**: on iOS, `GofastrRTCStageView` mounts a
  full-screen modal overlay (`accessibilityViewIsModal = true`) over the hosting
  `UIViewController`, hiding navigation and tab bars while the stage is mounted
  and restoring them on `dispose()`. VoiceOver announcements are posted on call
  state, mute, speaker, and notice updates, and all controls expose
  `accessibilityLabel` and `accessibilityValue`.
- **Android**: all dock, pre-join, and End All buttons set dynamic
  `contentDescription` labels, and both the status label and notice banner use
  `ACCESSIBILITY_LIVE_REGION_POLITE`. Speaker/earpiece routing controls
  `AudioManager.setSpeakerphoneOn` in `MODE_IN_COMMUNICATION`.
- **WebView**: `rtc.js` sets `role="status"` and `aria-live="polite"` on both
  the status pill and notice banner, sets `aria-label` on every button, and
  intentionally omits the Speaker/Earpiece button because standard browser
  WebViews do not expose native earpiece/speaker audio routing controls.

The share control, its banner and the microphone control have labels on all
three adapters, announce their changes, and follow the font size setting (the
two UIKit controls use Dynamic Type; the WebView ones use `rem`; the Android
ones use `sp`).

Live iOS Simulator, Android emulator, physical device, camera/microphone prompt,
live WebRTC media on a phone, screen capture, VoiceOver, and TalkBack runs have
not yet been executed; see
[project status](design/status.md).

## Unsupported renderers

Desktop GPU (`render/desktop`), macOS AppKit (`render/macos`), Linux GTK 4
(`render/linux`), Win32 (`render/windows`), `nativeframe` (`render/nativeframe`),
and the terminal renderer (`render/tui` and the `tui` module) do not render
`gofastr.rtc/v1` and treat it as an unsupported compiled component with no
silent fallback.

## Voice calls without a WebView

`extension/rtc/voice` joins the same rooms from a Go program on a computer, such
as a terminal app. It has no screen of its own.

```go
call, err := voice.Join(voice.Config{
	URL:       rtc.BuildSignalWSURL("https://chat.example.com", "/rtc/signal?room=call-1"),
	AuthToken: bearerToken,
	OnChange:  func() { app.Post(redraw) },
})
if err != nil {
	return err // the address or the token is not valid
}
defer call.Close()
call.SetMuted(true)
state := call.State() // phase, peers, who speaks, and why a device is not in use
```

- It needs no C compiler. Sound is G.711 at 8 kHz, which browsers must support
  (RFC 7874), so a call sounds like a phone line.
- It uses the wave API on Windows, Audio Queue Services on macOS, and PulseAudio
  or PipeWire's PulseAudio server on Linux, with the default devices. Other
  systems return `ErrNoAudio`. Pass your own `Audio` to use something else.
- On macOS the terminal program asks for the microphone, not your app. If access
  was refused, macOS sends silence and no error.
- There is no echo removal. The microphone is turned down while the others are
  louder than it and for 0.4 seconds after, so someone on speakers does not send
  voices back. A quiet reply right after someone stops can lose its first word.
  Headphones do not change this.
- Without a microphone the call goes on and the others see the person as muted.
- On Linux, `State.Microphone` and `State.Speaker` also say when the audio server
  stops during a call. The devices are not opened again: to get sound back,
  close the call and join again. Your own `Audio` can report the same with a
  `Lost() <-chan error` method on the device it returns.
  On Windows and macOS a device that disappears is not reported.
- Video that others send is refused, so their cameras send nothing to it.
- The address must be `wss`, or `ws` to the same computer.
- `State.Err` says why a call ended on its own: `ErrElsewhere` when the same
  person joined from another device, `ErrFull`, `ErrOver`, `ErrRefused`, or the
  last connection error after eight tries.
- When two people lose the connection between them, the Go client can replace
  the failed connection if the peer supports replacement. Existing browser and
  mobile peers get an ICE restart on the established connection. A connection
  counts as failed about 30 seconds after it is lost, so sound can take that long
  to return.
- The microphone and the speaker open and close independently. Others see the
  person as muted until the microphone is open.
- `Close` closes both devices and waits for them, but at most three seconds. A
  device that has not answered by then is closed as soon as it does. After
  `Close`, no sound is sent or played.
- Do not link it into a phone app. It brings its own WebRTC stack.

To send files in a room, see [sending files straight between devices](rtc-files.md).
