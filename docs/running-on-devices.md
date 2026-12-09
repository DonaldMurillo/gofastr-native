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

For a phone instead of an emulator, see [Android phones](#android-phones).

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

## Android phones

`--platform android-device` builds the same APK as `android-emu`. `run` and
`dev` then install it only on a physical phone: they never pick an emulator
and never boot one. An emulator attached over TCP (`adb connect`) is
recognised by its `getprop` values and skipped too. `doctor --platform android-device` does not ask for the
emulator or an AVD. It lists attached devices, which starts the adb server,
and fails unless a phone is attached and has allowed USB debugging.

One-time phone setup:

1. Settings > About phone: tap **Build number** seven times to turn on
   Developer options.
2. Developer options: turn on **USB debugging**.
3. Connect the cable, unlock the phone and accept **Allow USB debugging?**
   Tick **Always allow from this computer** to skip the prompt next time.

```sh
go run ./cmd/gofastr-native doctor --platform android-device
go run ./cmd/gofastr-native run --platform android-device --renderer native --pkg ./examples/notes/notesnative
```

With one phone attached, `run` uses it. With several, pass `--device <adb
serial>`; `doctor` lists the serials. The app stays installed after the cable
is unplugged.

Wireless debugging (Android 11 and later): in Developer options open
**Wireless debugging > Pair device with pairing code**, then on the computer
run `adb pair <ip:port>` with the code shown and `adb connect <ip:port>` with
the address on the Wireless debugging screen. The phone then appears in
`adb devices` and works like a cabled one.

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

To install without adb, copy the APK from `--out` to the phone and open it.
Android asks to allow installs from that app (the file manager or browser)
first. A [release build](release.md#android) signed with your own key is
the better choice for builds you hand to other people.

Hardware status: install and launch on a physical ARM64 phone is **NOT RUN**.
The device selection, state messages and install explanations are covered by
unit tests with recorded `adb` output.

## Sharing a build over the local network

`share` serves one built app to phones on the same network, with no cable
and no adb on the phone's side. It prints a URL and a QR code; the phone's
camera or browser opens a download page.

```sh
go run ./cmd/gofastr-native build --platform android --renderer native --pkg ./examples/notes/notesnative
go run ./cmd/gofastr-native share --file dist/mobile/android-emu/Notesnative.apk
```

`build` prints the APK's path when it finishes.

- It listens on this computer's private network address (192.168.x, 10.x or
  172.16-31.x, preferring Wi-Fi and Ethernet over container and VM bridges)
  and port 8787. `--host` and `--port` override them; `--port 0` picks a free
  port. `--host` must be one address: `0.0.0.0`, `::` and multicast addresses
  are refused, and an address outside the private ranges (other than
  loopback) prints a warning.
- Every URL contains a random 128-bit token. Requests without it get 404,
  and only the page, the one `--file` and, for an IPA, its install manifest
  are served. No directory is listed. Anyone on the network who sees the URL
  can download the app.
- It stops after `--for` (default 30 minutes; `0` serves until Ctrl-C) and
  logs each download with the phone's address. Downloads in progress when it
  stops get 10 more seconds to finish. Connections left idle for a minute are
  closed.
- It serves a private copy of `--file` taken when it starts, checked against
  the SHA-256 on the page, so a rebuild while it runs is not served. Restart
  `share` to serve the new build. The copy is deleted when `share` stops
  after `--for`, on Ctrl-C, SIGTERM or SIGHUP (the terminal closed), also
  when its output goes through a pipe such as `| tee share.log` that Ctrl-C
  closed first; if the process is killed with SIGKILL or crashes, the copy
  stays in the system's temporary directory. Under `nohup`, SIGHUP is
  ignored as usual.
- When nothing reads its output any more (`share | head -n 5` after `head`
  exits), `share` stops at the next line it writes, usually the next
  download's log line, lets that download finish, and exits with status 1.
  If the reader exits while `share` is still printing the URL and QR code,
  `share` stops before it serves anything.
- The page shows the app ID, version and build number when a
  `release-report.json` for that exact file sits next to it, plus the size
  and SHA-256 of the file. `--name` sets the title.
- The QR code is drawn for a dark terminal. Use `--qr-invert` on a light
  background.

Android installs the APK once the browser is allowed to install apps
("Install unknown apps"). For builds you hand to other people, share a
[release build](release.md#android) signed with your own key: a debug build
cannot be updated by another computer's debug build.

iOS installs over the air only from HTTPS with a certificate the phone
already trusts, and only on devices listed in the IPA's provisioning profile
(an ad hoc or development build from `build --platform ios-device`). Give
`share` one of:

- `--tls-cert cert.pem --tls-key key.pem`: it serves HTTPS itself. The
  certificate must name the `--host` address and chain to a root the phone
  trusts.
- `--base-url https://...`: your own HTTPS reverse proxy or tunnel forwards
  to `share`, which builds the page and manifest links on that address. When
  the address has a path, the proxy may forward requests with that path or
  strip it.

`share` never installs a certificate or profile on a phone. The install link
is `itms-services://?action=download-manifest&url=<manifest>`; the manifest
uses `CFBundleIdentifier`, `CFBundleShortVersionString` and the display name
from the IPA's `Info.plist`.

Status: serving, the token check, the page, the manifest, HTTPS and the QR
code are covered by unit tests, including a real listener on loopback and a
QR decode of the terminal output. Download and install on a physical Android
phone and over-the-air install on an iPhone are **NOT RUN**.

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
  devices again; the list is otherwise kept for 30 seconds. In a window
  that supports live updates, the list follows the devices by itself:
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

