# Foreground speech

[Native Android](android.md#speech) and UIKit support `text-to-speech/v1` and
`speech-recognition/v1` through `device/speech`. Win32 and Windows GPU support
`text-to-speech/v1` (`speech.Speak`) when a SAPI5 voice is available. Return a
`nativeui.ServiceRequest` from an explicit action and register a
`nativeui.ServiceRespond` for its ID.

```go
nativeui.ServiceRequest{ID: "speech", Speech: &speech.Request{
    Operation: speech.Speak, Text: "Welcome", Language: "en-US", Policy: speech.Default,
}}
```

Use `speech.Recognize` with no input text to dictate one utterance. An empty
language tag uses the platform default. A completed dictation result carries a
nonblank `Transcript` of up to 4000 UTF-8 bytes. Synthesis accepts text of the
same size and returns no transcript. Handle `denied`, `cancelled`, `unsupported`
and `failed` as terminal outcomes. WebView does not expose these services.

## Processing policy

Use the same `Policy` on `speech.Recognize` and `speech.Speak`:

```go
nativeui.ServiceRequest{ID: "dictation", Speech: &speech.Request{
    Operation: speech.Recognize, Language: "en-US", Policy: speech.RequireOnDevice,
}}
```

- Omitting `Policy` preserves the previous behavior. UIKit returns
  `unsupported`. Android and Windows keep their existing provider paths.
- `speech.Default` (`default`) explicitly selects the platform provider.
  The default recognizer may transmit audio and a synthesis engine may send
  text to its service. A successful result does not prove offline processing.
- `speech.PreferOnDevice` (`preferOnDevice`): try to select a local provider
  first. This **authorizes fallback** to the normal, possibly networked path
  if local selection fails before capture or playback. Do not use this for
  confidential input. Once started, an utterance is never replayed elsewhere.
- `speech.RequireOnDevice` (`requireOnDevice`): use only an enforceable local
  route. A missing provider or unavailable local language or voice returns
  `nativeui.EffectUnsupported`, not a retry. Renderers that cannot enforce
  policy, including older mobile hosts and Windows, refuse admission with
  `unsupported` before dispatch. Only an admitted `complete` reply carries
  the required-local speech request. Permission denial is still `denied`.

### Check availability without speaking or recording

```go
nativeui.ServiceRequest{ID: "check", Speech: &speech.Request{
    Operation: speech.RecognitionStatus, Language: "en-US",
}}
```

Use `speech.SynthesisStatus` for voices. Neither check accepts text or policy,
prompts for permission, nor starts audio. Both are exposed by
`nativeui.CapabilitySpeechPolicy` (`speech-policy/v1`) even when dictation
isn't configured. This capability means the adapter understands the policy,
not that any local provider is installed. On completion, read
`ServiceResult.SpeechCapabilities`:

- `Configured` reports build wiring independently of `Microphone` and
  `Recognition` permission. `notRequired` means no such permission is needed.
  UIKit distinguishes `undetermined`, `denied` and `granted`; Android reports
  `granted` or `notGranted` without guessing whether a prompt has appeared.
- `Provider` identifies the platform API inspected. `ProviderAvailable` is
  its current availability, not authorization. `Language` and `OnDevice`
  describe the requested language (or default): `available`, `unavailable`
  or `unknown`. Only use `OnDevice` to guide the UI. Enforce privacy on
  the actual request because providers and assets can change.
- `SupportedLanguages` contains provider-reported tags, not a download list.
  `InstalledOnDeviceLanguages` lists known installed local assets where
  reported. Lists are bounded to 512 entries each, may be incomplete, and
  may include provider-specific variants. Empty does not prove no support.

## UIKit

UIKit requires a `speech-policy/v1` host and an explicit policy to speak
or recognize. Omitted policy returns `unsupported` before any permission
prompt. Status checks always omit the policy. Older UIKit hosts remain
unsupported even if they advertise `speak`.
UIKit advertises `speak` and adds `recognize` when both microphone and speech
recognition purpose strings are configured (`--microphone-usage` and
`--speech-usage` with `--renderer native`). Dictation needs both permissions.
Apple's default speech service may process audio online. Local recognition
checks the requested locale, `isAvailable` and `supportsOnDeviceRecognition`,
then sets `requiresOnDeviceRecognition` on the audio request. System dictation
assets for that locale must be installed. `supportedLocales()` is not an
inventory of installed assets. A missing-asset error does not restart capture.

AVSpeechSynthesizer may expose third-party voices. AVSpeechSynthesisVoice
traits and quality do not provide a general offline guarantee. The local
path pins only the system's named Alex voice when installed and matching
`en-US`. Other voices remain usable with the default policy, but their
locality is `unknown`; required-local synthesis refuses them. Synthesis
never requests microphone or speech recognition access.

## Android

Build with `--microphone-usage` for recognition. Native builds can discover
recognizers and query status without microphone permission. A supported
language with a missing local model reports `Language=available` and
`OnDevice=unavailable`. An unsupported language reports both as
`unavailable`. The normal Android
SpeechRecognizer may use a remote service. `EXTRA_PREFER_OFFLINE` alone
is only a hint. The local path uses the dedicated on-device recognizer on
API 31+ and sets the hint. API 33+ can query that recognizer's language
inventory before listening. A supported or pending download is not an
installed model. If no dedicated recognizer exists, status inspects the
default service instead. On API 31–32 or when inventory is unavailable,
local language support is unknown until the dedicated recognizer runs;
language errors settle as `unsupported` without retry. Below API 31,
required-local dictation is unsupported.

TextToSpeech runs through the installed engine. Local selection requires a
matching voice that reports no network requirement and isn't marked as
needing download. The adapter checks the selected voice again before sending
text. Install voice data and recognition packs through system or provider
settings. The adapter trusts the OS and engine contracts; it does not police
provider telemetry, install models or store recordings.

## Optional bundled providers

No runtime or model ships with these services. A separate [compiled device
service](compiled-extensions.md) can own an embedded recognizer or voice
without changing the system provider. Report actual supported locales and
installed model versions separately. Check redistribution and commercial
licenses for the runtime, weights and voice data; include required notices.
Measure app size per architecture, unpacked storage, memory and update cost.
For optional downloads, disclose size and network use, obtain consent, verify
integrity, and provide private storage, replacement and deletion controls.
Missing assets must not trigger cloud inference. Document where audio, text,
transcripts and diagnostics go, their retention and any external API costs.
Local speech does not make a later network request private or free.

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
GOWORK=off go test ./device/speech ./nativeui ./render/android ./render/ios -run 'Speech|Capabilities'
```

The executable Swift checks cover capability configuration, both authorization
steps, denied access, cancellation, backgrounding, late callbacks, and Go
result validation using a mock provider. Mac Catalyst checks exercise UIKit
status requests, the recognition request flag and rejection of an unverified
voice. Java checks run the adapter against controlled providers. Mobile UI,
microphone, audible playback and offline-asset hardware checks are **NOT RUN**.
