# Foreground video playback

`device/video` defines a bounded, privacy-safe contract for foreground video
playback on `nativeui.Screen`. Native renderers that implement it advertise
`nativeui.CapabilityVideo` (`video/v1`) and one or more operations:

- `video.PlayLocal` (`play-local`): play a video file inside the app's private
  data directory.
- `video.PlayStream` (`play-stream`): play a remote HTTPS video stream.
- `video.Seek` (`seek`): reposition playback within the media's bounds.

## Authoring a video screen

Populate `Screen.Video` with a validated `*video.Player`. Check
`nativeui.RendererContract(ctx)` with `OperationSupport` when a screen should
offer a fallback on renderers that do not implement video playback or the
required operation.

```go
contract, _ := nativeui.RendererContract(ctx)
if contract.OperationSupport(nativeui.CapabilityVideo, video.PlayLocal) == nativeui.SupportAvailable {
	return nativeui.Screen{
		Title: "Clip",
		Video: &video.Player{
			LocalPath:             "clips/intro.mp4",
			Title:                 "Intro clip",
			InitialPositionMillis: 1500,
			PosterLabel:           "Opening frame of the tutorial",
		},
	}, nil
}
return nativeui.Screen{
	Title: "Clip",
	Text:  "Video playback is unavailable on this renderer.",
}, nil
```

A screen can present `Video` alone or alongside other screen content. Go adds a
strict `video/v1` requirement automatically and enforces the required operation
(`play-local` or `play-stream`, plus `seek` when `InitialPositionMillis > 0`)
at `open` and `render-media`. Renderers without the capability or required
operation refuse the screen with `unsupported`.

## Source and state bounds

`video.Player` requires **exactly one** source:

- `LocalPath`: relative app-private key, at most 512 UTF-8 bytes, no leading or
  trailing `/`, no `..`, no `.` segments, no `\`, `:`, `?`, `#`, or control
  characters, and a `.mp4`, `.webm`, or `.m4v` extension with a non-empty file
  name stem.
- `StreamURL`: absolute `https://` URL, at most 2048 UTF-8 bytes, no
  credentials or userinfo, no whitespace or control characters, and a valid
  host and optional port. `http://`, `file://`, `content://`, `javascript:`,
  and `data:` URLs are rejected.

Optional fields are bounded:

- `Title`: plain single-line UTF-8 text, at most 256 bytes.
- `PosterLabel`: plain single-line UTF-8 text for accessibility, at most 512 bytes.
- `InitialPositionMillis`: between `0` and `video.MaxPositionMillis`
  (`math.MaxInt32`).
- `Muted`, `Loop`, and `AutoPlay` (default `false`).

`device/video` also defines the bounded `video.PlaybackEvent` shape for
playback state transitions (produced internally by `VideoPlayer.java` when an
event listener is attached):

- `State`: `idle`, `loading`, `ready`, `playing`, `paused`, `ended`, or `error`.
- `PositionMillis` and `DurationMillis`: non-negative, bounded by
  `MaxPositionMillis`, with `DurationMillis == 0` when duration is unknown and
  `PositionMillis <= DurationMillis` when duration is known.
- `ErrorCode`: present only in `error` state, restricted to `unsupported`,
  `network`, `decode`, `unavailable`, or `failed`. Raw exception messages and
  stream URLs are never reported.

`GofastrActivity` currently drives playback controls locally inside the Android
view without attaching a listener, and no protocol message carries
`video.PlaybackEvent` transitions back to Go screens yet.

## Native Android adapter

`render/android/VideoPlayer.java` implements foreground playback using standard
Android SDK APIs (`MediaPlayer`, `SurfaceView`, `SeekBar`, and play/pause/mute
controls with TalkBack descriptions) with no external dependencies and minimum
API level 24.

- `GofastrActivity` advertises `video/v1` as `available` with operations
  `play-local`, `play-stream`, and `seek`, and downgrades cleanly when
  connecting to older Go runtimes that do not know `video/v1`.
- Android re-validates every source: streams must use `https://` without
  userinfo, and local paths are canonicalized inside the app's private data
  directory (`<filesDir>/app`) so `..` segments and symlinks cannot escape the
  sandbox.
- The adapter requests transient audio focus when visible playback starts and
  gives it up on pause, completion, error, external focus loss, `onPause`,
  `onStop`, screen navigation, source swap, or release. It uses
  `AudioFocusRequest` on API 26 and later and `AudioManager.requestAudioFocus`
  on API 24 and 25. Preparing a source leaves audio focus alone.
- An unchanged mute value in a refresh preserves the user's mute choice for
  the current source. A changed mute value or a new source applies the Go
  model's setting.
- `release()` is idempotent and fences late `OnPreparedListener`,
  `OnCompletionListener`, and `OnErrorListener` callbacks after source swap or
  teardown. A completion delivered while paused cannot restart playback.
  If Android destroys the video surface, the adapter releases its media player
  and keeps the playback position for the next surface.

## Verification status

- Go contract, protocol negotiation, and runtime operation-gating unit tests
  pass with `GOWORK=off`.
- Controlled JVM fixture tests compile unmodified
  `render/android/VideoPlayer.java` and the `GofastrActivity.java` video
  mount/lifecycle wiring against stubbed Android media/view classes, round-trip
  real Go-marshaled JSON, and verify local sandbox and symlink rejection, HTTPS
  stream validation, foreground-only playback, same-source position and mute
  preservation with `render-media` replies, cleanup on invalid updates,
  bounded seek clamping, audio focus on API 24, 25, 26, and 34, late
  completion after suspension, surface recreation, and legacy `hello` downgrade.
- `TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings` compiled
  `VideoPlayer` and `VideoPlayer$Api26` against the Android SDK and generated
  Go bindings on a local host with an Android SDK and JDK 17; CI has no Android
  SDK job, so SDK compilation is **NOT RUN** in CI.
- Android emulator playback, `scripts/android_smoke.py --services`,
  physical-device codec/stream/audio-focus acceptance, and TalkBack runtime
  checks: **NOT RUN**.
