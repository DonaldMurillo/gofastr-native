# Writing an extension in your own module

This walks through adding native behaviour to a gofastr-native app from
outside this repository: one Go module for the extension, one for the app.
It uses a service extension; `file` and `component` extensions follow the
same steps with `--kind file` or `--kind component`. The contracts are in
[the extension API reference](extension-api.md).

You need Go, the gofastr-native CLI and, for Android builds, what
`gofastr-native doctor --platform android-emu` lists. Node is optional; with it,
checks also run your WebView adapter's registration.

## 1. Create the extension module

```sh
mkdir acme-locale && cd acme-locale
go mod init example.com/acme-locale
go get github.com/DonaldMurillo/gofastr-native@<version>
go run github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native@<version> \
  extension init --kind service --name acme.locale/v1 --out ./locale
go mod tidy
```

Use the same `<version>` for the library and the CLI. The steps below write
`gofastr-native` for the CLI: install it with
`go install github.com/DonaldMurillo/gofastr-native/cmd/gofastr-native@<version>`,
or repeat the `go run ...@<version>` form. `extension init`
refuses a module that does not require gofastr-native and tells you the
`go get` to run. To build against a local checkout instead, require
`v0.0.0-00010101000000-000000000000` and add
`replace github.com/DonaldMurillo/gofastr-native => /path/to/gofastr-native`.

The package is named after `--out` (`locale`; override with `--package`).
Names are derived from `--name`:

| File | Holds |
|---|---|
| `adapter.go` | `Read()`, `ParseResult()`, `Definition()` and the Go policy |
| `adapter_test.go` | `extensiontest.Check` plus policy tests |
| `gofastr-native.extension.json` | `"api": 2`, kind, capabilities and assets |
| `Adapter.swift` | `AcmeLocaleV1Service: MobileServiceExtensionFactory` |
| `AcmeLocaleV1Service.java` | `acme.locale.v1.AcmeLocaleV1Service`, using only `ExtensionHost` |
| `adapter.js` | The WebView adapter |
| `README.md` | How an app uses it |

The generated service reads the device's time zone and locale on every
renderer. Replace the request, result, policy and adapters with your own;
keep the Go policy authoritative, because the runtime checks every result
with it before your app sees it.

## 2. Check it

```sh
go test ./locale
gofastr-native extension check --pkg ./locale --java
```

`go test` runs `extensiontest.Check`: the manifest, the adapter API version,
core capability use, the Swift and Java factory declarations, the WebView
asset's publication and, with Node, its registration. `extension check
--java` adds a `javac` compile against your Android SDK and the bundled
renderer, and reports errors against your own files. Neither compiles Swift
or runs anything on a device.

A mistake names the library and the fix, for example:

```text
acme.locale/v1: error: adapter.js: gofastr extension acme.locale/v1 (adapter.js): the adapter registered the name "acme.locale2/v1", but the manifest name is "acme.locale/v1"
```

## 3. Use it in an app

```sh
cd ..
gofastr-native init --out ./myapp --module example.com/myapp --native <version>
cd myapp
go mod edit -require example.com/acme-locale@v0.0.0 -replace example.com/acme-locale=../acme-locale
```

Use a real version instead of the `replace` once the extension is
published. Then, in `screens/screens.go`, select the definition in the
`nativeui.Build` call and add a `where` action and its service continuation
to the existing `/items` route:

```go
return nativeui.Build(nativeui.Config{Root: Root, Plugins: Plugins,
	Extensions: []extension.Definition{locale.Definition()},
	Routes: []nativeui.Route{
		{Path: Root, Screen: list(store),
			Actions:  map[string]nativeui.Handle{"new": push("/items/new"), "about": push("/about"), "where": where},
			Services: map[string]nativeui.ServiceRespond{"where": located}},
		// ...the other routes, unchanged
	}})
```

To ship this as one reusable feature instead, wrap the action, continuation
and extension in a [plugin](plugins.md); an app then adds it with one line.

Show the action on the list screen by adding it to the `Actions` that
`list()` returns:

```go
{ID: "where", Label: "Where am I"},
```

and add the two functions:

```go
func where(context.Context, nativeui.Request) (nativeui.Result, error) {
	operation, err := locale.Read()
	if err != nil {
		return nativeui.Result{}, err
	}
	return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "where", Extension: operation}}, nil
}

func located(_ context.Context, _ nativeui.Request, result nativeui.ServiceResult) (nativeui.Result, error) {
	if result.Status != nativeui.EffectCompleted {
		return nativeui.Result{Announcement: "Locale unavailable"}, nil
	}
	reading, err := locale.ParseResult(result.Extension)
	if err != nil {
		return nativeui.Result{}, err
	}
	return nativeui.Result{Announcement: reading.Locale + " " + reading.TimeZone}, nil
}
```

Test the flow through the real runtime with `nativeuitest`, in a test file in
the `screens` package:

```go
func TestWhere(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app, err := New(store)
	if err != nil {
		t.Fatal(err)
	}
	session := nativeuitest.Open(t, app, Root, "android", "acme.locale/v1")
	issued := session.Action("where", nil)
	done := session.ServiceResult(issued, nativeui.ServiceResult{
		Status: nativeui.EffectCompleted, Extension: `{"timeZone":"Europe/Paris","locale":"fr-FR"}`,
	})
	if done.Error != nil || done.Response.Announcement != "fr-FR Europe/Paris" {
		t.Fatalf("%+v", done)
	}
}
```

Then check everything the app imports:

```sh
go mod tidy
go test ./...
go tool gofastr-native extension check --pkg ./myapp --java
```

## 4. Build and preview

The app from `init` serves the native renderers:

```sh
go tool gofastr-native build --platform android-emu --renderer native --pkg ./myapp
go run ./cmd/preview                                  # WebView renderer in Chromium
go run ./cmd/preview --headless --screenshot shot.png
```

`build` without `--renderer native` stops early and says so: this bind
package exports the native renderer's API, not the WebView one. The preview
runs your WebView adapter in a phone-shaped Chromium window. It is not WebKit
or Android WebView, and none of these steps is a device run: install the APK
on a device or emulator to exercise the Java adapter.

## iOS

Swift compiles only on macOS with Xcode. There, build the app with
`go tool gofastr-native build --platform ios-sim --renderer native --pkg ./myapp`;
the build compiles your Swift with the renderer and reports errors against
the copy under `dist/`. Run it on the simulator, then on a device for anything
that touches hardware.

## Publishing

See [publishing an extension](extension-publishing.md).
