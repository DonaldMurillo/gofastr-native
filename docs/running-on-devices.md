# Running on a simulator, emulator or device

`gofastr-native` does for phones what `gofastr desktop build` does for the
Mac. It generates a small native shell, compiles it with the platform's
command-line tools, assembles the `.app` or `.apk` itself, then installs and
launches it. Xcode and the Android SDK must be installed; neither is opened.

Check the toolchain first. It is read-only and prints the fix for anything
missing:

```bash
go run ./cmd/gofastr-native doctor
```

iOS simulator (a Mac with Xcode):

```bash
go run ./cmd/gofastr-native run --platform ios-sim --pkg ./examples/notes/notesmobile --screenshot dist/ios.png
```

Real UIKit Notes (separate app and data, no WebView screens):

```bash
go run ./cmd/gofastr-native run --platform ios-sim \
  --pkg ./examples/notes/notesnative \
  --renderer native \
  --id dev.gofastr.notesnative --name 'Native Notes' --out dist/mobile/ios-native
```

Android emulator (an Android SDK with build-tools, a platform, the NDK, the
emulator and one AVD, plus a JDK 17+):

Native Notes on Windows, from PowerShell:

```powershell
go run ./cmd/gofastr-native doctor --platform android-emu
go run ./cmd/gofastr-native run --platform android-emu --renderer native --pkg ./examples/notes/notesnative --device Pixel_5_API_34 --microphone-usage 'Record private voice notes.' --url-scheme notes-demo --out dist/mobile/android-native
```

Use an AVD name listed by `doctor`, or an attached device's adb serial. Camera
capture is enabled by default; recording requires the explicit microphone flag.
Build-only uses `build` in place of `run`. The APK contains ARM64 and x86-64
libraries and uses a debug signing key. See [Android implementation and tests](android.md).

For a physical device, see [Run on your Android phone](#run-on-your-android-phone).

The WebView host remains available:

```bash
go run ./cmd/gofastr-native run --platform android-emu --pkg ./examples/notes/notesmobile --screenshot dist/android.png
```

`build` instead of `run` stops after the `.app` or `.apk`. `--dry-run`
prints every step without running any. `--device` picks a simulator (name or
UDID), an adb serial or an AVD. `--id` and `--name` set the bundle id and the
display name. Output lands in `dist/mobile/<platform>/`.
`--renderer native` selects the bundled Go-definition-driven UIKit or Android
renderer. Without it the WebView hosts remain the default. `--host-template` remains an experimental custom-host escape hatch,
not the application screen-authoring model; it cannot be combined with native
renderer selection. See [the contract and limits](native-presentation.md).
`--microphone-usage 'Record a voice note to attach privately.'` explicitly adds
the iOS microphone purpose string; recording is unavailable when it is omitted
or empty. The default iOS WebView host also bundles the reusable native-service
adapter; custom host templates must opt into that library integration themselves.

| iOS simulator | Android emulator |
|---|---|
| build the pinned `gomobile` + `gobind` (go.mod `tool` directive) | same |
| `gomobile bind -target=iossimulator` -> `Notesmobile.xcframework` | `gomobile bind -target=android/arm64,android/amd64` -> `notesmobile.aar` |
| render `App.swift`, `Info.plist` | render `MainActivity.java`, `AndroidManifest.xml` |
| `xcrun swiftc` links the shell to the framework | `javac` -> `d8` -> `aapt2 link`, then dex + `libgojni.so` added in Go |
| `codesign -s -` (ad hoc; enough for the simulator) | `zipalign`, `apksigner` (debug key) |
| `simctl boot/install/launch`, `simctl io screenshot` | `emulator -avd`, `adb install/am start`, `screencap` |

Safari > Develop > Simulator attaches the Web Inspector to the iOS WebView;
`chrome://inspect` attaches DevTools to the Android one.

<a id="android-phones"></a>

## Run on your Android phone

Use `--platform android-device` with the Android SDK, platform-tools, build-tools,
NDK and JDK 17+. No emulator or AVD is required. Both `run` and `dev` install
only on a phone and never boot an emulator. Use `android-emu` or its alias
`android` if you want to allow an emulator.

1. In **Settings > About phone**, tap **Build number** seven times.
2. In **Developer options**, turn on **USB debugging**.
3. Connect a USB data cable, unlock the phone and accept **Allow USB debugging?**

```sh
go run ./cmd/gofastr-native doctor --platform android-device
go run ./cmd/gofastr-native run --platform android-device --renderer native --pkg ./examples/notes/notesnative
```

`doctor` starts the adb server and lists serials and states. It fails if no
phone is ready. With several ready phones, pass `--device <serial>` to `run`
or `dev`. Add `--dry-run` to preview the install and launch. The app stays
installed after you disconnect.

**Over Wi-Fi (Android 11+).** On the same network, open **Developer options >
Wireless debugging > Pair device with pairing code**. Run `adb pair <ip:pairing-port>`
and enter the code. Then use `adb connect <ip:connection-port>` with the
address and port on the main Wireless debugging screen. Check `adb devices`
and use the same commands above.

For [automatic rebuilds and restarts](developer-workflow.md#develop-on-an-android-phone),
replace `run` with `dev`. Add `--logs` to follow logcat or
`--screenshot phone.png` to capture each launch. Use the full serial from
`adb devices`, including the port or the mDNS service suffix.

**Copy an APK.** Replace `run` with `build` above. Copy
`dist/mobile/android-device/Notesnative.apk` (or the APK under `--out`) to
the phone, open it and allow installs from the file manager if prompted.
This needs no adb connection. Use a [release build](release.md#android)
signed with your own key for distribution.

### Troubleshooting Android installs

When adb sees the phone but cannot use it, `run`, `dev` and `doctor` print
the fix for its state:

| adb state | What to do |
|---|---|
| `unauthorized` | Unlock the phone and accept the prompt. No prompt: reconnect, or Developer options > Revoke USB debugging authorizations, then reconnect. |
| `offline` | Reconnect the cable or toggle Wireless debugging; if it persists, `adb kill-server`. |
| `no permissions` (Linux) | Add a udev rule for the phone's USB vendor ID and make sure your user is in the `plugdev` group. |

Install failures with a known cause get an explanation after adb's output:

| adb failure | Cause |
|---|---|
| `INSTALL_FAILED_UPDATE_INCOMPATIBLE` | The installed copy was signed with a different key: a debug and a release build, or debug builds from two computers (each has its own debug key). Use another `--id`, or uninstall it yourself; that deletes its data. |
| `INSTALL_FAILED_VERSION_DOWNGRADE` | The installed copy has a higher build number. |
| `INSTALL_FAILED_NO_MATCHING_ABIS` | The phone's CPU matches none of the APK's ABIs: arm64-v8a and x86_64, unless `build` or `run` narrowed them with `--abi`. 32-bit-only phones are not supported. |
| `INSTALL_FAILED_OLDER_SDK` | The phone runs Android older than 7.0 (API 24). |
| `INSTALL_FAILED_USER_RESTRICTED` | The phone refused an install over USB. Accept the prompt; some phones also need Developer options > Install via USB. |
| `INSTALL_FAILED_INSUFFICIENT_STORAGE` | The phone is out of storage. |

`run` and `dev` never uninstall an app or clear its data.

Hardware status: install and launch on a physical ARM64 phone is **NOT RUN**.
The device selection, state messages and install explanations are covered by
unit tests with recorded `adb` output.

<a id="sharing-a-build-over-the-local-network"></a>

## Share builds on your local network

Connect the phone and computer to the same trusted network. Build the app,
then point `share` at the output directory. Scan the terminal QR code or open
the printed URL on the phone. Use `--qr-invert` on a light background.

```sh
go run ./cmd/gofastr-native build --platform android-device --renderer native --pkg ./examples/notes/notesnative
go run ./cmd/gofastr-native share --platform android-device --out dist/mobile/android-device --one-time
```

`android` and `android-device` select a single APK at the top of `--out`.
`ios-device` selects a single IPA. If several match, use
`share --file dist/mobile/android-device/Notesnative.apk` instead. Add
`--dry-run` to inspect the selection and URL without opening a socket.

**Android.** Download the APK, open it and allow “Install unknown apps” for
the browser if prompted. Use a [release build](release.md#android) signed
with your own key for distribution. The page shows the size and SHA-256.
The app name, package ID, version and build number come from a neighboring
`release-report.json` or local build history matching that SHA-256. Without
either, the title defaults to the filename. Override it with `--name`.

**iOS.** Use an ad hoc or development IPA from `build --platform ios-device`.
The app's provisioning profile must list the phone. The
`itms-services://?action=download-manifest&url=…` link needs an HTTPS
manifest and IPA with a certificate the phone already trusts. Plain HTTP
is refused. `share` never installs certificates or profiles on the phone.

```sh
go run ./cmd/gofastr-native share --platform ios-device --out dist/mobile/ios-device \
  --bind 127.0.0.1 --port 8787 --public-url https://builds.example.org
```

Replace the example address with your own HTTPS tunnel or reverse proxy
forwarding to `127.0.0.1:8787`. `--public-url` (alias `--base-url`) sets the
address in the QR code, page and manifest. A proxy may preserve or strip a
path prefix. For direct HTTPS, use your LAN address and
`--tls-cert cert.pem --tls-key key.pem` instead. The certificate must cover
that address.

**Access and lifetime**

- By default, `share` listens on one private IPv4 address and port 8787.
  Use `--host` or `--bind` with a specific IP and `--port` to change them.
  Port `0` selects a free port. Wildcard and multicast addresses are refused.
- Only the page, one app and the iOS manifest are served. Anyone with the
  URL can download the build. Keep the random 128-bit token private, or set
  your own with `--token` (16–128 ASCII letters, digits, `-` or `_`).
  HTTP exposes the URL on the network.
- `--one-time` expires the link when the first app download starts. Opening
  the page or manifest leaves it valid. Resume and range downloads are
  disabled in this mode. Restart `share` for another attempt.
- Press Ctrl-C to stop early. `--for` defaults to 30 minutes and `0` removes
  the time limit. Active transfers get ten seconds to finish. The server
  logs downloads and serves a private copy until it stops. Restart after
  rebuilding. A crash or forced kill can leave the copy in temporary storage.

Physical Android phone download and install over the LAN and over-the-air
install on an iPhone are **NOT RUN**.

## The devices window and build history

`build` and `run` record each build they finish in a local history file,
one JSON object per line: the app ID, name, version and build number, the
platform and profile, the artifact's path, size and SHA-256, the device a
`run` used, and for `--platform ios-device` the signing team and the
provisioning profile's name, kind, expiry and device list. A dry run
records nothing. The file is `gofastr-native/builds.jsonl` in the user
configuration directory (`~/Library/Application Support` on macOS). Set
`GOFASTR_NATIVE_HISTORY` to another path, or to `off` to stop recording.
The file is trimmed to its newest records past 2 MiB. History starts with
builds made by this version; older `dist/` folders are not scanned.

`gofastr-devices` opens a window over the same tools:

```sh
go run ./cmd/gofastr-devices
```

It draws the companion's screens in the GPU window, so it runs from
source on macOS, Windows and Linux.

- **Devices** lists iPhones `devicectl` knows (over USB or the local
  network), iOS simulators, and Android emulators and phones `adb` sees,
  with what stands between each one and an install: not paired, Developer
  Mode off, unreachable, USB debugging not allowed. **Refresh** reads the
  devices again; the list is otherwise kept for 30 seconds. It also
  follows the devices by itself, and the status line says "Live updates":
  while it shows, the companion reads the devices every 3 seconds and a
  device's apps every 10, and the window redraws when what it shows
  changed. An app read that fails keeps the last list.
- A device opens to its apps, which are searchable. An app opens to a
  screen with **Launch**, **Install** (the latest build in the history
  that fits the device), **Show Log** (its recent log lines on a
  simulator or Android device) and **Uninstall…**, which asks first and
  returns to the app list. An iPhone's app screen says to read its log in
  Console.app, since `devicectl` cannot read it.
- **Builds** lists the history, newest first. A phone build's screen
  offers **Install…**, which asks for a device and disables the ones the
  build cannot run on, saying why: an iPhone build whose profile does not
  list the phone or has expired, an App Store build, an Android App
  Bundle, a build for another platform, or one whose files are gone or
  were replaced by a later build at the same path (each record keeps the
  build's modification time).

Actions run only when you ask for them, and an iPhone that does not
answer over Wi-Fi is tried once more before the companion asks you to
unlock it.

The same screens build into an app drawn by a native desktop renderer
(AppKit, Win32 or GTK 4). On macOS:

```sh
go run ./cmd/gofastr-native build --platform macos --renderer native \
  --pkg ./cmd/gofastr-devices/devicesnative --name Devices --id dev.gofastr.devices
```

Use `--platform windows` or `--platform linux` for the others.

### Keep it in the Dock

To open the companion like any other Mac app, build it with its icon and
copy it to your Applications folder:

```sh
go run ./cmd/gofastr-native build --platform macos --renderer gpu \
  --pkg ./cmd/gofastr-devices/devicesnative --name Devices --id dev.gofastr.devices \
  --icon cmd/gofastr-devices/icon/icon.png --out dist/devices
mkdir -p ~/Applications
cp -R dist/devices/Devicesnative.app ~/Applications/Devices.app
open ~/Applications/Devices.app
```

Then right-click its Dock icon and choose **Options → Keep in Dock**. An
app opened from the Dock or Finder does not get your shell's `PATH`. The
companion finds `xcrun` in `/usr/bin`, and looks for `adb` in
`$ANDROID_HOME`, `$ANDROID_SDK_ROOT`, Android Studio's default SDK folder
and Homebrew's folders. An `adb` anywhere else is not found. Install it
in one of those folders, or start the companion with `go run` from a
shell that has it on its `PATH`. Build again after you update the source.

## Release builds and other topics

Signed release builds, Android App Bundles, and `--platform ios-device` are
described in [release builds](release.md). That page lists which release
gates still need hardware or a store account and have not been run.

Run the [component gallery](component-gallery.md) to explore supported
controls. Use [inspection and tracing](debugging.md) to diagnose screen
definitions and runtime commands without logging app content.

A simulator build runs one JavaScript check on request: the body of an async
function in `GOFASTR_MOBILE_EVAL` runs once in the first page, and its result
is logged. `simctl launch` passes it through as
`SIMCTL_CHILD_GOFASTR_MOBILE_EVAL`; read the log with `--console-pty`. Device
builds compile the hook out.

