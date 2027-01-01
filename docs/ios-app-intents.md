# iOS App Intents and Siri Shortcuts

A shortcut opens a registered Go screen in the foreground on iOS 16 or later.
For example, “Add a to-do in Starter” asks for a title and opens the editor.
The person can review the draft and tap Save. Opening the shortcut alone
doesn't create a record.

## Try the starter

From this repository on a Mac with Xcode and the iOS SDK, run

```sh
go run ./cmd/gofastr-native run --platform ios-sim --renderer native \
  --pkg ./examples/starter/starter --name Starter \
  --ios-app-intents ./examples/starter/cmd/shortcuts
```

See the [declarations](../examples/starter/cmd/shortcuts/main.go) and
[editor](../examples/starter/screens/screens.go). Use the same flag with
`build`, `dev --platform ios-sim` or a [signed device build](release.md).
The development loop watches both the app and the declarations command.
Omit the flag to leave the provider, Go binding, framework and metadata out
of the app. WebView, custom hosts and other platforms don't support the flag.

## Declare shortcuts

Put a small Go command in your module at `cmd/shortcuts/main.go`. The flag
`--ios-app-intents ./cmd/shortcuts` runs it with `go run` on the build Mac.
Use a trusted command that writes only its declarations to standard output.
Keep it independent of app startup, the database and device-only packages.
A dry run prints the command without executing it.

```go
package main

import (
    "log"
    "os"

    "github.com/DonaldMurillo/gofastr-native/nativeui/appintents"
)

func main() {
    shortcuts := appintents.Shortcuts{
        {
            ID: "create-task", Title: "Create Task", ShortTitle: "New Task",
            Description: "Review a new task.", SystemImage: "plus.circle",
            Phrases: []string{"Create a task in {app}", "Add a to-do in {app}"},
            Parameters: []appintents.Parameter{
                {ID: "title", Title: "Task"},
                {ID: "note", Title: "Note", Optional: true},
            },
            TargetRoute: "/tasks/new",
        },
        {
            ID: "open-pinned", Title: "Open Pinned Item",
            Phrases: []string{"Open my pinned item in {app}"},
            SystemImage: "pin", TargetRoute: "/pinned",
        },
    }
    if err := shortcuts.Write(os.Stdout); err != nil {
        log.Fatal(err)
    }
}
```

Register the target screens as usual. For a new task, read
`request.Values["title"]` and `request.Values["note"]` in the Go screen's
render function and use them as the initial field values. An existing draft
or retained editor can take precedence. Keep writes in an explicit action.
A render can run more than once, including during navigation preflight.

- Declare 1–10 intents. Keep each ID stable across releases so that saved
  shortcuts continue to refer to the same Swift type and parameters. IDs
  accept up to 64 ASCII letters, digits, periods, hyphens, underscores and
  colons. A lone period or two periods are reserved.
- Each intent has 1–10 unique phrases, up to 256 UTF-8 bytes each. Include
  `{app}` exactly once in each phrase. This becomes Apple's
  [application name placeholder](https://developer.apple.com/videos/play/wwdc2025/244/?time=580).
  Phrases may also include up to one `{$paramID}` placeholder referencing a
  declared enum or entity parameter. Other placeholders are rejected.
- Titles are plain text up to 128 UTF-8 bytes. The optional description is
  limited to 512 bytes. ShortTitle defaults to Title and SystemImage defaults
  to the SF Symbol `app`.
- Up to ten parameters (`ParamString`, `ParamBool`, `ParamInt`, `ParamEnum`,
  `ParamEntity`) become validated values. Their IDs must be distinct, must
  avoid the reserved key `row`, and cannot override fixed query keys.
  Required text must be nonblank. An omitted optional value adds no key.
  The complete percent-encoded route must fit in 2,048 bytes. Use a fixed
  local destination such as `/tasks/new?source=shortcut`. Parameters cannot
  replace the path or select an action.
- Treat input as untrusted. Check access in Go, including for pinned or
  account-specific records. Avoid secrets in metadata and values. Shortcuts
  may display them, and navigation state can retain the route.

## Richer manifests: enums, entities, background Siri actions, and controls

To declare `AppEnum` types, Spotlight-backed `AppEntity` types, background Siri
actions with spoken dialogs, or iOS 18+ Control Center / Lock Screen / Action
Button `ControlWidget`s, write an `appintents.Manifest` instead of a bare
`appintents.Shortcuts` slice (both formats are accepted by `--ios-app-intents`):

- **`Enums`**: finite choice types (up to 10 enums, 1–32 cases each) emitted as
  Swift `AppEnum` types with optional SF Symbol icons.
- **`Entities`**: up to 10 `AppEntity` + `EntityQuery` types backed by records
  published through `device/spotlight` (`spotlight/v1`) under the matching
  `Domain`. Set `SpotlightIndexed: true` to emit iOS 18+ `IndexedEntity`
  conformance alongside CoreSpotlight indexing.
- **`Mode: appintents.ModeBackground`**: sets `openAppWhenRun = false`,
  dispatches the declared `Action` on `TargetRoute` headlessly via the Go
  backend, and returns an optional spoken/visual Siri `IntentDialog` rendered
  from `Intent.Dialog` (supporting `{app}` and `{paramID}` placeholders).
- **`ParameterSummary`**: generates Shortcuts `Summary(...)` sentences from
  `{paramID}` placeholders.
- **`Controls`**: up to 8 iOS 18+ `ControlWidget` entries (`ControlButton` or
  `ControlToggle`) compiled into `Widget.appex` (`GofastrGeneratedControlsBundle`),
  with toggle state stored in the shared App Group (`gofastr-control-state-v1.json`).

For a unit test, call `intent.Route(values)` or `intent.Resolve(values, appName)`,
then `app.Resolve(route)` or `app.Render(ctx, route, nil)`. The builder checks
the declaration without starting your app. The running app checks that the
requested screen exists.

## Packaging and verification

The builder emits an `AppIntent` per declaration, any declared `AppEnum` and
`AppEntity` types, and one
[`AppShortcutsProvider`](https://developer.apple.com/documentation/appintents/appshortcutsprovider)
in the main UIKit executable, plus `GofastrControlWidgets.swift` inside
`Widget.appex` when `Controls` are declared. It gathers Swift constants and
runs Xcode's `appintentsmetadataprocessor` to produce `Metadata.appintents`
before signing. The generated actions use the in-process Go binding
(`IosintentbindRoute` and `IosintentbindResolve`).

During startup the renderer can hold one pending destination until capability
negotiation and activation. A second request cannot replace it. A warm launch
uses the same navigation checks as deep links. Shortcut completion means the
host accepted a request. A later navigation guard or failed startup can still
prevent display.

On a signed device, check that declared actions appear in Shortcuts and Siri,
run foreground and background intents with the app closed and open, verify
parameter encoding and retained drafts, test Control Center / Action Button
controls on iOS 18+, and rebuild without the flag to confirm the absence of
`Metadata.appintents`.
