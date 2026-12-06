# Publishing an extension

An extension is an ordinary Go module. Publishing it is tagging it; there is
no registry or marketplace, and apps fetch it with `go get` like any other
dependency. Adapters are compiled into the app: they are trusted code, not
sandboxed plugins, and nothing is downloaded at run time.

## Name

The manifest `name` is the extension's identity in every app that selects
it, and two libraries with the same name cannot be in one app. Use a
namespace you control, ideally your module path's domain reversed:
`com.acme.locale/v1` for `acme.com/locale`. Do not use the `gofastr.`
namespace, which the built-in extensions use, or a core capability name such
as `scanner/v1`.

The `/vN` suffix is the protocol version between your Go package and your
adapters. Change it, together with your module's major version, when an older
app's adapter could not understand a newer request or result.

## Versions

| Version | Changes when | Who checks it |
|---|---|---|
| Your module (`v1.4.2`) | Any release of your library | Go modules |
| Manifest `name` (`/v1`) | Your request, result or payload changes incompatibly | Renderers: each reports the capabilities it was built with |
| Manifest `api` (`2`) | You port your adapters to a new gofastr-native adapter API | `extension check`, `extensiontest`, app startup and `build` |

State the gofastr-native versions you support in your README, and require the
oldest one in your `go.mod`. Go selects the newest gofastr-native any module in
the app requires, so your adapters may be compiled against a newer renderer
than you tested. The `api` field turns an incompatible one into a clear
error instead of a compiler error in a copied file.

## Before you tag

Run, with `GOWORK=off` if you use a workspace:

```sh
go vet ./...
go test ./...                                   # includes extensiontest.Check
gofastr-native extension check --pkg ./yourpkg --java
```

and build a small app that selects the extension for every renderer you
claim (see [the walkthrough](extension-walkthrough.md)). Say in your README
which renderers have adapters and what you ran on a device. Checks that did
not run are NOT RUN, not passes.

A CI job on Linux can run everything above except Swift. Add a macOS job with
Xcode to build an app for `ios-sim` if you ship a Swift adapter.

## Licenses

Your adapters are compiled into other people's apps. Use a license that
allows that (MIT, BSD, Apache-2.0 or ISC are common), and keep the notices of
anything you bundle.

## Being found

Add the GitHub topic `gofastr-native-extension` to the repository and
describe the kind, the renderers and the minimum gofastr-native version in
its description. An app's `extension check` output lists every extension it
imports with its kind, API version and adapters.
