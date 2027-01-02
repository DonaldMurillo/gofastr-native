# Documentation

Guides for building apps with gofastr-native. The terminal library has its
own guide in [`tui/README.md`](../tui/README.md).

## Start here

- [Repository architecture and testing](../ARCHITECTURE.md)
- [Getting started](getting-started.md): from an empty directory to a running app.
- [Developer workflow](developer-workflow.md): the CLI commands and what each one checks.
- [Running on a simulator, emulator or device](running-on-devices.md): what `run` does on each platform.
- [Develop on an Android phone](developer-workflow.md#develop-on-an-android-phone) with `dev --platform android-device` over USB or Wi-Fi.
- [Share a build on the local network](running-on-devices.md#share-builds-on-your-local-network) by QR code or URL, with optional one-time access.
- [Android](android.md): native Android builds, from macOS, Linux or Windows.
- [Release builds](release.md): signing iOS and Android builds with your own credentials.
- [Debugging](debugging.md): traces and inspection for the `nativeui` runtime.

## Screens and behavior

- [One screen set, two renderers](shared-mobile-screens.md): how `nativeui` definitions reach UIKit, Android and the WebView.
- [Terminal renderer](tui-renderer.md): rendering `nativeui` screens in the terminal through `render/tui`.
- [Go-defined native presentation](native-presentation.md): writing screens in Go.
- [Runtime and built-in services](mobile-runtime.md)
- [Application lifecycle](mobile-lifecycle.md)
- [Presentation and selection behaviors](presentation-behaviors.md)
- [Inline text composer](composer.md): `Screen.Composer` for chat-style send bars.
- [Dragging to a place among items](board-drag.md): `DropZone.Positions`, hold to lift, edge scrolling and moves without dragging.
- [Opening at an item and keeping the reading place](reading-place.md): `Screen.ScrollTo`, `Screen.LoadEarlier` and stable scrolling on refresh.
- [Block rich-text editor](blockeditor.md): `gofastr.blockeditor/v1` across UIKit, native Android and WebView with Go-owned saves.
- [WebRTC call and huddle stage](rtc.md): `gofastr.rtc/v1` across UIKit, native Android and WebView with explicit join and Go-owned signaling, and voice calls from Go programs such as terminal apps.
- [Sending files straight between devices](rtc-files.md): `extension/rtc/files` moves files between phones, browsers and terminals in a `battery/rtc` room over WebRTC data channels, without the server seeing them.
- [Editor behavior](editor-behavior.md): checkpoints and drafts with the `behavior` package.
- [Image previews](image-previews.md)
- [Maps](maps.md): MapKit on iOS, Android raster maps and routes, and WebView tiles.
- [iOS AR service](ios-ar.md): ARKit availability and single-anchor placement from Go.
- [iOS AR scenes](arkit.md): compiled ARKit plane detection and placed objects.
- [Component gallery](component-gallery.md) includes a searchable capability matrix.
- [Linux GTK 4](design/desktop-renderers.md#linux-gtk-4) covers attachment previews, single-file drops and secondary windows.
- [Desktop shortcuts](design/desktop-renderers.md#keyboard-shortcuts-for-screen-actions) for native and GPU windows.

## Hosting a GoFastr web app

- [How a WebView request reaches Go](webview-hosting.md): the in-memory listener, the bridge and cookies.

## Device services

- [Calendar events](calendar-events.md)
- [Contacts](contacts-services.md)
- [Authentication](authentication.md): Sign in with Apple and OAuth.
- [In-app purchases and subscriptions](iap.md)
- [iOS web links](ios-web-links.md)
- [iOS App Intents and Siri Shortcuts](ios-app-intents.md) open registered Go screens with optional text input.
- [Network status](network-status.md)
- [NFC](nfc.md): foreground NDEF reads and bounded writes on Android and iOS (UIKit).
- [Motion sensors](motion.md): accelerometer, gyroscope, compass, barometer and opt-in Android step counter.
- [Push notifications](push.md)
- [Speech](speech.md) covers provider status and preferred or required on-device processing.
- [Local reminder actions](android.md#inline-replies-and-badge-counts) include inline replies, badge counts and bounded rich image attachments on native Android and iOS UIKit.
- [Video playback](video.md): foreground Android playback, seeking and opt-in Picture-in-Picture.
- [Device features](device-features.md): share-in, secure storage, widgets, Android device snapshots.
- [Device and battery snapshots](deviceinfo.md)
- [Background refresh](background-refresh.md): periodic work and named Android jobs.
- [Folder import](files-services.md#import-a-folder) on Win32, Windows GPU, macOS AppKit, iOS UIKit, native Android and Linux GPU with portal FileChooser 3 or later.
- [Persistent document bookmarks](files-services.md) on Win32, Windows GPU, macOS AppKit, iOS UIKit and native Android.
- [Clipboard file transfers](design/device-services.md#reading-and-copying-clipboard-files) on Win32, Windows GPU, macOS AppKit, native Android and iOS UIKit, and [streamed outgoing file shares](design/device-services.md#streamed-file-sharing-on-windows) on Win32, Windows GPU and native Android.
- [Photos](photos-services.md), including bounded multi-select mixed photo and video picking on native Android and iOS UIKit.
- [Barcode scanner](scanner.md): `scanner/v1` live camera and selected-image scanning on iOS, Android and compatible WebViews.
- [Android augmented reality](android-ar.md): opt-in ARCore availability and anchor placement.
- [Secure storage](secure-storage.md)
- [Passkeys](passkeys.md): WebAuthn passkey creation and sign-in (`passkeys/v1`) on Android 14+ and iOS 16+ UIKit.
- [Location](location.md): foreground position and tracking, plus opt-in Android geofences and background location.
- [Share-in](share-in.md)
- [Store review](store-review.md): explicit foreground OS/store review handoff (`store-review/v1`).
- [Widgets](widgets.md)
- [Video capture](capture.md): UIKit foreground recording, Android recording and WHIP streaming, and the dash cam example.
- [iOS physical-device acceptance](ios-device-acceptance.md): what a simulator cannot check.

## Extensions and plugins

- [Plugins](plugins.md): add a whole feature (screens, actions on other screens, action middleware, start and stop hooks, native extensions) with one line.

- [Writing an extension in your own module](extension-walkthrough.md): from `extension init` to a built app.
- [Extension API reference](extension-api.md): kinds, the manifest, and the Go, Java, Swift and WebView contracts (adapter API 2).
- [Publishing an extension](extension-publishing.md): naming, versions, compatibility and checks before a tag.
- [Extension tooling](extension-tooling.md): `extension init`, `extension check` and test helpers.
- [Rendering extensions](rendering-extensions.md): how component extensions render and update.
- [Compiled extensions](compiled-extensions.md): how file extensions acquire documents, with the photo library as the example.
- [Trail rides](../examples/customcomponent) builds a native chart component in a standalone module.

### Optional UIKit and Android adapters

- [Nearby peer discovery](nearby-peers.md) uses Bonjour on iOS and DNS-SD on Android.
- [Camera controls](camera-controls.md) include preview, zoom, torch, focus and exposure, plus temporary still review on UIKit.
- [Health data](health.md) covers read-only HealthKit on iOS and Health Connect reads and writes on Android.
- [Wallet payments](wallet-payments.md) through Apple Pay with a host authorizer or Google Pay with an app provider.
- [Resumable transfers](resumable-transfers.md) for in-process downloads and uploads.
- [Media library](media-library.md) covers read-only albums, thumbnails and scoped picks on iOS and Android.
- [Watch companion](watch-companion.md): state and messages through WatchConnectivity on iOS or an app-supplied transport on Android.
- [Car templates](car-templates.md): CarPlay and Android Auto template stacks, actions and session lifecycle.

### Optional Android adapters

- [USB and serial accessories](usb-accessories.md)
- [Geocoding](geocoding.md): forward and reverse lookups.
- [Offline maps](offline-maps.md): tile-pack storage, not rendering.

## Design notes

[`design/`](design/) holds the [project status](design/status.md), the
roadmap, plans, cross-renderer contracts and the implementation log. They record why things are the way they are and are
not needed to build an app. [Desktop renderers](design/desktop-renderers.md)
is the plan for native macOS, Windows and Linux apps.
