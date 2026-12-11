# Foreground speech

[Native Android](android.md#speech) supports `text-to-speech/v1` and
`speech-recognition/v1` through `device/speech`. Win32 and Windows GPU support
`text-to-speech/v1` (`speech.Speak`) when a SAPI5 voice is available. Return a
`nativeui.ServiceRequest` from an explicit action and register a
`nativeui.ServiceRespond` for its ID.

```go
nativeui.ServiceRequest{ID: "speech", Speech: &speech.Request{
    Operation: speech.Speak, Text: "Welcome", Language: "en-US",
}}
```

Use `speech.Recognize` with no input text to dictate one utterance. An empty
language tag uses the platform default. A completed dictation result carries a
nonblank `Transcript` of up to 4000 UTF-8 bytes. Synthesis accepts text of the
same size and returns no transcript. Handle `denied`, `cancelled`, `unsupported`
and `failed` as terminal outcomes. WebView does not expose these services.

## UIKit

UIKit advertises `speak` and adds `recognize` when both microphone and speech
recognition purpose strings are configured. The Go screen runtime refuses both
operations for the `uikit` renderer, so UIKit screens cannot use speech through
`ServiceRequest.Speech`.

## Windows (Win32 and GPU)

The Windows Win32 (`render/windows`) and Windows GPU (`render/desktop`)
renderers implement `text-to-speech/v1` with the `speak` operation through
pure-Go Windows SAPI5 COM (`ISpVoice`). `speech-recognition/v1`
(`speech.Recognize`) is not advertised or admitted on Windows.
Windows playback requires an explicit screen action. A service result handler
cannot start another utterance.

- **Availability discovery:** At startup, the window probes `ISpVoice` and its
  default voice token without prompting or speaking, handling existing STA and
  MTA COM apartments safely. If SAPI5 or a voice is unavailable,
  `text-to-speech/v1` is not advertised.
- **Plain-text synthesis:** Playback runs off the UI thread with
  `SPF_IS_NOT_XML | SPF_ASYNC`, so raw application or user text is never
  interpreted as SSML/XML or a file path.
- **Language selection:** An empty `Language` uses the default SAPI5 voice. A
  non-empty BCP 47 tag is matched best-effort against installed SAPI5 voices
  (exact language, script, and region first; then language-only or regional
  fallback within the same base language and compatible script, preferring the
  default voice on ties). If no installed voice matches, the request settles as
  `unsupported`.
- **Foreground ownership and cancellation:** One utterance runs at a time per
  window. Cancelling playback (Escape on Win32, the Cancel dialog on Windows
  GPU), navigating away, closing or covering the owning screen with a modal
  sheet, minimizing or hiding the window, closing the window, or shutting down
  cancels the worker, which purges SAPI5 playback with `SPF_PURGEBEFORESPEAK`.
  The next utterance waits for the cancelled worker to release its voice. Stale
  completions from inactive screens settle as `cancelled` without disturbing
  the current screen, draft, selection, or focus.

Portable Go tests cover request validation, flag sanitization, cancellation and
purge behavior, voice language matching, runtime admission, controller
ownership, and GPU dispatch. Windows-only tests cover the real SAPI5 COM probe
under STA and MTA apartments and controlled Win32 dispatch and close
cancellation. Audible speaker playback and screen-reader coexistence checks are
**NOT RUN**.

## Example and checks

See [the Android speech demo](android.md#speech) for a runnable screen example.
The UIKit adapter has a separate contract check with a mock provider.

```sh
GOWORK=off go test ./render/ios -run TestDeviceSnapshotsAndSpeechSwiftContract
```

The executable Swift checks cover capability configuration, both authorization
steps, denied access, cancellation, backgrounding, late callbacks, and Go
result validation using a mock provider. iOS simulator and physical-device
acceptance are **NOT RUN**.
