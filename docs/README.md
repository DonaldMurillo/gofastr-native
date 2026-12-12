# Documentation

Guides for building apps with gofastr-native. The terminal library has its
own guide in [`tui/README.md`](../tui/README.md).

## Start here

- [Getting started](getting-started.md): from an empty directory to a running app.
- [Developer workflow](developer-workflow.md): the CLI commands and what each one checks.
- [Running on a simulator, emulator or device](running-on-devices.md): what `run` does on each platform.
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
- [Editor behavior](editor-behavior.md): checkpoints and drafts with the `behavior` package.
- [Image previews](image-previews.md)
- [Maps](maps.md): MapKit on iOS, Android raster maps and routes, and WebView tiles.
- [iOS AR service](ios-ar.md): ARKit availability and single-anchor placement from Go.
- [iOS AR scenes](arkit.md): compiled ARKit plane detection and placed objects.
- [Component gallery](component-gallery.md): every screen contract, one at a time.

## Hosting a GoFastr web app

- [How a WebView request reaches Go](webview-hosting.md): the in-memory listener, the bridge and cookies.

## Device services

- [Calendar events](calendar-events.md)
- [Contacts](contacts-services.md)
- [Authentication](authentication.md): Sign in with Apple and OAuth.
- [In-app purchases and subscriptions](iap.md)
- [iOS web links](ios-web-links.md)
- [Network status](network-status.md)
- [NFC](nfc.md): foreground NDEF reads on Android.
- [Motion sensors](motion.md)
- [Push notifications](push.md)
- [Speech](speech.md)
- [Video playback](video.md): foreground Android playback and seeking.
- [Device features](device-features.md): share-in, secure storage, widgets, Android device snapshots.
- [Device and battery snapshots](deviceinfo.md)
- [Background refresh](background-refresh.md): periodic work and named Android jobs.
- [Files](files-services.md)
- [Photos](photos-services.md)
- [Barcode scanner](scanner.md): `scanner/v1` live camera and selected-image scanning on iOS, Android and compatible WebViews.
- [Android augmented reality](android-ar.md): opt-in ARCore availability and anchor placement.
- [Secure storage](secure-storage.md)
- [Passkeys](passkeys.md): WebAuthn passkey creation and sign-in (`passkeys/v1`) on Android 14+.
- [Location](location.md): foreground position and tracking, plus Android geofences.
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
- [Health data](health.md) covers HealthKit on iOS and Health Connect on Android.

### Optional Android adapters

- [Camera controls](camera-controls.md): preview, zoom, torch, focus and exposure.
- [USB and serial accessories](usb-accessories.md)
- [Nearby peer discovery](nearby-peers.md): DNS-SD discovery and advertising.
- [Watch companion](watch-companion.md): state and messages through an app-supplied transport.
- [Car templates](car-templates.md): template stacks and host integration.
- [Wallet payments](wallet-payments.md): provider setup and payment tokens.
- [Resumable transfers](resumable-transfers.md): in-process downloads and uploads.
- [Geocoding](geocoding.md): forward and reverse lookups.
- [Offline maps](offline-maps.md): tile-pack storage, not rendering.
- [Media library](media-library.md): read-only albums, thumbnails and scoped picks.

## Design notes

[`design/`](design/) holds the [project status](design/status.md), the
roadmap, plans, cross-renderer contracts and the implementation log. They record why things are the way they are and are
not needed to build an app. [Desktop renderers](design/desktop-renderers.md)
is the plan for native macOS, Windows and Linux apps.
