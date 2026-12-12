# Extension API reference (adapter API 2)

An extension is a Go package, usually in its own module, that adds native
behaviour to gofastr-native apps without changes to this repository. It
embeds a manifest and one adapter per renderer: Swift for UIKit, Java for
native Android and JavaScript for the WebView. Apps import the package and
select it; they write no Swift, Java or JavaScript.

Start with [the walkthrough](extension-walkthrough.md). This page is the
reference: what each kind is, what the manifest may say, and the exact
contract on each renderer. [Publishing an extension](extension-publishing.md)
covers naming, versions and compatibility.

## Kinds

| Kind | What it adds | App uses it with | Result reaches Go as |
|---|---|---|---|
| `file` | Acquire one bounded document: a picker, a camera, a scanner of files. | `nativeui.FileRequest{Extension: op}` | `files.Document` in the route's `Files` continuation |
| `component` | A keyed, read-only view inside a screen: a chart, a map, a player. | `nativeui.Screen{Components: ...}` | Opaque event keys mapped to Go routes |
| `service` | One bounded piece of device work with a typed request and result: read a sensor, talk to an accessory, query an OS API. | `nativeui.ServiceRequest{Extension: op}` | `ServiceResult.Extension`, a JSON string, in the route's `Services` continuation |

Every outcome of a file or service request reaches its continuation:
`completed`, `cancelled`, `denied`, `unsupported` or `failed`. Only a
completed one carries content, and the runtime has already checked that
content with the library's Go policy (`Accept` or `AcceptService`). A
renderer without the adapter settles as `unsupported`; nothing falls back
silently.

## Manifest

`gofastr-native.extension.json` sits beside the Go code and is embedded with
it. Unknown fields and trailing content are rejected.

```json
{
  "name": "acme.steps/v1",
  "api": 2,
  "kind": "service",
  "capabilities": ["acme.steps/v1"],
  "ios": {"factory": "AcmeStepsV1Service", "sources": ["Adapter.swift"]},
  "android": {"factory": "acme.steps.v1.AcmeStepsV1Service", "sources": ["AcmeStepsV1Service.java"]},
  "webview": {"script": "adapter.js"}
}
```

| Field | Rules |
|---|---|
| `name` | `namespace/vN`: lowercase letters, digits, `.` and `-`, then a major version. The identity apps and renderers use. |
| `api` | The adapter API the library's Swift, Java and JavaScript were written for. Must be between `extension.MinAPIVersion` and `extension.APIVersion` (both 2 in this release). Omitted means 1, which this release rejects. |
| `kind` | `file` (the default), `component` or `service`. |
| `capabilities` | Capabilities the library reports. A component declares exactly its `name`. A service declares its `name` (unless it only replaces a core capability, like `extension/barcode`, and then supplies no callbacks), plus any core capability it lists in `replaces`. At most 8. |
| `replaces` | Core capabilities the library intentionally serves instead of the renderer: `photos/v1` and `camera/v1` for a file extension, `scanner/v1` for a service extension. Each must also be in `capabilities`. Claiming a core capability without listing it here is an error. |
| `ios.factory`, `ios.sources` | The Swift type and up to 16 Swift files. Omit `ios` for a library without a UIKit adapter. |
| `ios.bind` | Up to 4 package-relative Go packages that gomobile binds beside the app for the generated native iOS host. Adapters with binding-independent Swift accept injected closures from the host, as capture does. |
| `android.factory` | A Java class with a public no-argument constructor. Use a fully qualified name in your own package, such as `acme.steps.v1.AcmeStepsV1Service`. A bare name means package `dev.gofastr.nativeui`, which only built-in extensions should use. |
| `android.sources` | Up to 16 Java files. |
| `android.bind` | Up to 4 package-relative Go packages that gomobile binds beside the app, so the library's Java can call the library's Go. |
| `android.permissions` | `android.permission.*` entries merged into the app manifest. Health Connect permissions require the app to [supply a privacy policy activity](health.md#android-privacy-policy-activity). |
| `android.services` | Library-owned `android.app.Service` classes (qualified names allowed), with an optional `foregroundServiceType` such as `camera|location`. |
| `webview.script` | One bundled JavaScript file. Never a URL. |
| `webview.permissions` | Browser features the script uses: `camera`, `geolocation`. |

Assets are package-relative regular files of at most 512 KiB each, without
symlinks. An app may select at most 16 extensions.

## Go side

The package returns an `extension.Definition` and publishes its WebView
asset at init:

```go
//go:embed gofastr-native.extension.json Adapter.swift AcmeStepsV1Service.java adapter.js
var assets embed.FS

func init() { webassets.Register(Definition()) }

func Definition() extension.Definition {
	content, _ := assets.ReadFile(extension.ManifestName)
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{Manifest: manifest, Assets: assets,
		ValidateService: policy,       // service kind
		AcceptService:   acceptResult, // service kind
	}
}
```

| Kind | Callbacks | Bounds |
|---|---|---|
| `file` | `Validate(FileOperation) (capability, error)`, `Accept(FileOperation, files.Document) error` | 8 KiB payload; documents follow `files` limits (1 MiB) |
| `component` | `ValidateComponent(Component) error` | 2 MiB payload per component, 16 components and 2 MiB per screen |
| `service` | `ValidateService(ServiceOperation) error`, `AcceptService(ServiceOperation, result string) error` | payload and result are JSON objects: 8 KiB payload, 64 KiB result |

Callbacks must be bounded, safe for concurrent use and free of network or OS
work: they can run while the runtime holds a session lock. Decode payloads
with `extension.Decode`, `extension.DecodeComponent` or
`extension.DecodeResult`, which reject unknown fields and trailing JSON.

Give apps typed helpers so they never see the wire: `Acquire(...)
(*extension.FileOperation, error)`, `Block(id, Content)
(extension.Component, error)`, or `Read() (*extension.ServiceOperation,
error)` and `ParseResult(string) (Reading, error)`.

An app selects libraries per app:

```go
app, err := nativeui.NewWithExtensions("/", []extension.Definition{steps.Definition()}, routes...)
```

Importing a package publishes its WebView asset; it does not select it, grant
a permission or bypass Go authorization.

## Native Android (Java)

Java is compiled with the app by `javac --release 11` against the Android SDK,
without Gradle. A factory implements one interface from
`dev.gofastr.nativeui.Extensions` and may use only
`dev.gofastr.nativeui.ExtensionHost` from the renderer. Other classes in that
package are renderer internals and can change in any release.

```java
package acme.steps.v1;

import dev.gofastr.nativeui.ExtensionHost;
import dev.gofastr.nativeui.Extensions;

public final class AcmeStepsV1Service implements Extensions.ServiceFactory {
    @Override public Map<String, String> capabilities(ExtensionHost host) { ... }
    @Override public void perform(ExtensionHost host, JSONObject request, Consumer<JSONObject> result) throws Exception { ... }
}
```

| Interface | Method | Deliver |
|---|---|---|
| every factory | `Map<String,String> capabilities(ExtensionHost)` | each declared capability as `available`, `fallback` or `unavailable`; never prompts |
| `FileFactory` | `acquire(host, JSONObject request, Consumer<JSONObject> result)` | once, on main: `{"status":"completed","file":host.document(...)}` or another status |
| `ComponentFactory` | `Component mount(host, JSONObject payload, Consumer<String> emit)` | a `Component` with `view()`, `update(payload, emit)`, `resume()`, `suspend()` and `dispose()`. The default `resume()` does nothing. |
| `ServiceFactory` | `perform(host, JSONObject request, Consumer<JSONObject> result)` | once: `{"status":"completed","result":{...}}` (a JSON object) or another status with an optional one-line `message` of at most 512 bytes. A result from another thread is moved to main; a late or second one is ignored. |

An Android `ComponentFactory` can implement `operations(host)` to return a
`List<String>` of optional operation names. The renderer reports the names
under the component capability when it is available. The default list is empty.

An Android `ServiceFactory` can also implement `supportedOperations(host)`
to report operation or mode names for the available capabilities it serves.
Return a `Map<String,List<String>>` keyed by capability. Use lowercase names
starting with a letter and containing only letters, digits and hyphens. Keep
permission checks in the service request flow. The default method reports no
details.

Android service factories can override
`perform(host, request, boolean admittedAction, result)` for operations that
require a current foreground screen action. Check this flag and start any
permission prompt synchronously within that call. The default overload calls
the three-argument method. Core capability replacements keep using that method.

To track the initiating screen, override
`perform(host, request, boolean admittedAction, Object owner, result)`.
Compare the owner by identity in `ownerLost(owner)`. The active service also
receives `onPause()`, `onStop()` and `dispose()` from the activity. The default
method passes the admission flag to the four-argument method.

Named services that need screen ownership implement `Extensions.ScopedServiceFactory`
and its `perform(host, request, scope, result)` method with an `Extensions.ForegroundScope`.
The renderer supplies an active scope for an explicit action that still belongs
to the current foreground screen. Other calls receive `null`. Use
`scope.onLost(cleanup)` to end work when the screen changes, the activity loses
the foreground, or the activity is destroyed. The scope can outlive the service
result and is shared by actions on the same screen while it stays foreground.
The returned function removes the cleanup callback.

For cancellation tied to one request, implement `Extensions.ActionServiceFactory`
and `perform(host, request, Extensions.ForegroundAction action, result)`. Require a
non-null action with `action.isCurrent()` before starting the operation.
Register a cancellation callback with `action.onLost(callback)` to stop work
and settle when the screen leaves the foreground or its owner closes. Use the
action and its callback on the main thread. The action ends when the request
finishes. Choose only one of the two specialized factory interfaces.

If availability and operation names depend on the same changing state,
override `discover(host)` to return an `Extensions.Discovery` with both maps
from one read of that state. The renderer sends those maps together in the
startup handshake. The default implementation calls the existing methods.
The renderer still checks live availability when it dispatches a service.

`ExtensionHost` provides:

| Method | Use |
|---|---|
| `activity()` | The hosting `Activity`: a Context for views, resources, the content resolver and system services. |
| `execute(Runnable)` | Background work on the renderer's shared pool. |
| `post`, `postDelayed`, `removeCallbacks` | Main-thread work. |
| `choose(Intent, Consumer<Uri>)` | Start an activity for a result inside the current file or service task. Cancellation and failure settle the task for you. |
| `capturePhoto(Consumer<Uri>)`, `releaseCapture()` | The system camera into a private file; needs `--camera-usage`. |
| `canUseCamera()`, `canUseMicrophone()`, `canUseLocation()` | Whether the app was built with that access. |
| `requestExtensionPermissions(String[], Consumer<Map<String,Boolean>>)` | Runtime permissions after a user action; survives activity recreation. |
| `readBounded(InputStream, int)` | Read at most N bytes or fail. |
| `document(name, mediaType, bytes)` | The `file` object of a completed file result. |
| `dp`, `dark`, `ink`, `muted`, `background`, `accent`, `text(String, int)` | Match the renderer's spacing, colours and type. |
| `identifyView(View, String)` | A stable identifier for UI automation and accessibility tools. |

`ExtensionHost.API_VERSION` is 2. Components are placed in the screen's
content column, which already has the screen's side padding; give your view
its own vertical spacing with `dp`.

## UIKit (Swift)

Swift sources are compiled into the app's host module with the renderer, so
they can use the renderer's Swift types. The supported ones are:

| Kind | Protocol | Requirements |
|---|---|---|
| `file` | `MobileFileExtensionFactory` | `static name`, `static capabilities()`, `static valid(_:)`, `static make(_:identifier:source:focus:queue:respond:) -> MobileForegroundTask?` |
| `component` | `MobileComponentExtensionFactory` | `static name`, `static capabilities()`, `static make(payload:compact:emit:) throws -> MobileComponentExtensionView` (`view`, `update(payload:emit:)`, `dispose()`) |
| `service` | `MobileServiceExtensionFactory` | `static name`, `static capabilities()`, `static perform(payload:presenter:respond:)`, which responds once with a `MobileServiceExtensionResult` (`.completed(json)`, `.cancelled`, `.denied(message)`, `.unsupported(message)` or `.failed(message)`), and optionally `static cancel()`, which dismisses any UI and responds |

Service adapters that present action-only UI can also implement
`static perform(payload:presenter:context:respond:)`. Check
`MobileServiceExtensionContext.canPresent` on main just before presentation.
It requires the original admitted action and a current foreground generation.
Refuse action-only work in the overload without context. The default
implementation forwards to that overload for existing adapters.

File adapters may also use `MobileFileExtension`, `MobileFilePick`,
`MobileFileAccess`, `MobileFiles`, `MobileFileTask`, `MobileFileResult`,
`MobileForegroundFocus` and `MobileForegroundTask`; components may throw
`MobileComponentFailure` and read `MobileComponent.maximumPayloadBytes`. Other
renderer types are internal. The generated catalog checks each factory's
`name` and `capabilities()` keys against the manifest when the app starts.

A component factory can define `static operations() -> [String]` to list
supported modes under its capability in the renderer contract. The default
returns no modes. A component view can report `awaitingSystemPermission`
while an explicit OS permission prompt is in flight. The renderer then
retains it across app inactivity and disposes it on background or navigation.

Swift can only be compiled on macOS with Xcode. `extension check` checks the
factory declaration's text on any platform, not method signatures; the
[walkthrough](extension-walkthrough.md#ios) shows the `ios-sim` build that
compiles it on macOS.

## WebView (JavaScript)

The script runs once, same-origin and before the app connects. It pushes
exactly one definition onto the kind's array:

| Kind | Array | Required method |
|---|---|---|
| `file` | `window.__gofastr_file_extension_definitions` | `prepare(request)` returning chooser metadata, or `null` for an invalid request |
| `component` | `window.__gofastr_component_extension_definitions` | `mount(container, component, { open })` returning `{ update(next), dispose() }` |
| `service` | `window.__gofastr_service_extension_definitions` | `async perform(request)` returning `{ status: 'completed', result }` or `{ status, message }` |

Every definition has `name` (the manifest name) and `capabilities()`, which
reports exactly the manifest's capabilities. A service adapter that needs a
user gesture, such as a permission prompt or a picker, sets
`activation: true` and an optional `prompt`; the renderer then shows a
Continue button before calling `perform`. A registration mistake stops the
page with an error that names the library, its script and the fix.

Components render into `container`, which the renderer places in the
screen's content column with the screen's side padding. Use the inherited
font and `currentColor`, and the renderer's CSS custom properties for colour
when you need them. Components never receive raw URLs: call `open(key)` with a
key from the component's `destinations`.

The full file and component behaviour, including cancellation and
normalization, is in [compiled extensions](compiled-extensions.md) and
[rendering extensions](rendering-extensions.md).

## Testing without a device

| Check | Runs | Proves |
|---|---|---|
| `extensiontest.Check(t, Definition())` in `go test` | Registration, WebView publication, manifest, API version, core capabilities, Swift and Java declarations, and the WebView registration in Node when installed | The library is consistent |
| `nativeuitest.Open(...)`, `Action`, `FileResult`, `ServiceResult` | The real runtime and your Go policy, through the renderer protocol | Your continuation receives what your adapter returns, and bad results are rejected |
| `gofastr-native extension check --pkg ./app --java` | The same static checks for every library the app imports (without running package init), plus `javac` against the Android SDK and renderer | Java compiles against adapter API 2 |
| `go run ./cmd/preview` in an app made by `init` | The WebView renderer in headless or windowed Chromium | The WebView adapter mounts and runs in a browser |

None of these run Swift or Java on a device. Build the app with
`gofastr-native build --renderer native` for Android, or on macOS for iOS, and
try it on a device before calling a feature done.

## Versioning and migrating

`extension.APIVersion` changes only when a renderer contract above changes in
a way that breaks existing adapters. A library declares the API it was
written for in `"api"`. When an app's gofastr-native cannot compile that
version, `extension check`, `go test` with `extensiontest`, app startup and
`build` all fail with a message naming the library and the supported range.

### Migrating from API 1

API 1 is what gofastr-native v0.0.1 generated. To move a library to API 2:

1. Add `"api": 2` to the manifest.
2. In Java, change every `GofastrActivity host` parameter to `ExtensionHost
   host`, and replace renderer internals: `host.workers.execute` with
   `host.execute`, `host.main.post` with `host.post`,
   `host.deviceServices().choose` with `host.choose`,
   `host.deviceServices().capture` with `host.capturePhoto`,
   `Services.read` with `host.readBounded`, `Services.document` with
   `host.document`, and `JSON.object(...)` with `new JSONObject().put(...)`.
   Anything that needs a Context uses `host.activity()`.
3. Optionally move the Java into your own package and put the qualified class
   in `android.factory`.
4. If the library claims a core capability (`photos/v1`, `camera/v1`,
   `scanner/v1`), list it in `replaces`. A library that served `scanner/v1` as
   a file extension with stub callbacks becomes `"kind": "service"` with no
   callbacks.
5. Run `go test` with `extensiontest.Check` and `extension check --java`.
