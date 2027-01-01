# gofastr-native

Write an app in Go and run it on iOS and Android, or on Windows, macOS
and Linux in a desktop window or a terminal.
The project is experimental and not ready for production use.

It ships two Go modules:

- **Phone and desktop apps** (`github.com/DonaldMurillo/gofastr-native`). Screens and
  actions are Go `nativeui` definitions. A bundled renderer draws them with
  UIKit, Android views or a WebView, so apps write no Swift, Java, HTML or
  CSS. Device services (contacts, files, photos, audio, notifications, secure storage,
  incoming shares, widgets, Android device and battery snapshots) are typed Go
  requests. The `gofastr-native` CLI
  builds and runs the app with the platforms' command-line tools: no Xcode
  project, no Gradle. It can also run an existing GoFastr web app inside the
  phone app's process, served over an in-memory listener with no socket.
  On desktop, choose native controls (Win32, AppKit or GTK 4), a GPU window
  or a WebView. The GPU renderer also supports custom Go views; try
  [Log Explorer](examples/logexplorer).
- **Terminal apps** (`github.com/DonaldMurillo/gofastr-native/tui`). A
  terminal UI library written from scratch on the standard library,
  `golang.org/x/sys` and `golang.org/x/image`: raw mode and input decoding, a diffing cell renderer,
  Unicode widths, layout, a retained view tree, widgets and images. See
  [`tui/README.md`](tui/README.md).

To reuse `nativeui` screens in a terminal, use the root module's
[terminal renderer](docs/tui-renderer.md). It builds on `tui/view` and
`tui/widget`, which you can also use directly without importing `nativeui`.

## Start a phone app

```sh
go run ./cmd/gofastr-native doctor --platform android-emu
go run ./cmd/gofastr-native init --out ../hello
cd ../hello
go test ./...
go tool gofastr-native dev --platform android-emu --renderer native --pkg ./hello
```

`doctor` checks the toolchain without changing anything and prints the fix
for whatever is missing. `init` creates a module with Go screens, a private
item store, durable drafts, tests, and the CLI pinned as a `go tool`. It
never writes into an existing directory. Run from this checkout, the new
`go.mod` uses it through a `replace`. Pass `--native v0.18.0` to require the
release instead. `dev` rebuilds, reinstalls and restarts the app after each
change. Use `--platform ios-sim` for the iOS simulator or
[`--platform android-device`](docs/developer-workflow.md#develop-on-an-android-phone)
to keep rebuilds on one USB or wireless phone. To offer an APK or IPA by
QR code on a trusted local network, use [`share --out`](docs/running-on-devices.md#share-builds-on-your-local-network).

See [getting started](docs/getting-started.md) and
[running on a simulator, emulator or device](docs/running-on-devices.md).
`go run ./cmd/gofastr-devices` opens a window with the devices this
computer reaches, the apps on them and the builds you made, and launches,
installs, uninstalls and reads the log of an app. Its screens are a
`nativeui` app in `cmd/gofastr-devices/devicesnative`: `go run` draws them
in the GPU window, and `build --renderer native` turns them into an app for
macOS, Windows or Linux.

## Try the terminal library

```sh
cd tui
go run ./cmd/tui-demo     # paint with the mouse; shows what the terminal supports
go run ./cmd/netmon       # the machine's network connections, refreshed live
```

## Examples

| Path | What it shows |
|---|---|
| [`examples/starter`](examples/starter) | The `init` scaffold plus a sample Go command for [iOS App Intents and Siri Shortcuts](docs/ios-app-intents.md). |
| [`examples/notes`](examples/notes) | One Notes service with phone, web, terminal and desktop presentations. The desktop editor exercises text fields, validation and draft recovery. |
| [`examples/gallery`](examples/gallery) | Screen contracts and a searchable matrix of negotiated capabilities and operations. |
| [`examples/customcomponent`](examples/customcomponent) | A standalone Go module with an interactive bar chart for UIKit and native Android. |
| [`examples/devicefeatures`](examples/devicefeatures) | Incoming shares, secure storage and widgets through their opt-in APIs, plus Android device and battery snapshots. |
| [`examples/chordharp`](examples/chordharp) | A chord harp with sound, as a terminal app and as an Android and iOS app that share one Go synthesizer. |
| [`examples/capture`](examples/capture) | UIKit foreground recording and Android video capture with GPS, camera direction, recordings and live WHIP streaming. |
| [`examples/dashcam`](examples/dashcam) | A dash cam on Android: loop recording in short files, locks on impact or by hand, and a list of locked clips. |
| [`examples/stems`](examples/stems) | A stem player for macOS (Windows builds, not yet run): per-track waveforms with a shared playhead, mute, solo, gain and seek. |
| [`examples/logexplorer`](examples/logexplorer) | A Windows and macOS log viewer that tests a paused viewport and selected record during live replay. |

See the [contributor guide](CONTRIBUTING.md) for local checks and the
[engineering roadmap](ROADMAP.md) for upcoming work.

## Layout

See [Architecture](ARCHITECTURE.md) for package boundaries, command handling
and where to add tests.

| Path | What it is |
|---|---|
| `nativeui/` | Screens and actions defined in Go, routing, and the runtime that coordinates drafts and actions. |
| `behavior/` | Editor checkpoints and draft storage that do not depend on a renderer. |
| `device/` | Typed services including files, contacts, audio and video, calendars, notifications, jobs, motion, location, Bluetooth LE, NFC, passkeys, purchases and widgets. See the [service guides](docs/README.md#device-services). |
| `extension/` | File, component and service APIs, with `arkit`, `barcode`, `blockeditor`, `camera`, `canvas`, `capture`, `car`, `geocoding`, `haptics`, `health`, `maps`, `media`, `medialibrary`, `nearby`, `offlinemaps`, `photos`, `qr`, `rtc`, `transfers`, `usb`, `wallet` and `watch`. See the [extension guides](docs/README.md#extensions-and-plugins) for platform limits. |
| `render/ios/`, `render/android/` | UIKit (Swift) and Android views (Java), compiled into the app without an Xcode project or Gradle. |
| `render/webview/` | The WebView renderer for the same definitions, with its component styles in `render/webview/mobileui`. |
| `render/desktop/` | A GoFastr desktop host for Windows, macOS and Linux with composable Go views, custom GPU drawing, and optional Windows controls. |
| `render/windows/`, `render/macos/`, `render/linux/` | Native Win32, AppKit and GTK 4 windows for `nativeui` screens. |
| `render/webview2/`, `render/webkitgtk/` | Desktop WebView hosts for Windows and Linux. macOS uses WKWebView. |
| `render/nativeframe/`, `render/tui/` | Shared screen controller and frames for Win32, GTK, GPU and terminal windows, and the terminal adapter. |
| `mobilehost/` | Runs a GoFastr app inside the phone app's process, with the native bridge (`bridge.js`). |
| `cmd/gofastr-native/` | The CLI includes `doctor`, `init`, `dev`, `build`, `run`, `share`, `inspect` and `extension`. |
| `cmd/gofastr-devices/` | The devices companion: a window over devices, installed apps and the build history, whose screens are a `nativeui` app (`devicesnative`). |
| `tui/` | The terminal UI library, a separate module. |
| `internal/` | Private file helpers, the Chromium phone simulator used by tests (`browsersim`), the integration tests that drive it (`simtest`), and the repository checks (`repocheck`, and the `release` command that checks and publishes versions). |
| `scripts/` | Coverage checks, CI helpers and platform smoke tests. |
| `docs/` | Guides, indexed in [`docs/README.md`](docs/README.md). Design notes and the project status are in [`docs/design/`](docs/design/). |

## The gofastr version

`go.mod` requires gofastr v0.103.0. The module uses gofastr's public API only:
Go's `internal/` rule goes by import path, so this repository sees exactly
what any other app sees. When it needs something the framework does not
expose, the fix goes into gofastr as a public seam, not a copy here.

| Seam | What it does here |
|---|---|
| `framework.App.Run(ctx, framework.ServicesHost())` | Runs the service-only lifecycle without a listener, HTTP server or HTTP client. |
| `framework.App.ServicesReady()` | Reports service readiness after all boot phases succeed. |
| `framework.App.Serve(net.Listener)` | Runs the WebView app's full lifecycle on the in-memory listener. |
| `framework.App.WrapServer` | Marks every request the in-memory listener serves as TLS, so the app treats the WebView's secure origin as HTTPS. |
| `window.__gofastr_transport` (core-ui runtime) | Every runtime request goes through it, so `bridge.js` can carry requests over the native message channel. |
| `framework/localapp` | Opens the data directory: SQLite DB, session secret, the installation's owner id. Shared with the desktop and service batteries. |
| `App.NoteAuthenticator` and the banner | The startup banner prints paths for a listener with no `host:port`, and the host quiets the "No auth is wired" warning. |

To work against a local gofastr checkout, copy `go.work.example` to `go.work`
and point it at the checkout. `go.work` is gitignored.

## Run the tests

Run these commands from the repository root. Make uses `GOWORK=off` and
read-only modules so checks use the versions a fresh clone resolves.

| Command | Scope |
| --- | --- |
| `make test` | Short tests for affected root-module packages, including their importers |
| `make repo-lint` | Package boundaries, release files and repository conventions |
| `make lint` | Repository checks, gofmt and go vet across all four modules |
| `make coverage` | All packages with Linux coverage floors |
| `make test-core` | Affected Linux core packages and their coverage floors |
| `make test-race` | Affected runtime, behavior, frame, audio, mobile host, file transfer and device demo race tests |
| `make test-all` | Uncached Go tests across all four modules and WebView Node tests |

[`cmd/affected`](cmd/affected) compares the working tree with
`origin/main` or `main`. Set `GOFASTR_AFFECTED_BASE` to choose a base.
Run `GOFASTR_TEST_ALL=1 make test-core test-race` for the complete Linux
core and race jobs. [CI](.github/workflows/ci.yml) also checks module
tidiness, vets cross-platform builds and runs the CLI, extensions, browser
simulation and selected macOS and UIKit suites separately.
[Verification](.github/workflows/verification.yml) runs Windows tests,
code quality checks, benchmarks, mutation tests and upgrade fixtures.
[Mobile acceptance](.github/workflows/mobile.yml) exercises an Android
emulator and an iOS simulator weekly or on manual dispatch. See the
[contributor guide](CONTRIBUTING.md) for local equivalents and limits.

Without Make, run `GOWORK=off go test ./...` in the root, `tui`,
`examples/chordharp` and `examples/customcomponent`. Run
`node --test render/webview/*.test.cjs` in the root for the JavaScript suite.

The root suite includes `internal/simtest`, which drives the WebView
renderer in headless Chromium as an iOS and an Android phone. Set
`SIM_CHROME` to select its browser executable. The WebRTC file and voice
tests use `CHROME_PATH` for their browser. These tests can skip when no
browser is installed. Use `go test -v` to check which cases ran.

To keep screenshots from a targeted run, use

```sh
GOWORK=off SIM_SHOTS=/tmp/shots go test ./internal/simtest/ -run TestPhoneWebView -v
```

The generated Java is compiled against gobind's Java bindings and
signature-exact Android stubs when a working `javac` (JDK 17+) is on
`PATH`; the test skips otherwise.

## Status

See [v0.18.0 status](docs/design/status.md#v0180),
[v0.17.0 status](docs/design/status.md#v0170),
[v0.16.0 status](docs/design/status.md#v0160),
[v0.15.0 status](docs/design/status.md#v0150),
[v0.14.0 status](docs/design/status.md#v0140),
[v0.12.1 status](docs/design/status.md#v0121),
[v0.12.0 status](docs/design/status.md#v0120),
[v0.11.0 status](docs/design/status.md#v0110),
[v0.10.0 status](docs/design/status.md#v0100),
[v0.9.0 status](docs/design/status.md#v090),
[v0.8.0 status](docs/design/status.md#v080),
[v0.7.0 status](docs/design/status.md#v070) and
[v0.6.0 renderer coverage](docs/design/status.md#v060-renderer-coverage) for
`Component.Actions`, `Screen.Composer` headers/triggers/tokens, searchable
`combobox` fields, themed form chrome, `extension/blockeditor` and
`extension/rtc`, composable `view/v1` and `view-patch/v1` screens,
[on-device speech policies](docs/speech.md#processing-policy), optional UIKit
and Android adapters, and desktop support for files and windows.

The phone side has run on the iOS simulator, on Android emulators and
in the Chromium phone simulator. Chord Harp built, installed, launched and
played sound on a physical iPhone running iOS 27.2.1. The [Gallery and Notes
deployment checks](docs/ios-device-acceptance.md) used v0.4.0. Full physical
iPhone and Android acceptance for v0.5.0, v0.6.0, v0.7.0, v0.8.0, v0.9.0, v0.10.0, v0.11.0, v0.12.0, v0.12.1, v0.13.0, v0.14.0, v0.15.0, v0.16.0, v0.17.0 and v0.18.0 changes is **NOT RUN**.
The terminal library has tests against an in-memory terminal emulator
and real ptys on macOS. Its Go tests passed on Windows. Interactive
Windows console checks are **NOT RUN**. What has been checked, what has not,
the known gaps and the next steps are in
[docs/design/status.md](docs/design/status.md).

The project was previously named `gofastr-mobile`; see
[the rename](docs/design/project-rename.md) for the old paths.

Changes are listed in [CHANGELOG.md](CHANGELOG.md). [RELEASING.md](RELEASING.md)
describes how versions are tagged and the checks that run first.

## License

MIT; see [LICENSE](LICENSE). The tables and test data in `tui/uni` come from
the Unicode Character Database and are used under the
[Unicode License v3](https://www.unicode.org/license.txt).
The Android barcode scanner adapter uses gozxing and its original ZXing
implementation under [MIT and Apache-2.0 terms](extension/barcode/LICENSE-gozxing),
zxinggo under [Apache-2.0](extension/barcode/LICENSE-zxinggo), and xerrors under
a [BSD license](extension/barcode/LICENSE-xerrors).
The Android WebView build downloads AndroidX WebKit and its supporting
libraries under [Apache-2.0](https://www.apache.org/licenses/LICENSE-2.0).
Builds with Kotlin extensions can download the Kotlin 2.1.21 compiler from
Maven Central. Its build-time dependencies include trove4j under LGPL-2.1.
The CLI dexes the Apache-2.0 `kotlin-stdlib` 2.1.21 into those apps and
includes its license and copyright in `assets/kotlin/` in the APK or AAB.
[License](cmd/gofastr-native/templates/android/kotlin/LICENSE.txt) ·
[JetBrains and Kotlin contributors' copyright](cmd/gofastr-native/templates/android/kotlin/COPYRIGHT.txt)
The desktop renderer uses Ebitengine under Apache-2.0 and embeds Go Regular,
Go Bold, and Go Mono from `golang.org/x/image/font/gofont` under the
[Go fonts BSD license](render/desktop/LICENSE-go-fonts).
Its icons in `render/desktop/icons` are from Lucide under the
[ISC license](render/desktop/icons/LICENSE); the Back, Info, Share and
Device icons come from Feather, under the MIT license in the same file.

Opt-in Android [Play Billing](docs/iap.md) builds retain dependency notices
in `assets/play-billing/` inside the packaged app.
