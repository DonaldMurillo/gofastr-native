# Foreground speech

Native iOS, [Android](android.md#speech), and Windows desktop renderers
(Win32 and Windows GPU) support foreground speech through `device/speech`.
iOS and Android support `text-to-speech/v1` and `speech-recognition/v1`;
Windows Win32 and Windows GPU support `text-to-speech/v1` (`speech.Speak`)
only and leave `speech-recognition/v1` unadvertised. Return a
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

Synthesis is available with no build flags and uses no microphone permission.
For dictation, build with both `--microphone-usage` and `--speech-usage`.
Custom apps embedding UIKit supply nonblank `NSMicrophoneUsageDescription` and
`NSSpeechRecognitionUsageDescription` values in the app target's Info.plist.
The capability reports configuration without prompting or implying that
permission has been granted. UIKit advertises the `speak` operation and adds
`recognize` when both purposes are configured. An explicit Dictate action checks
or requests microphone and speech recognition access before starting capture. A
missing purpose string returns `unsupported`, while denied or restricted
access returns `denied`.

The speech sheet offers Cancel. During dictation, Done ends input early. Input
also ends after a pause in partial results or 30 seconds of capture. Only the
provider's final transcription reaches Go. The adapter streams audio to
Apple's speech framework, which may process it online. The app stops the
microphone or synthesizer on cancellation, interruption, or backgrounding,
and dismisses the sheet before delivering the outcome.

## Windows (Win32 and GPU)

The Windows Win32 (`render/windows`) and Windows GPU (`render/desktop`)
renderers implement `text-to-speech/v1` with the `speak` operation through
pure-Go Windows SAPI5 COM (`ISpVoice`). `speech-recognition/v1`
(`speech.Recognize`) is not advertised or admitted on Windows.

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
  immediately purges SAPI5 playback with `SPF_PURGEBEFORESPEAK`. Stale
  completions from inactive screens settle as `cancelled` without disturbing
  the current screen, draft, selection, or focus.

Portable Go tests cover request validation, flag sanitization, cancellation and
purge behavior, voice language matching, runtime admission, controller
ownership, and GPU dispatch. Windows-only tests cover the real SAPI5 COM probe
under STA and MTA apartments and controlled Win32 dispatch and close
cancellation. Audible speaker playback and screen-reader coexistence checks are
**NOT RUN**.

## Example and checks

The speech demo uses the same Go dispatch and response handlers on both native
renderers. Use Speak for synthesis and Dictate for the authorization flow.

```sh
GOWORK=off go run ./cmd/gofastr-native run --platform ios-sim --renderer native \
  --pkg ./examples/speech/speechnative \
  --microphone-usage 'Capture an utterance when you tap Dictate.' \
  --speech-usage 'Transcribe the utterance you dictate.' \
  --out dist/mobile/speech-ios
GOWORK=off go test ./render/ios -run TestDeviceSnapshotsAndSpeechSwiftContract
```

The executable Swift checks cover capability configuration, both authorization
steps, denied access, cancellation, backgrounding, late callbacks, and Go
result validation using a mock provider. iOS simulator and physical-device
acceptance are **NOT RUN**.
