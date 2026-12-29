# Developer workflow

GoFastr Native now provides an app generator, toolchain diagnostics, an edit
loop, a component gallery, inspection and tracing, and release packaging.
The framework remains experimental. Build success does not establish device
or store readiness.

## Commands

Run these from this repository. Generated apps pin the CLI as a Go tool and
use `go tool gofastr-native` instead of `go run ./cmd/gofastr-native`.

| Task | Command or guide |
| --- | --- |
| Check Android prerequisites | `go run ./cmd/gofastr-native doctor --platform android` |
| Create an app in a new directory | `go run ./cmd/gofastr-native init --out ../hello` |
| Watch Go changes without a device | `go run ./cmd/gofastr-native dev --platform go --renderer native --pkg ./examples/starter/starter --test` |
| Preview in a browser with live reload | `go run ./cmd/gofastr-native preview --pkg ./examples/starter/starter` ([details](#preview-in-a-browser)) |
| Rebuild and restart on Android | [Emulator](getting-started.md#check-the-toolchain) or [physical phone](#develop-on-an-android-phone) |
| Try controls in Chromium | `go run ./examples/gallery/cmd/gallery-sim --platform android` |
| Inspect synthetic renderer support | `go run ./cmd/gofastr-native inspect --pkg ./examples/gallery/gallerynative --profile all` |
| Enable native runtime traces | [Debugging](debugging.md#turning-it-on-in-an-app-build) |
| Sign and package releases | [Release builds](release.md) |

`init` refuses an existing output directory and rolls back incomplete file
writes. When run from a checkout, it uses that checkout through `replace`;
`--native` can select a published version instead. See
[getting started](getting-started.md) for module setup and recovery when
dependency resolution fails.

`doctor` reports missing prerequisites and prints fixes without installing
them or changing the app's module manifests. Listing Android devices is
opt-in through `--devices` because it starts the adb server. The
`android-device` target always checks for an attached phone.

`dev` polls local packages and embedded assets, combines rapid saves into
one rebuild, and leaves the installed app alone after a compile failure.
It rebuilds and restarts rather than hot reloading. Saved data persists;
background checkpointing is best effort, so edits newer than the last
completed checkpoint can be lost. Navigation is not preserved reliably.
Uncertain installs are reported without retrying, uninstalling or clearing data.

The [gallery](component-gallery.md) demonstrates supported screen contracts.
The browser version uses Chromium with intercepted requests and no app HTTP
listener. It does not establish native UIKit or Android behavior.

`inspect` executes app code against temporary data and is not a sandbox. Its
reports suppress app content and use opaque screen IDs. Registered route
patterns require an opt-in `InspectApp` export. Tracing is disabled by default;
apps must supply an observer hook for `--debug-trace` to produce events.

## Preview in a browser

`preview` serves the app's pages through the WebView renderer on
`http://127.0.0.1:<port>/__gofastr/preview` and reloads the open page after
each change. `dev --platform preview` runs the same command.

```sh
go run ./cmd/gofastr-native preview --pkg ./examples/starter/starter
go run ./cmd/gofastr-native preview --pkg ./examples/notes/notesmobile --frame pixel --appearance dark --port 8790
```

`--pkg` takes either kind of bind package:

- a WebView package exporting `Start(dataDir, origin string) error`,
  `Stop`, `Open` and `Bridge`, such as `examples/notes/notesmobile`;
- a native package exporting `Start(dataDir string) error`, `Stop` and
  `InspectApp() *nativeui.App`. `InspectApp` may sit behind the
  `gofastr_inspect` build tag, which `preview` sets. Apps from `init`
  include it in `<package>/inspect.go`; gomobile never binds it. Its screens
  are drawn by the WebView renderer with the `--style ios` or `android`
  presentation.

The page puts the app in a same-origin frame. The toolbar picks an iPhone
(393 × 852), Pixel (412 × 915) or full-window frame, edits the top and
bottom safe areas, and switches between system, light and dark appearance
by setting `data-color-scheme` on the app's root element. A phone frame
taller or wider than the window is drawn smaller, down to 40%, so the
bottom of the app (tab bar, composer, menus) is on screen; the page inside
keeps the frame's size in CSS pixels. `--frame`,
`--appearance`, `--safe-top` and `--safe-bottom` set the starting values.
The frame draws the safe areas around the page; `env(safe-area-inset-*)`
still reads 0 inside it.

The app runs in its own process, built from a generated main package with
`go build -overlay` (nothing is written to the app's source tree). Its data
stays in `<out>/data` (default `dist/preview/data`) across rebuilds. The
preview watches the same files as `dev`: the local packages `--pkg` imports
and their embedded files, skipping hidden directories such as `.git` and
`.gofastr-native`, `dist`, `node_modules`, `vendor`, `testdata` and the
output directory. Rapid saves are combined into one rebuild.

After a successful build the old process stops, the new one starts, and
open pages reload at the route they were on. The app restarts with fresh
in-memory state. When `go build` fails, the running app keeps serving and
the page shows the compiler output over it as text; the next successful
build removes it. Ctrl+C or SIGTERM stops the app process and the server.
The app process also exits when its standard input closes, so it does not
outlive a preview that is killed.

The preview answers only its own endpoints under `/__gofastr/`
(`preview`, `preview.js`, `preview.css`, `events`, `status` and `bridge`).
Every other path, including the app's runtime scripts and component styles
under `/__gofastr/`, goes to the app.

Security: the server binds 127.0.0.1 only and refuses any `Host` other
than `127.0.0.1:<port>` (a `localhost` GET is redirected), which blocks DNS
rebinding. The event stream and the bridge relay refuse other `Origin`
values and cross-site `Sec-Fetch-Site` requests; the bridge requires
`Origin`. State-changing app requests from another origin are refused. The
app's `frame-ancestors 'none'` and `X-Frame-Options: DENY` become `'self'`
and `SAMEORIGIN` so the shell can frame it, and `Strict-Transport-Security`
is dropped. The shell's own policy allows only same-origin scripts and
styles.

It is a browser preview, not WKWebView, Android WebView, UIKit or Android
Views. Native-only services, extensions' native adapters and device
hardware are unavailable, and native `view/v1` rendering can differ.

## Build caching

Every iOS, Android and macOS build needs gomobile and gobind. The CLI keeps
them in a per-user cache (`gofastr-native/tools` under the user cache
directory) keyed by the Go version, `GOOS`, `GOARCH`, `GOFLAGS`,
`GOEXPERIMENT`, `CGO_ENABLED`, and the version and checksum of every module
the two commands import. A build with the same key copies them into
`<out>/work/bin` instead of building them; a new key builds and stores a
new entry. A `golang.org/x/mobile` replaced by a local directory has no
checksum, so the tools are rebuilt every time, as before. Set
`GOFASTR_NATIVE_TOOL_CACHE` to another directory, or to `off` to build the
tools into `<out>/work/bin` on every build.

Generated and copied host sources (Swift, Java, `Info.plist`,
`AndroidManifest.xml`, entitlements, the WebView service adapters and the
extension catalogs) are compared with what is on disk and rewritten only
when their bytes differ, so unchanged files keep their modification times.
After copying, files that no longer belong in `work/ios/renderer`,
`work/ios/host` or the Android `src`, `renderer`, `health`, `webview` and
`extension-N` directories are removed, for example after removing an
extension or changing the application ID. The build still compiles every
host source with `swiftc` or `javac` and clears the Android class and dex
output; there is no Xcode project or Gradle build to keep incremental
state.

### Preview and cache checks

Checked on macOS on December 15, 2026, with Go 1.27.4 and Xcode 27.2.

| Check | Result |
| --- | --- |
| `preview` of `examples/starter/starter` (native, `InspectApp`) and `examples/notes/notesmobile` (WebView) | PASS, pages served through the frame; bridge requests from the framed page answered 200 |
| Headless Chromium: frame, safe areas, light and dark appearance, build-error panel | PASS; compiler output containing `</pre><script>` displayed as text, no element created |
| Starter edit to reload, build and restart only | 1.4 to 2.8 seconds, plus the 500 ms poll and 400 ms settle |
| Failed build keeps the previous app; the next fix recovers | PASS |
| SIGTERM stops the app process and server; `kill -9` of the CLI ends the app process through closed stdin | PASS |
| Two `build --platform ios-sim` runs of the starter | PASS; the second reused the cached tools and rewrote 0 of 54 Swift sources |
| Android builds with the tool cache, Windows and Linux previews, Safari and Firefox | NOT RUN |

With a warm Go build cache, building gomobile and gobind takes 0.2 to
0.5 seconds, so the tool cache saves little per build; it saves more when
the Go build cache is cold. A simulator build of the starter took about
70 seconds either way, most of it `gomobile bind` and `swiftc`.

## Develop on an Android phone

[Connect the phone](running-on-devices.md#run-on-your-android-phone) with a
USB data cable and accept the debugging prompt, or pair and connect over
Wi-Fi with Wireless debugging. Check the connection and start the loop with

```sh
go run ./cmd/gofastr-native doctor --platform android-device
go run ./cmd/gofastr-native dev --platform android-device --renderer native --pkg ./examples/starter/starter --logs
```

With several ready phones or connections, add `--device` and the exact serial
from `adb devices`. This can be a USB serial, an address such as
`192.168.1.20:37099`, or an mDNS name such as
`adb-R58M456-AbCd._adb-tls-connect._tcp`. The loop pins that serial and
checks only that device. If `getprop` fails, times out or returns an
incomplete reply, the loop skips the install on USB and wireless connections.
Add `--dry-run` to preview a rebuild without contacting the phone.

After the first launch, save a Go change. Once the new APK builds, `dev`
sends the phone to Home and waits 1.5 seconds for a best-effort editor
checkpoint. It checks the connection again, installs the APK in place with
`adb install -r` and launches the app at its root screen. Use
`--no-checkpoint` to skip Home and the wait. Keep the same app ID and
`--out` directory when switching between `run` and `dev` so both can use
the same debug key. Both default to `dist/mobile/android-device`.

- `--logs` streams logcat entries tagged `gofastr-native`, `GoLog` or
  `chromium` from the pinned serial. Other apps can use these tags too.
- `--screenshot phone.png --wait 2s` replaces the PNG after each launch
  only if the new capture decodes completely.
  The default delay is eight seconds. The image captures the whole screen.
- If the phone disconnects, reconnect it and accept any debugging prompt.
  Check `adb devices` and save another change. If the wireless port or serial
  changed, restart `dev` with the new `--device`. Press Ctrl+C to stop.
- For `INSTALL_FAILED_UPDATE_INCOMPATIBLE`, restore the original signing key
  or choose another `--id`. Uninstalling deletes app data. See
  [Android install troubleshooting](running-on-devices.md#troubleshooting-android-installs).

Physical phone acceptance over USB and Wireless debugging, draft recovery
and measured save-to-relaunch times are **NOT RUN**.

## Validation record

Checked on Windows on November 6, 2026, using Go 1.27.3, JDK 17 and Android
SDK 36. Hardware and macOS checks below remain separate.

| Check | Result |
| --- | --- |
| Full Go suite, `go test -p 2 -count=1 ./...` | PASS, 34 packages with tests |
| Final CLI package after integration guards | PASS |
| `go vet ./...` | PASS |
| WebView JavaScript tests | PASS, 144 tests |
| Trace-enabled runtime, gallery and Notes tests | PASS |
| Inspection content redaction, app-output suppression and module immutability | PASS |
| Fresh app creation, normal dependency resolution, tests, vet and pinned CLI | PASS |
| Generated starter Android APK | PASS, x86_64 debug build |
| Gallery Android APK with tracing | PASS, x86_64 debug build |
| Android signing fixtures and artifact verification with the real SDK | PASS |
| iOS profile, entitlement and IPA logic using synthetic fixtures | PASS, no Mac execution |

The first full run exposed two test synchronization issues. Startup timeout
can occur before a worker starts, and Chromium can replace a JavaScript
context during navigation. Tests now check actual worker startup and joined
shutdown, and retry only the read-only readiness observation after that
specific context replacement. Focused checks passed 30 and 3 repeated runs
respectively, followed by a passing full suite.

Local evidence is in `dist/dx-acceptance/report.json`, with logs and APK hashes.
`dist/` is ignored; those generated artifacts are not part of the repository.
Reproduce the automated checks with:

```sh
go test -p 2 -count=1 ./...
go vet ./...
node --test render/webview/*.test.cjs
go test -tags gofastr_debugtrace ./nativeui/... ./examples/gallery/... ./examples/notes/notesnative
```

## Fresh native starter acceptance

Checked on macOS on December 9, 2026, using Go 1.27.4, Xcode 27.2,
JDK 21, Android SDK 35 and NDK 27.2.12479018. A new app was generated
outside the repository with the CLI from this checkout. Its generated
`replace` directive and pinned `go tool gofastr-native` kept both builds
on the same source; no installed CLI or existing example app was used.
Every Go command below ran with `GOWORK=off`.

| Check | Result |
| --- | --- |
| Fresh `init`, dependency resolution, `go test ./...`, `go vet ./...` | PASS |
| `build --platform ios-sim --renderer native` | PASS, ad hoc signed arm64 host; signature verification passed |
| Install and launch on iPhone 17 Pro simulator, iOS 26.5 | PASS, named root screen and empty-state message visible |
| `build --platform android-emu --renderer native` | PASS, debug APK containing arm64-v8a and x86_64; signature verification passed |
| Install and launch on Android 15/API 35 emulator | PASS, arm64-v8a runtime, named root screen and empty-state message visible |
| Create, save and relaunch on both platforms | PASS, title `Scaffold verification` and body `Fresh scaffold native smoke test` remained visible after process restart |
| Physical devices, release distribution, screen-reader listening | NOT RUN |

The iOS compiler emitted warnings about implicit strong captures and
deprecated Keychain authentication UI constants. These did not prevent
compilation, signing, installation or launch; the build was not warning-free.
Accessibility-tree inspection supported the UI smoke check, but does not
establish VoiceOver or TalkBack listening acceptance.

### Reproduce from a checkout

Use a disposable directory and a distinct application ID to keep existing
apps and their data separate:

```sh
export GOWORK=off
scaffold_check="$(mktemp -d)"
go run ./cmd/gofastr-native init --out "$scaffold_check/freshstarter" \
  --module example.com/freshstarter --package freshstarter \
  --id dev.gofastr.scaffoldverify20261209 --name 'Fresh Starter'
cd "$scaffold_check/freshstarter"
go test ./...
go vet ./...
go tool gofastr-native build --platform ios-sim --renderer native \
  --pkg ./freshstarter --id dev.gofastr.scaffoldverify20261209 \
  --name 'Fresh Starter' --out "$scaffold_check/ios"
go tool gofastr-native build --platform android-emu --renderer native \
  --pkg ./freshstarter --id dev.gofastr.scaffoldverify20261209 \
  --name 'Fresh Starter' --out "$scaffold_check/android"
```

Set `IOS_SIMULATOR_UDID` and `ANDROID_EMULATOR_SERIAL` to the intended
booted targets, and `ANDROID_HOME` to the SDK directory. Install the
artifacts separately from launch:

```sh
xcrun simctl install "$IOS_SIMULATOR_UDID" "$scaffold_check/ios/Freshstarter.app"
"$ANDROID_HOME/platform-tools/adb" -s "$ANDROID_EMULATOR_SERIAL" \
  install "$scaffold_check/android/Freshstarter.apk"
```

Launch **Fresh Starter** on each target. Confirm the empty-state message,
tap **New item**, enter the title and body above, and tap **Save**. Terminate
and relaunch the app, then confirm both values remain in its list. Record
the observations before uninstalling only the verification app and removing
the disposable directory. A simulator launch does not establish hardware,
signing-profile or store acceptance.

Next time, preserve the generated app's checkout replacement, use its pinned
CLI, and pass `--renderer native` explicitly: the build default is WebView,
while the generated bind package exports the native contract.

## Remaining acceptance gates

- Android install and launch of gallery and release builds;
  dev-loop lifecycle and draft recovery on an emulator; ARM64 phone launch,
  including `run` and `dev` with `--platform android-device`.
- Full AAB build and validation with an owner-supplied bundletool, then Play
  delivery checks. The CLI does not download bundletool or publish builds.
- iOS gallery and release runtime acceptance, physical-device builds,
  real provisioning and signing,
  devicectl installation, and IPA runtime acceptance.
- iPhone share extension, widget and private Keychain isolation acceptance.
- Race-detector runs. The Windows validation used `CGO_ENABLED=0`.

The iOS packaging path supports development and ad hoc profiles. App Store
and enterprise profiles are refused. See [release builds](release.md) and
[iOS device acceptance](ios-device-acceptance.md) before distributing a build.
