# Extension API reference (adapter API 2)

An extension is a Go package, usually in its own module, that adds native
behaviour to gofastr-native apps without changes to this repository. It
embeds a manifest and one adapter per renderer: Swift for UIKit, Java or
Kotlin for native Android and JavaScript for the WebView. Apps import the
package and select it; they write no Swift, Kotlin, Java or JavaScript.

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
| `ios.frameworks`, `ios.weakFrameworks` | Up to 16 system frameworks each, such as `CoreNFC` or `HealthKit`, linked with `-framework` or `-weak_framework`. Weak-link a framework the app must still start without. A name may not appear in both lists. |
| `ios.usageDescriptions` | Purpose strings keyed by an iOS usage key from `extension.IOSUsageKeys` (`NSContactsUsageDescription`, `NFCReaderUsageDescription`, `NSHealthShareUsageDescription` and the rest). The first library by name supplies each key the app does not already write; camera and microphone text must come from the app. |
| `ios.bind` | Up to 4 package-relative Go packages that gomobile binds beside the app for the generated native iOS host. Adapters with binding-independent Swift accept injected closures from the host, as capture does. |
| `android.factory` | A Java or Kotlin class with a public no-argument constructor. Use a fully qualified name in your own package, such as `acme.steps.v1.AcmeStepsV1Service`. A bare name means package `dev.gofastr.nativeui`, which only built-in extensions should use. |
| `android.sources` | Up to 16 `.java` and `.kt` files, in any mix. |
| `android.bind` | Up to 4 package-relative Go packages that gomobile binds beside the app, so the library's Java can call the library's Go. |
| `android.permissions` | `android.permission.*` entries merged into the app manifest. Health Connect permissions require the app to [supply a privacy policy activity](health.md#android-privacy-policy-activity). |
| `android.services` | Library-owned `android.app.Service` classes (qualified names allowed), with an optional `foregroundServiceType` such as `camera|location`. |
| `android.queries` | Up to 16 package-visibility entries for `<queries>`: a package name such as `com.example.scanner`, or an intent action whose last segment is upper case, such as `android.media.action.IMAGE_CAPTURE`. |
| `android.features` | Up to 16 `{"name": "android.hardware.nfc", "required": false}` entries for `<uses-feature>`. `required` defaults to false; a feature any selected library requires is required. Features the app template already declares are not repeated. |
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

`extension.TypedService[Req, Res]` and `extension.TypedComponent[Props]`
write that layer for you from Go structs. They build the `Definition`
callbacks and encode, validate and decode with the same rules:

```go
var steps = extension.MustTypedService[StepsRequest, StepsReading](assets)

func Definition() extension.Definition { return steps.Definition() }

// Read is what apps call; the result arrives as a typed reading.
func Read(days int) (*extension.ServiceOperation, error) { return steps.Operation(StepsRequest{Days: days}) }
func ParseResult(result string) (StepsReading, error) { return steps.DecodeResult(result) }
```

A request, result or props type with a `Validate() error` method (on the
value or the pointer) is checked on both sides. `Accept` adds a check that
needs the request and result together; `ExplicitAction` marks requests that
must come from a user action. `TypedComponent` gives `Component(id, props,
destinations)` and `DecodeProps`.

### Events from adapters

An adapter can send Go an event without a pending request: a sensor
reading, a hardware button, a finished background download. Subscribe with
the app's `nativeui.AppEvents`:

```go
events, cancel := appEvents.SubscribeExtension("acme.steps/v1")
defer cancel()
for event := range events {
	var reading StepsReading
	if event.Decode(&reading) == nil { /* ... */ }
}
```

The name must be a library the app selected, and each payload one JSON
object of at most 64 KiB (`extension.MaxServiceResult`); the runtime drops
anything else. Up to 64 events wait per subscriber, and a slow reader loses
the oldest. Swift sends with `MobileExtensionHost.emitEvent(extensionName:payload:)`
or `emitEvent(extensionName:encodable:)`; Java and Kotlin call
`host.emitExtensionEvent(name, JSONObject)`. Events need a native renderer
connected with app events; the WebView renderer does not deliver them.

### Generating wire types

`gofastr-native extension gen --pkg ./steps` reads the package's payload
structs and writes matching Swift `Codable` structs, Kotlin data classes and
Java classes with org.json helpers, named after the json tags.

| Go | Swift | Kotlin | Java |
|---|---|---|---|
| `string`, `bool` | `String`, `Bool` | `String`, `Boolean` | `String`, `boolean` |
| `int`, `int64`, `int32` | `Int`, `Int64`, `Int32` | `Long`, `Long`, `Int` | `long`, `long`, `int` |
| `uint`, `uint64`, `uint32` | `UInt`, `UInt64`, `UInt32` | `Long` | `long` |
| `float32`, `float64` | `Float`, `Double` | `Float`, `Double` | `float`, `double` |
| `[]byte` | `Data` (base64 on the wire) | `ByteArray` | `byte[]` |
| `json.RawMessage` | `JSONValue` | `Any` (an org.json value) | `Object` |
| `[]T`, `map[string]T`, `*T` | arrays, dictionaries, optionals | `List`, `Map`, nullable | `List`, `Map`, nullable boxes |
| a string or integer type with constants | an `enum` with raw values | an `enum class` with `wireValue` | an `enum` with `wireValue` |

Kotlin and Java hold unsigned integers in a `long` and reject negative
values and values above 2^63-1. An unknown enum value fails decoding, as a
missing required field does. `--lang` takes `swift`, `kotlin`, `java`, `all`
or a comma list. The default is Swift plus the manifest's Android language:
Kotlin when its Android sources are `.kt` files. `--skeleton` also writes an
adapter to start from: a Swift `MobileAsyncServiceExtensionFactory` or
`MobileSwiftUIComponentView`, and a Kotlin or Java factory.

An app selects libraries per app:

```go
app, err := nativeui.NewWithExtensions("/", []extension.Definition{steps.Definition()}, routes...)
```

Importing a package publishes its WebView asset; it does not select it, grant
a permission or bypass Go authorization.

## Native Android (Java or Kotlin)

Android adapters are compiled with the app against the Android SDK, without
Gradle. Java is compiled by `javac --release 11`. When a selected library
lists `.kt` sources, the build first runs `kotlinc` (JVM target 11) over the
Kotlin with every Java source visible, then `javac` with the Kotlin classes
on its classpath, so Kotlin and Java in one library can call each other.
`kotlin-stdlib` 2.1.21 is compiled against and dexed into the app, replacing
the stdlib that Play Billing brings. The CLI includes the pinned stdlib's
Apache-2.0 license and copyright in `assets/kotlin/` in the APK or AAB.

The compiler is the first of: `$GOFASTR_KOTLINC`, `kotlinc` on `PATH`, or
the pinned Kotlin 2.1.21 compiler jars from Maven Central, run with the
JDK's `java`. Each pinned jar is checked against its SHA-256. The build
downloads missing jars into the user cache (or `$GOFASTR_NATIVE_KOTLIN_CACHE`);
run `gofastr-native kotlin-toolchain` to fetch them ahead of time and
`gofastr-native kotlin-toolchain --check` to see what a build would use. The
stdlib always comes from the pinned jar.

A factory implements one interface from `dev.gofastr.nativeui.Extensions`
and may use only `dev.gofastr.nativeui.ExtensionHost` from the renderer.
Other classes in that package are renderer internals and can change in any
release. A Kotlin factory is a `class` (not an `object`) with a no-argument
constructor, since the generated catalog calls `new Factory()` from Java.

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
| `ServiceFactory` | `perform(host, JSONObject request, Consumer<JSONObject> result)` | once: `{"status":"completed","result":{...}}` (a JSON object) or another status with an optional one-line `message` of at most 512 bytes. A result from another thread is moved to main; a late or second one is ignored. `Extensions.ServiceResults.completed(json)`, `cancelled()`, `denied(message)`, `failed(message)` and `unsupported(message)` build these objects. |

The same factory in Kotlin:

```kotlin
package acme.steps.v1

import dev.gofastr.nativeui.ExtensionHost
import dev.gofastr.nativeui.Extensions
import java.util.function.Consumer
import org.json.JSONObject

class AcmeStepsV1Service : Extensions.ServiceFactory {
    override fun capabilities(host: ExtensionHost): Map<String, String> = mapOf("acme.steps/v1" to "available")

    override fun perform(host: ExtensionHost, request: JSONObject, result: Consumer<JSONObject>) {
        val typed = StepsWire.Request.fromJSON(request)
        host.execute {
            val reading = StepsWire.Reading(count = countSteps(typed.days))
            host.post { result.accept(Extensions.ServiceResults.completed(reading.toJSON())) }
        }
    }
}
```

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
the three-argument method. The renderer calls the five-argument overload
below for named services and for the core `scanner/v1` and `ar/v1` services, so
a replacement that overrides only the three-argument method never sees the
flag. Only named services receive `ownerLost`, `onPause`, `onStop` and
`dispose`.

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
| `lastActionID()` | Request ID of the most recent action, or empty if unavailable. |
| `leftSinceAction()` | Whether the app was paused, or this activity made, after the person's last action. The answer to that action must then not open the microphone or camera. |
| `requestExtensionPermissions(String[], Consumer<Map<String,Boolean>>)` | Runtime permissions after a user action; survives activity recreation. |
| `readBounded(InputStream, int)` | Read at most N bytes or fail. |
| `document(name, mediaType, bytes)` | The `file` object of a completed file result. |
| `dp`, `dark`, `ink`, `muted`, `background`, `accent`, `text(String, int)` | Match the renderer's spacing, colours and type. |
| `identifyView(View, String)` | A stable identifier for UI automation and accessibility tools. |
| `isPermissionGranted(String)` | Whether a runtime permission is granted now; never prompts. |
| `launchForResult(Intent, BiConsumer<Integer,Intent>)` | Start an activity and receive its result code and data inside the current file or service task, for activities that return more than a `Uri`. Throws `IllegalStateException` outside a task or while another activity is open. |
| `emitExtensionEvent(String, JSONObject)` | Send Go an event for `AppEvents.SubscribeExtension`; callable from any thread. |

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
| `service` | `MobileAsyncServiceExtensionFactory` | `static name`, `static capabilities()`, `@MainActor static performAsync(payload:presenter:context:) async throws -> MobileServiceExtensionResult`. The protocol supplies `perform` and `cancel()`. |

`MobileAsyncServiceExtensionFactory` lets a service adapter use Swift
concurrency. Its returned outcome settles the request once. A thrown
`MobileServiceExtensionError` (`.cancelled`, `.denied`, `.unsupported`,
`.failed`) settles with that outcome, `CancellationError` settles as
cancelled, a `DecodingError` fails as an invalid request, and other errors
fail with their `LocalizedError` description. `cancel()` cancels the running
task, and a new request cancels one still running.
`MobileServiceExtensionResult.completed(encodable:)` encodes a result type
with sorted keys:

```swift
enum AcmeStepsV1Service: MobileAsyncServiceExtensionFactory {
    static let name = "acme.steps/v1"
    static func capabilities() -> [String: String] { [name: "available"] }

    @MainActor
    static func performAsync(payload: String, presenter: UIViewController?,
                             context: MobileServiceExtensionContext) async throws -> MobileServiceExtensionResult {
        let request = try StepsWire.decode(StepsWire.Request.self, from: payload)
        return try .completed(encodable: StepsWire.Reading(count: try await countSteps(days: request.days)))
    }
}
```

`MobileSwiftUIComponentView` hosts SwiftUI as a component. It decodes each
payload as the props type, re-renders on `update`, sizes itself from the
SwiftUI content, and passes a `MobileSwiftUIComponentContext` with `compact`
and `emit(_:)`:

```swift
enum AcmeBadgeV1Component: MobileComponentExtensionFactory {
    static let name = "acme.badge/v1"
    static func capabilities() -> [String: String] { [name: "available"] }
    static func make(payload: String, compact: Bool, emit: @escaping (String) -> Void) throws -> MobileComponentExtensionView {
        try MobileSwiftUIComponentView(payload: payload, compact: compact, emit: emit) { (props: BadgeWire.Props, context) in
            Button("\(props.count) new") { context.emit("open") }
        }
    }
}
```

`MobileExtensionHost` gives Swift adapters the same services `ExtensionHost`
gives Android: `isDark()`, the `ink`, `muted`, `background` and `accent`
colours, `haptic(_:)`, `identify(_:_:)` for stable view identifiers, and
`emitEvent(extensionName:payload:)` for events to Go.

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
factory declaration's text on any platform; `extension check --swift`
type-checks the library's Swift against the UIKit renderer and the iOS
simulator SDK on macOS. The [walkthrough](extension-walkthrough.md#ios)
shows the `ios-sim` build that compiles and links it.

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

The renderer sends `gofastr:action` to `document` for each action it sends to Go. Its `detail` contains the request ID.
Use it to tell whether the person left the page since their last action.

The full file and component behaviour, including cancellation and
normalization, is in [compiled extensions](compiled-extensions.md) and
[rendering extensions](rendering-extensions.md).

## Testing without a device

| Check | Runs | Proves |
|---|---|---|
| `extensiontest.Check(t, Definition())` in `go test` | Registration, WebView publication, manifest, API version, core capabilities, Swift, Java and Kotlin declarations, and the WebView registration in Node when installed | The library is consistent |
| `nativeuitest.Open(...)`, `Action`, `FileResult`, `ServiceResult` | The real runtime and your Go policy, through the renderer protocol | Your continuation receives what your adapter returns, and bad results are rejected |
| `gofastr-native extension check --pkg ./app --android` | The same static checks for every library the app imports (without running package init), plus `kotlinc` and `javac` against the Android SDK and renderer (`--java` is the older name) | Java and Kotlin compile against adapter API 2 |
| `gofastr-native extension check --pkg ./app --swift` | `swiftc -typecheck` of each library's Swift with the UIKit renderer and the generated factory catalog, on macOS with Xcode | Swift compiles against adapter API 2 |
| `go run ./cmd/preview` in an app made by `init` | The WebView renderer in headless or windowed Chromium | The WebView adapter mounts and runs in a browser |

None of these run Swift, Kotlin or Java on a device. Build the app with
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
5. Run `go test` with `extensiontest.Check` and `extension check --android`.
