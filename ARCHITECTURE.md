# GoFastr Native architecture

Start with the [package map](README.md#layout) to find a renderer or
service. This guide describes which packages can depend on one another
and where to put a change.

## Import boundaries

A screen can run under several renderers because its Go definition only
describes the work. The renderer advertises what it can do and implements
the platform side. For example, the orientation request belongs in
[`device/orientation`](device/orientation), its admission and completion
belong in [`nativeui`](nativeui), and the activity that applies the preference
belongs in [`render/android`](render/android).

| Package or tree | Allowed dependencies within GoFastr Native |
| --- | --- |
| Shared helpers in `internal/{filebridge,localzone,privatefile,uitext}` | Other shared helpers |
| `behavior/` | Shared helpers and behavior packages |
| `device/`, including the private bridges `internal/{ocrbridge,sharebridge}` | Shared helpers and device packages |
| `extension` package | Shared helpers, behavior and device contracts |
| `nativeui/` | The previous layers and other nativeui packages |
| `render/nativeframe` package | The previous layers and their contracts |
| `tui/` module | Its own module only |

These packages stay independent of the main GoFastr module. Keep shared
helpers small. When moving code into a new helper, choose its layer in
[`internal/repocheck/layers.go`](internal/repocheck/layers.go) and add a
boundary case to the existing suite. An unclassified internal package
cannot be imported by the portable layers.

The remaining renderers, concrete extensions and `mobilehost` are adapters.
They can use the [public GoFastr seams](README.md#the-gofastr-version).
Commands and examples assemble these adapters. Keep imports pointing from
the applications to the adapters. The terminal adapter is `render/tui`
in the root module, so the independent terminal library stays usable on
its own.

`make repo-lint` and the release check parse production Go imports even
in files for a different OS or build tag. Tests and `testdata` can cross
boundaries. Keep the `nativeui/nativeuitest` driver out of production
layers and adapters.

## Follow a command

1. [`runtime.go`](nativeui/runtime.go) checks the protocol version and
   routes commands by connection, then by screen instance. Connection
   events can arrive without a screen. A screen command must match its
   owning connection.
2. [`runtime_hello.go`](nativeui/runtime_hello.go) negotiates an independent
   copy of the renderer advertisement. After attaching app events it
   removes unavailable operations, computes event flags and returns a
   clone of the final contract. An older renderer may omit an operation
   list. Preserve that distinction when filtering operations.
3. [`runtime_refresh.go`](nativeui/runtime_refresh.go) releases the session
   lock while calling the app, then checks route and draft ownership again.
   A view patch needs a matching base revision. A full screen remains the
   fallback when a patch cannot describe the change.
4. [`runtime_drafts.go`](nativeui/runtime_drafts.go) handles editor values,
   conditional persistence and ownership. [`behavior`](behavior) owns the
   editor state machine and storage interfaces. Checkpoint changes should
   include a restart or superseded-owner test in
   [the reliability suite](nativeui/runtime_reliability_test.go).
5. [`runtime_actions.go`](nativeui/runtime_actions.go) owns submissions,
   completion, replay receipts and effect acknowledgements. Keep the
   request identity through completion. A repeated request must never
   repeat a business operation while its receipt is retained. File,
   presentation and service continuations have their own
   [file](nativeui/runtime_files.go), [presentation](nativeui/runtime_presentation.go)
   and [service](nativeui/runtime_services.go) handlers.

The runtime owns session state. The window controller in
[`render/nativeframe`](render/nativeframe) owns navigation, timers and
live control buffers. For a new platform interaction, implement the
smallest applicable surface interface and exercise it with the controller
recorder before checking the native window.

## Test a change

- Test a request's wire spelling, valid cases and refusals in its device
  package. Test capability negotiation, missing operations and result
  settlement in the matching runtime suite. Exercise JSON commands with
  [`nativeuitest`](nativeui/nativeuitest) for app and extension flows.
- Extend an existing suite when one covers the same behavior. For reads
  outside the package import graph, add a `//gofastr:test-reads` directive
  with the repository-relative path in a test file. Verify the selection
  with `GOWORK=off go run ./cmd/affected -files path/to/input -format dir`.
- [Coverage floors](scripts/coverage-floors.sh) use each package's own
  Linux statements. Run `make coverage` to measure them. Add a floor
  about two percentage points below a repeatable result. Investigate
  lost tests or uncovered branches before changing a floor. A missing
  measurement for a selected package fails CI.
- Run the [local checks](README.md#run-the-tests). For platform behavior,
  follow the relevant [device guide](docs/running-on-devices.md) and record
  simulator and hardware evidence separately in the
  [status notes](docs/design/status.md).
