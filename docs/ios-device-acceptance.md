# iPhone readiness and manual acceptance

**Development builds passed on a physical iPhone.** Gallery and Notes
installed and launched. The [owner-operated acceptance matrix](#repeatable-owner-operated-acceptance-matrix)
remains **NOT RUN** for both UIKit and WebView.

## Physical iPhone results — December 12, 2026

The run used `main` at `4a6ae08d` (`v0.4.0`) with `GOWORK=off` for
[#44](https://github.com/DonaldMurillo/gofastr-native/issues/44) and
[#32](https://github.com/DonaldMurillo/gofastr-native/issues/32).

- The iPhone 18 Pro Max ran iOS 27.2.1 (24B156). The paired phone
  connected wirelessly through CoreDevice with Developer Mode enabled.
- The Mac ran macOS 27.2.1 (26B131) with Xcode 27.2 (27B52) and the
  iPhoneOS 27.2 SDK.
- Xcode managed the wildcard development profile. Its 365-day validity
  was consistent with a paid Apple Developer team.

`doctor --platform ios-device` exited 1 without `--app` as expected.
With the phone unlocked, `xcrun devicectl device info details --device <id>`
opened the tunnel and made DDI services available. Doctor then exited 0
with `--app` for each signed app.

| Device build gate | Status | Evidence or reason |
| --- | --- | --- |
| `build --platform ios-device` on a Mac with a real development profile | PASS | Gallery and Notes both built and signed. |
| `codesign --verify --deep --strict` and entitlement equality on the signed app | PASS | Both signatures verified. Each app's signed entitlements matched its generated entitlements. |
| Ad hoc `--profile release` IPA installed on a registered iPhone | NOT RUN | No ad hoc provisioning profile was available. |
| `run --platform ios-device` install, launch, and UNKNOWN-outcome handling | PASS | Both apps launched on the phone. A separate test simulated a missing JSON report and returned UNKNOWN. |
| Share extension and widget through the app-group container on device | NOT RUN | No extension or app-group profiles were available. |
| Keychain isolation between the app and an extension | NOT RUN | No extension or app-group profiles were available to test access to the app's private item. |
| Free Apple ID Personal Team signing | NOT RUN | No Personal Team profile was available. |
| Independent app launch with the phone unplugged and offline | NOT RUN | The Mac initiated all launches over wireless CoreDevice. |

`run` installed and launched Gallery 1.0.0. Repeating the command with the
same disposable bundle ID updated Gallery in place to 1.0.1 and launched
the new version. Notes 1.0.0 also installed and launched. There were no
matching crash logs for the three launches.

| Tool invocation | Status | Evidence |
| --- | --- | --- |
| `codesign --generate-entitlement-der --timestamp=none` | PASS | Exit 0. |
| `xcrun devicectl device install app --json-output` | PASS | Exit 0. The JSON report used schema version 5 with `info.outcome` set to `"success"` and a `result.installedApplications[]` array. |

## Read-only readiness gate

From this repository, substitute the path to an **existing owner-authorized signed
device-test build**. `--app` never builds, replaces or signs it.

```sh
go run ./cmd/gofastr-native doctor --platform ios-device --dry-run
go run ./cmd/gofastr-native doctor --platform ios-device \
  --app /absolute/path/to/ExistingTest.app \
  --pkg ./examples/notes/notesnative \
  --require camera,microphone,notifications,extensions \
  --url-scheme your-test-app-scheme
```

Use the existing build's exact scheme. Run without `go run ./cmd/gofastr-native`
when using the installed `gofastr-native` binary. Normal readiness exits **1**
when a required check fails, **2** for invalid options, **0** when selected checks
pass. A successful dry run exits 0 but labels every readiness/acceptance step
**NOT RUN**. It does not execute commands or create temporary reports.

The actual gate only reads:

- Selected full Xcode/version, `iphoneos` SDK and Swift tool paths.
- `xcrun devicectl list devices`'s supported JSON report, with a 15-second timeout.
  The report is a private temporary file outside the checkout, removed afterward;
  no table-text scraping or `/dev/stdout` JSON workaround is used. Default
  selection requires a physical iPhone with paired/connected CoreDevice state,
  Developer Mode enabled and DDI services available. `--device` can select an
  exact CoreDevice identifier or UDID (including an authorized iPad), never a
  fuzzy name. Unknown/unavailable states fail closed. Xcode 27 adds a
  `properties` block and marks the older `*Properties` blocks deprecated;
  each field is read from `properties` first and from the older blocks
  otherwise, so Xcode 15 through 27 reports read the same. DDI availability
  is only in the older `deviceProperties`. A phone that no tool is using
  reports its tunnel as disconnected and DDI as unavailable, so this gate
  fails for it until something opens the tunnel, for example `xcrun
  devicectl device info details --device <id>` with the phone unlocked.
- Bounded existing `Info.plist`, physical `iPhoneOS` platform and an arm64
  Mach-O executable, existing `codesign --verify --deep --strict`, and a
  non-ad-hoc team signature. Existing provisioning is decoded with `security
  cms -D -i`; expiration, app/team identity and the usable device allowlist must
  match. A simulator/ad-hoc signature is not device readiness. This gate targets
  development/ad-hoc device testing with an embedded profile, not App Store or
  enterprise distribution certification.
- Declared camera/microphone purpose strings. They become mandatory only when
  listed in `--require`; the command above opts in explicitly. These strings do
  not prove actual OS authorization or a working capture session.
- An exact expected `CFBundleURLSchemes` entry when `--url-scheme` is supplied.
  `--require notifications` requires that flag. iOS notifications do not use a
  fabricated notification-purpose Info.plist key; delivery, authorization and
  reminder tap routing remain manual **NOT RUN** gates.
- Static compiled manifest/asset/collision checks when `--pkg` is supplied.
  `--require extensions` requires a nonempty valid compiled graph. This cannot
  prove that the existing `.app` was built from that graph, selects all expected
  definitions, or exposes their runtime capabilities. Verify provenance and
  explicit per-app registration separately.

Doctor never changes signing/provisioning, connects/pairs/unlocks devices,
enables Developer Mode, mounts developer images, requests/resets permission,
schedules notifications or installs/uninstalls/launches an app. Any owner setup
must happen separately on a dedicated authorized test device. Readiness is not
an installation guarantee, app version/OS compatibility certification or hardware
acceptance; it always prints the outstanding manual gates.

Useful independent **read-only** commands:

```sh
xcode-select -p
xcodebuild -version
xcrun --sdk iphoneos --show-sdk-path
xcrun devicectl list devices
codesign --verify --deep --strict /absolute/path/to/ExistingTest.app
codesign -d --verbose=4 /absolute/path/to/ExistingTest.app
plutil -p /absolute/path/to/ExistingTest.app/Info.plist
go run ./cmd/gofastr-native extension check --pkg ./examples/notes/notesnative
```

Do not use `run --platform ios-sim` as a physical-device install workflow.
`build --platform ios-device` now builds, signs and packages a device app with
the owner's identity and profiles, and `run --platform ios-device --device <id>`
installs and launches it. See [release builds](release.md#iphone---platform-ios-device).
Doctor stays read-only, and no command resets, uninstalls or pairs a device.

This checklist supplements [extension tooling](extension-tooling.md),
[compiled acquisition adapters](compiled-extensions.md) and
[rendering extensions](rendering-extensions.md).

## Repeatable owner-operated acceptance matrix

Before a run, record date, tester, dedicated device/model/OS, build revision,
bundle ID, renderer, selected extension identities, initial OS permission states,
and the exact readiness command/exit status. Use disposable test notes and an
explicitly authorized separate test bundle. Never uninstall, erase drafts,
reset permissions or replace a user's existing Notes app as test preparation.
If a required initial permission state is unavailable, mark that case BLOCKED
rather than resetting user state. Do not claim that a provider offered by the
browser is native camera acceptance.

For each case record PASS/FAIL/BLOCKED, screenshots or a tester observation,
expected/actual result, and follow-up issue.

Hands-on testing raised UX issues
[#301](https://github.com/DonaldMurillo/gofastr-native/issues/301),
[#302](https://github.com/DonaldMurillo/gofastr-native/issues/302),
[#303](https://github.com/DonaldMurillo/gofastr-native/issues/303),
[#304](https://github.com/DonaldMurillo/gofastr-native/issues/304),
[#305](https://github.com/DonaldMurillo/gofastr-native/issues/305),
[#307](https://github.com/DonaldMurillo/gofastr-native/issues/307) and
[#308](https://github.com/DonaldMurillo/gofastr-native/issues/308).
All cases below remain **NOT RUN** on both physical iPhone renderers.

| Case | Owner-operated steps and required outcome | UIKit | WebView |
| --- | --- | --- | --- |
| Camera cancel | From a disposable editor, open capture/chooser and cancel without saving; no attachment or mutation, no stuck foreground, focus/draft preserved. Cancel the capture UI, not an imaginary cancellable OS consent prompt. | NOT RUN | NOT RUN |
| Camera deny | On an authorized test install starting undetermined, choose Don't Allow (or observe existing denial). Show honest denied/unavailable feedback; no success attachment, replay, repeated automatic prompts or lost draft. | NOT RUN | NOT RUN |
| Camera success | On an authorized allowed camera, capture one image and attach once. Confirm visible preview, restart persistence, bounded JPEG output without source EXIF/GPS, export, and no duplicate submission. WebView camera offering is provider/browser-dependent; record its actual capability/fallback. | NOT RUN | NOT RUN |
| Microphone cancel | Open recorder, cancel/discard before committing (and after recording where supported). No saved recording, dangling indicator, duplicate completion or lost editor/focus state. | NOT RUN | NOT RUN |
| Microphone deny | Observe authorized first-request denial or existing denial. Explain denied/unavailable status; do not save fake audio or request permission during readiness/capability negotiation. | NOT RUN | NOT RUN |
| Microphone success | Record/stop/attach/play actual bounded audio once; interrupt/background safely, export, restart and replay. Confirm audio-session cleanup and no duplicate attachment. | NOT RUN | NOT RUN |
| Reminder permission/cancel | User initiates reminder permission/scheduling on the dedicated test app; cancel or deny safely. Do not schedule anything from doctor. Record authorization state and unsupported paths honestly. | NOT RUN | NOT RUN |
| Reminder tap | Schedule one authorized reminder on disposable content; background then tap it, repeat from terminated app. Open the exact allowed Go route/scheme and correct note once; no unsafe destination, replay or draft loss. | NOT RUN | NOT RUN |
| Share provider cancel/success | Open the actual system share/provider UI for a disposable file; cancel, then complete with an available authorized provider. Confirm accurate outcome, one-shot completion, temp-resource cleanup, no unwanted navigation and restored focus/draft. | NOT RUN | NOT RUN |
| VoiceOver | Enable through the tester's normal device workflow; traverse list/editor/media/recording/dialog controls. Verify names, order, selected state, error announcements, grouped content, focus entry/return and no inaccessible gestures. | NOT RUN | NOT RUN |
| Dynamic Type | Exercise normal through largest accessibility text sizes, both orientations and light/dark. Confirm usable actions, readable attachment names, media controls and validation with no clipped/overlapping critical UI. | NOT RUN | NOT RUN |
| Keyboard/IME | Type multiline text with software/hardware keyboards where available, marked CJK composition, emoji, selection, undo/redo, keyboard dismissal and sheet return. No duplicate/lost text, stuck inset or interrupted composition. | NOT RUN | NOT RUN |
| Restart/drafts | Create and edit disposable draft, navigate, background/foreground and relaunch normally after termination. Verify intended save/unsaved recovery, cursor/focus policy and attachment persistence; never erase user data to test recovery. | NOT RUN | NOT RUN |
| Provider interruption | Switch app/lock device or cancel during chooser/read/recording as authorized. Verify bounded cancellation, accurate unavailable/error state, no stale callbacks updating a new screen and safe retry without mutation replay. | NOT RUN | NOT RUN |

**Release acceptance remains BLOCKED** pending the outstanding device
checks and recorded manual results. Simulator runs, typechecking and
mocked commands cannot establish hardware or accessibility acceptance.

## Earlier readiness check — November 5, 2026

With Xcode 26.6 (17F113) and the iPhoneOS 26.5 SDK, doctor exited 1.
CoreDevice listed an iPhone and an iPad, both with Developer Mode disabled,
no tunnel and no DDI services. Neither device was usable. No signed app
was supplied, so signature, provisioning, purpose string and scheme checks
were **NOT RUN**.
