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
- [iOS maps](maps.md): compiled MapKit pins and optional user location.
- [iOS AR service](ios-ar.md): ARKit availability and single-anchor placement from Go.
- [iOS AR scenes](arkit.md): compiled ARKit plane detection and placed objects.
- [Component gallery](component-gallery.md): every screen contract, one at a time.

## Hosting a GoFastr web app

- [How a WebView request reaches Go](webview-hosting.md): the in-memory listener, the bridge and cookies.

## Device services

- [Calendar events](calendar-events.md)

- [Device features](device-features.md): share-in, secure storage, widgets, Android device snapshots.
- [Device and battery snapshots](deviceinfo.md)
- [Background refresh](background-refresh.md): periodic work while the iOS or Android app is closed.
- [Files](files-services.md)
- [Photos](photos-services.md)
- [Media library](media-library.md): compiled `gofastr.medialibrary/v1` read-only Android `MediaStore` album/item inspection, bounded thumbnail export, and scoped picker staging.
- [Barcode scanner](scanner.md): `scanner/v1` live camera and selected-image scanning on iOS, Android and compatible WebViews.
- [Android augmented reality](android-ar.md): opt-in ARCore availability and anchor placement.
- [Secure storage](secure-storage.md)
- [Passkeys](passkeys.md): WebAuthn passkey creation and sign-in (`passkeys/v1`) on Android 14+.
- [Location](location.md): opt-in iOS permission, current position and bounded foreground updates.
- [Share-in](share-in.md)
- [Store review](store-review.md): explicit foreground OS/store review handoff (`store-review/v1`).
- [Widgets](widgets.md)
- [Video capture](capture.md): Android camera recording and WHIP streaming with GPS and camera direction, on the native and WebView renderers. Covers segmented and loop recording, impact locks and the dash cam example.
- [iOS physical-device acceptance](ios-device-acceptance.md): what a simulator cannot check.

## Extensions and plugins

- [Plugins](plugins.md): add a whole feature (screens, actions on other screens, action middleware, start and stop hooks, native extensions) with one line.

- [Writing an extension in your own module](extension-walkthrough.md): from `extension init` to a built app.
- [Extension API reference](extension-api.md): kinds, the manifest, and the Go, Java, Swift and WebView contracts (adapter API 2).
- [Publishing an extension](extension-publishing.md): naming, versions, compatibility and checks before a tag.
- [Extension tooling](extension-tooling.md): `extension init`, `extension check` and test helpers.
- [Rendering extensions](rendering-extensions.md): how component extensions render and update.
- [Compiled extensions](compiled-extensions.md): how file extensions acquire documents, with the photo library as the example.

## Design notes

[`design/`](design/) holds the [project status](design/status.md), the
roadmap, plans, cross-renderer contracts and the implementation log. They record why things are the way they are and are
not needed to build an app. [Desktop renderers](design/desktop-renderers.md)
is the plan for native macOS, Windows and Linux apps.
