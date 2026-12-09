# Foreground speech

Native iOS and [Android](android.md#speech) support `text-to-speech/v1` and
`speech-recognition/v1`. Return a `nativeui.ServiceRequest` from an explicit
action and register a `nativeui.ServiceRespond` for its ID.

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
