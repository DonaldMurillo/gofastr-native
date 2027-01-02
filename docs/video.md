# Foreground video playback

`device/video` defines a bounded, privacy-safe contract for foreground video
playback on `nativeui.Screen`. Native renderers that implement it advertise
`nativeui.CapabilityVideo` (`video/v1`) and one or more operations:

- `video.PlayLocal` (`play-local`): play a video file inside the app's private
  data directory.
- `video.PlayStream` (`play-stream`): play a remote HTTPS video stream.
- `video.Seek` (`seek`): reposition playback within the media's bounds.
- `video.PictureInPicture` (`picture-in-picture`): optional Picture-in-Picture
  playback in an OS floating window.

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
operation refuse the screen with `unsupported`. `AllowPictureInPicture` is
optional: when a renderer does not advertise `video.PictureInPicture`, Go still
admits inline playback and omits `allowPictureInPicture` on the wire. Screens
can check `contract.OperationSupport(nativeui.CapabilityVideo,
video.PictureInPicture)` to decide whether to present Picture-in-Picture
guidance or UI.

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
- `Muted`, `Loop`, `AutoPlay`, and `AllowPictureInPicture` (all default
  `false`).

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
- `PictureInPicture`: reports whether the player is currently in OS
  Picture-in-Picture mode (`true` / `false`).

`GofastrActivity` currently drives playback controls locally inside the Android
view without attaching a listener, and no protocol message carries
`video.PlaybackEvent` transitions back to Go screens yet.

## Native Android adapter

`render/android/VideoPlayer.java` implements foreground playback using standard
Android SDK APIs (`MediaPlayer`, `SurfaceView`, `SeekBar`, and play/pause/mute
controls with TalkBack descriptions) with no external dependencies and minimum
API level 24.

- `GofastrActivity` advertises `video/v1` as `available` with operations
  `play-local`, `play-stream`, and `seek`. When built with the opt-in
  `--picture-in-picture` flag (which sets `android:supportsPictureInPicture="true"`
  on the generated activity alongside `configChanges`), and running on Android
  API 26+ with `PackageManager.FEATURE_PICTURE_IN_PICTURE`, it also advertises
  `picture-in-picture`. It downgrades selectively if an older Go runtime rejects
  `picture-in-picture` (preserving `play-local`, `play-stream`, and `seek`),
  and omits `video/v1` altogether if an older runtime does not know the
  capability.
- When `AllowPictureInPicture` is enabled on `video.Player`, the host opted in,
  and the player is in a playable state (`ready`, `playing`, or `paused`), the
  player shows an accessible **Picture-in-picture** button. Entering PiP clamps
  the video aspect ratio to Android's valid `[100/239, 239/100]` range (falling
  back to `16:9` when dimensions are unknown), catches runtime PiP entry
  exceptions safely, hides activity and player chrome while in PiP, keeps
  playback running across `onPause` while in PiP, pauses and releases audio
  focus on `onStop` or teardown, enforces a single active attached PiP owner,
  and emits `PlaybackEvent` transitions with `pictureInPicture: true`/`false`
  to its listener.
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

## Native iOS (UIKit) adapter

`render/ios/GofastrVideo.swift` implements foreground playback using standard
Apple `AVKit` (`AVPlayerViewController`) and `AVFoundation` (`AVPlayer`,
`AVPlayerItem`, `AVAudioSession`) APIs with no external dependencies.

- `MobileHost` advertises `video/v1` as `available` with operations
  `play-local`, `play-stream`, and `seek`. Picture-in-Picture is not advertised
  on UIKit (`allowsPictureInPicturePlayback = false`,
  `canStartPictureInPictureAutomaticallyFromInline = false`), so Go gracefully
  strips `allowPictureInPicture` on the wire for inline playback.
  `MobileHelloNegotiation` drops `video/v1` on legacy runtimes that do not know
  the capability or reject its operations.
- `AVPlayerViewController` is embedded as a child view controller of
  `NativeScreenController` with `showsPlaybackControls = true`,
  `updatesNowPlayingInfoCenter = false` (preventing private media metadata from
  leaking to the Lock Screen / Control Center), and VoiceOver accessibility
  labels derived from `PosterLabel`, `Title`, or `"Video player"`.
- `MobileVideoValidation` re-validates every source on iOS: streams must use
  `https://` without credentials, userinfo, whitespace, or backslashes, and
  local paths are checked segment-by-segment with POSIX `lstat`/`realpath`
  inside the app’s private data directory (`Application Support/app`) so `..`,
  escaping symlinks, dangling symlinks, directories, and unreadable files are
  rejected without exposing raw paths or OS error messages.
- Foreground-only lifecycle: playback activates `AVAudioSession` (`.playback` /
  `.moviePlayback`) only while visible and playing, and pauses and deactivates
  the audio session on screen disappearance (except during the player’s own
  fullscreen transition), modal presentation, audio interruption, headphone
  unplug (`oldDeviceUnavailable`), app backgrounding/deactivation, screen
  navigation, protected-screen retirement, or disposal.
- Same-source refreshes (`render-media` / `render-screen`) preserve playback
  position and user mute changes unless the Go model’s `Muted` value changes.
  Source swaps and disposal advance a generation counter to fence late KVO and
  `NotificationCenter` callbacks.

## Verification status

- Go contract, protocol negotiation, and runtime operation-gating unit tests
  (including UIKit negotiation and `CapabilityMatrix` checks) pass with
  `GOWORK=off`.
- Controlled JVM fixture tests compile unmodified
  `render/android/VideoPlayer.java` and the `GofastrActivity.java` video
  mount/lifecycle/PiP wiring against stubbed Android media/view classes,
  round-trip real Go-marshaled JSON (including `allowPictureInPicture` and
  `pictureInPicture: true`/`false` `PlaybackEvent` validation), and verify local
  sandbox and symlink rejection, HTTPS stream validation, foreground-only
  playback, same-source position and mute preservation with `render-media`
  replies, cleanup on invalid updates, bounded seek clamping, audio focus on
  API 24, 25, 26, and 34, late completion after suspension, surface recreation,
  PiP availability gating, aspect-ratio clamping, `onPause` playback
  preservation during PiP, `onStop`/dismiss/dispose teardown, detached/retired/
  modal/protected-player rejection, exception safety, and selective legacy
  `hello` downgrade.
- Executable macOS Swift tests (`TestVideoPlayerSwiftContracts` and
  `TestVideoPlayerUIKitRuntime`) verify real Go-marshaled `video.Player`
  decoding, `PlaybackEvent` round-trip validation, POSIX local-path and symlink
  sandbox enforcement, HTTPS stream validation, state-machine generation
  fencing, audio-session lifecycle, legacy `hello` downgrade, and Mac Catalyst
  `AVPlayerViewController` child containment, accessibility labels, and screen
  lifecycle teardown in macOS CI.
- `TestAndroidVideoPictureInPictureCompilesAgainstSDK` and
  `TestNativeAndroidCompilesAgainstSDKAndGeneratedBindings` compiled
  `VideoPlayer`, `VideoPlayer$Api26`, `VideoPlayer$PictureInPictureHost`, and
  `GofastrActivity` against Android SDK `android-36` and generated Go bindings;
  CI has no Android SDK job, so SDK compilation is **NOT RUN** in CI.
- Physical-device hardware decode, iOS/Android playback, live PiP window
  interaction, audio-route/interruption behavior, VoiceOver/TalkBack runtime
  checks, and `scripts/android_smoke.py --services`: **NOT RUN**
  (`Pending real-device check`).

