# Extension tooling

The CLI scaffolds and checks **compiled extension libraries**: Go packages
that ship native adapters, in any module. It does not load plugins at run
time and installs nothing. See [the walkthrough](extension-walkthrough.md)
for the whole path from a new module to a built app, and
[the extension API reference](extension-api.md) for the contracts.

Commands below use an installed CLI (`gofastr-native`). In a module that pins
the CLI with a `tool` directive, as apps made by `init` do, run
`go tool gofastr-native` instead.

## Scaffold a library

```sh
gofastr-native extension init --kind file      --name example.documents/v1 --out ./documents
gofastr-native extension init --kind component --name example.badge/v1     --out ./badge
gofastr-native extension init --kind service   --name example.locale/v1    --out ./locale
```

| Flag | Meaning |
|---|---|
| `--name` | The versioned identity, `namespace/vN`. |
| `--kind` | `file` (default), `component` or `service`. |
| `--out` | A new directory whose parent exists inside a Go module. |
| `--package` | The Go package name. Default: the `--out` directory name, lowercased, letters and digits only. |
| `--dry-run` | List the files without writing anything. |

The module must already require `github.com/DonaldMurillo/gofastr-native`;
otherwise `init` stops and prints the `go get` (or local `replace`) to run.
Existing directories, files and symlinks are refused. Files are created
exclusively, and a failed write removes what this run created.

Each library gets `adapter.go`, `adapter_test.go`, an embedded
`gofastr-native.extension.json` with `"api": 2`, `Adapter.swift`, a Java
factory, `adapter.js` and a README showing how an app selects it. Identifiers
come from the validated name: `example.badge/v1` as a component becomes the
Swift type `ExampleBadgeV1Component` and the Java class
`example.badge.v1.ExampleBadgeV1Component`, in the library's own Java package.
Every scaffold works as generated:

| Kind | Example behaviour |
|---|---|
| `file` | Pick one bounded document. UIKit uses the shared document task; Android uses `ACTION_OPEN_DOCUMENT` through `ExtensionHost.choose`; the WebView uses a browser chooser and reports `fallback`. |
| `component` | A keyed, read-only text block that updates in place. |
| `service` | Read the device's time zone and locale. |

Run `go mod tidy` after scaffolding; `init` prints the next commands.

## Check a library or an app

```sh
gofastr-native extension check --pkg ./documents
gofastr-native extension check --pkg ./myapp --java
```

`--pkg` takes any package: a library, or an app's bind package to check
everything it imports. Check reads the iOS and the Android dependency graphs
(`go list -deps -json` with `GOOS=ios` and `GOOS=android`), so Android-only
and iOS-only libraries are both included. It does not run package init.

For every library it reports the kind, adapter API version, capabilities,
replaced core capabilities and assets, and fails on:

- unknown or invalid manifest fields, an `api` outside the supported range,
  and missing, empty, oversized or symlinked assets;
- duplicate identities, capability owners or Swift factories across
  libraries, and more than 16 libraries;
- a core capability claimed without `replaces`, or one its kind cannot serve;
- no Swift type named by `ios.factory` declared as conforming to the kind's
  protocol (the check reads declarations, not method signatures; only a macOS
  build compiles Swift);
- no public Java class named by `android.factory` that implements the kind's
  interface in the declared package, or a factory still written for
  `GofastrActivity` (adapter API 1);
- with Node on `PATH`, a WebView script that does not register exactly one
  definition with the manifest name, the kind's method and exactly the
  declared capabilities. Without Node, or when the script needs a browser API
  the Node check does not stub, this is reported as NOT CHECKED. The check
  runs the library's JavaScript with your privileges; it is not a sandbox.

`--java` also compiles each library's Java with `javac` against the Android
SDK and the bundled renderer, and prints the compiler's errors against the
library's own files. A library that binds Go packages (`android.bind`) is
reported as NOT CHECKED; build an app to compile it.

A PASS is not evidence that Swift compiles, that an adapter works, that an
app selects the library or that a permission flow works on hardware. Build
the app for each renderer, and use the app's `cmd/preview` for the WebView.

## Tests a library can run

| Helper | What it does |
|---|---|
| `extension/extensiontest.Check(t, Definition())` | Registers the definition as an app would, confirms the WebView asset was published at init, and runs the checks above that need no SDK. Scaffolds call it. |
| `extension/extensionlint` | The same checks as a library, for your own tools. |
| `nativeui/nativeuitest` | A simulated renderer session: run an action, then report a file or service result and see what the continuation returns. |
| `browsersim` and `render/webview/webhost` | Host an app in the WebView renderer in Chromium, headless or windowed. |

## Verification in this repository

```sh
GOWORK=off go test ./extension/... ./nativeui/... ./cmd/gofastr-native
node --test render/webview/*.test.cjs
```

These cover the manifest and registry rules, the service kind through the
command protocol, the scaffolds for all three kinds (Go tests, Node checks of
the generated JavaScript, and `javac` of the generated Java against the
renderer when an Android SDK is present), `extension check` output and
failures, and the build's renderer check. The generated Swift is typechecked
only on macOS with Xcode (`TestExtensionScaffoldUIKitAdaptersTypecheck`).
