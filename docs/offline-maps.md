# Offline maps

`extension/offlinemaps` provides the `gofastr.offlinemaps/v1` compiled device
service extension (adapter API 2) for bounded offline raster map tile-pack
storage on native Android. Register `offlinemaps.Definition()` with
`nativeui.NewWithExtensions` and send typed requests through
`nativeui.ServiceRequest.Extension`.

Stored packs are **storage only** for now: no renderer (including
[`extension/maps`](maps.md)) reads downloaded tile packs yet. When a map UI or
custom viewer displays tiles from a stored pack, the app must display the
pack's stored `attribution` alongside the map.

```go
bounds := offlinemaps.Bounds{
    South: 37.75,
    West:  -122.45,
    North: 37.80,
    East:  -122.40,
}
op, err := offlinemaps.Service(offlinemaps.Request{
    Operation:    offlinemaps.Download,
    Name:         "San Francisco Downtown",
    TileTemplate: "https://tiles.example.com/v1/{z}/{x}/{y}.png",
    Attribution:  "© Tile authors",
    Bounds:       &bounds,
    MinZoom:      10,
    MaxZoom:      12,
    MaxBytes:     4 << 20,
})
if err != nil {
    return nativeui.Result{}, err
}
return nativeui.Result{
    Service: &nativeui.ServiceRequest{ID: "offline-maps", Extension: op},
}, nil
```

Decode completed outcomes in the route's `Services` continuation with
`offlinemaps.DecodeResult(result.Extension)`. Non-completed outcomes
(`cancelled`, `denied`, `unsupported`, `failed`) reach the continuation without
running `AcceptService`.

## Operations

| Operation | Request fields | Completed result |
| --- | --- | --- |
| `download` | `name`, `tileTemplate`, `attribution`, `bounds`, `minZoom`, `maxZoom`, `maxBytes`, optional `allowMetered` | `pack` metadata (`id`, `name`, `attribution`, `bounds`, `minZoom`, `maxZoom`, `tileCount`, `bytesStored`, `complete`, `createdAtMillis`) |
| `list` | none | `packs` (at most 8 entries) and aggregate `totalBytesStored` |
| `status` | `packId` | `packId`, `found`, and `pack` when present |
| `delete` | `packId` | `packId` and `deleted` |
| `clear` | none | `deletedCount` and `sweptTempCount` |

## Bounds and safety rules

Both Go request/result validation and the native Android adapter enforce these
limits before starting network downloads or committing packs:

- **Opaque pack IDs**: `^mappack-[0-9a-f]{32}$`. No local OS paths cross the
  wire contract.
- **Pack and tile budgets**: at most 8 stored packs (`MaxPacks`), 512 tiles per
  pack (`MaxTilesPerPack`), 32 MiB per pack (`MaxPackBytes`), 256 KiB per tile
  (`MaxTileBytes`), and zoom levels `0` through `18` (`MaxZoom`).
- **Tile URL template**: strict credential-free `https://` URL of at most 512
  UTF-8 bytes with `{z}`, `{x}`, and `{y}` each appearing once in the path.
  `http://`, URL userinfo (`@`), backslashes, whitespace, control characters,
  fragments, literal `.`/`..` path segments, and unsupported `{...}`
  placeholders are rejected. Matching [`extension/maps`](maps.md), "credential-free"
  forbids URL userinfo only: IP literals, `localhost`, private hosts,
  percent-encoded dot segments (`%2e%2e`), and query-string API keys are
  accepted. Query strings are never persisted in pack metadata, and I/O errors
  return fixed non-sensitive messages without URLs, OS paths, or tile
  coordinates.
- **Attribution and names**: plain UTF-8 without control characters (`Name`
  1..96 bytes, `Attribution` 1..128 bytes).
- **Bounding box**: finite Web Mercator coordinates with
  `-85.0511 <= south <= north <= 85.0511` and `-180 <= west <= east <= 180`.
  `offlinemaps.TileCount` computes the deterministic Slippy Map tile count and
  enforces `1 <= count <= 512` before any network request starts.
- **Metered networks**: `allowMetered` defaults to `false`. On a metered
  connection, downloads settle as `denied` without fetching tiles unless the
  request opts in.
- **Privacy and provider terms**: the configured tile host receives every
  requested `{z}/{x}/{y}` coordinate, which reveals the geographic area of
  interest. Pack names, attribution strings, and geographic bounds are stored
  in plain text in app-private storage (`pack.meta`). Many raster tile
  providers restrict bulk prefetching or require a custom `User-Agent` header;
  the adapter sends the platform default `User-Agent`, so apps must confirm
  their provider's terms of service before enabling offline downloads.

## Android adapter behavior

`GofastrOfflineMaps.java` implements `Extensions.ServiceFactory` using only
`ExtensionHost` and standard Android SDK API 24+ APIs (`HttpsURLConnection`
without redirects, `ConnectivityManager`, and app-private storage under
`context.getFilesDir()/gofastr-offlinemaps/`). The manifest declares
`android.permission.INTERNET` and `android.permission.ACCESS_NETWORK_STATE`.
The adapter shares one process-wide `OfflineMapsPolicy` instance per canonical
storage root directory so recreating an activity cannot run overlapping writes
or exceed `MaxPacks`.

`download` requires an admitted foreground action and a resumed hosting
activity. The adapter overrides the adapter API 2
`ServiceFactory.perform(host, request, admittedAction, owner, result)`
overload. The renderer passes `admittedAction` as true only for a current
foreground user action, so a continuation or deferred reply settles
`download` as `cancelled` with a fixed message and opens no network
connection. A direct call through the overloads that carry no flag counts as
not admitted. If the activity is paused, stopped, finishing, destroyed, or
otherwise not resumed, `download` also settles as `cancelled` without opening
a network connection. `list`, `status`, `delete` and `clear` do not need an
admitted action.

`OfflineMapsPolicy.java` owns the pure-Java HTTPS tile fetch, Slippy Map tile
enumeration, per-tile PNG/JPEG/WebP magic-byte verification, byte and
pack-count limits, metered-network gating, single-settlement, and lifecycle
cancellation. Downloads stage tiles and metadata in a `.tmp` directory and
rename atomically into place only after all tiles validate (serialized with
cancellation so a cancelled download cannot commit). Cancellation, activity
pause, activity stop, or activity destruction settles immediately as
`cancelled`; the background worker deletes the `.tmp` staging directory when it
next reaches a cancellation check (up to the 5 s connect / 5 s read socket
timeouts, or longer against a slow streaming response; during that window new
requests fail as busy). Each lifecycle callback can cancel only the operation
that registered it. Parsing, I/O and platform failures return fixed messages
without exposing local filesystem paths or tile coordinates. `clear` removes
stored packs and sweeps orphaned `.tmp` entries, including dangling symbolic
links. Cleanup leaves link targets untouched.

iOS and WebView adapters are not included; renderers without a compiled adapter
settle requests as `unsupported`.

## Verification

- `GOWORK=off go test -count=1 ./extension/offlinemaps/... ./extension/extensionlint ./extension/extensiontest ./internal/repocheck`:
  covers manifest and contract checks (`extensiontest.Check`,
  `extensionlint.Static`), Slippy Map `TileCount` math and Go/Java agreement,
  all five operations, template/bounds/result rejection,
  `nativeui.NewWithExtensions` admission through `nativeuitest`, and two
  CI-runnable JVM fixtures on a standard JDK:
  - `TestAndroidOfflineMapsPolicyJVM` runs unmodified `OfflineMapsPolicy.java`
    covering HTTPS-only/no-redirect/200-only/declared-length/256 KiB streaming/
    cancel tile fetch checks, persistence across restart, busy refusal,
    post-last-tile cancel, commit-time `MAX_PACKS` recheck, tampered `pack.meta`
    rejection, fixed messages for I/O and dependency errors,
    traversal `packId` refusal, and `clear` orphan sweeping.
  - `TestAndroidGofastrOfflineMapsAdapterJVM` compiles and runs unmodified
    `GofastrOfflineMaps.java` and `OfflineMapsPolicy.java` against minimal
    Android stubs covering capability/operation discovery, bounds-key and
    required-key messages, a fixed message with no storage path, pack ID or
    tile coordinate when a tile write fails,
    metered/offline `ConnectivityManager` gating, single-settlement sink
    behavior, operation-scoped pause/stop/destroy callbacks with delayed
    removal, fixed messages for malformed bounds and executor rejection,
    live and dangling symlink cleanup, process-wide policy sharing across
    recreated factories, and the resumed-activity gate for `download`.
- `TestAndroidOfflineMapsCompileAgainstSDK` (`javac --release 11`) and
  `GOWORK=off go run ./cmd/gofastr-native extension check --pkg ./extension/offlinemaps --java`
  passed locally against SDK platform `android-36`. The compile test skips
  when it finds no SDK platform `android.jar`, and the `--java` check then
  reports Java compilation as not checked. CI runs `go test` without `-v`, so
  its log reports the Go package result and does not show whether this test
  compiled or skipped.
- `GOWORK=off go vet ./extension/offlinemaps/...` and
  `GOWORK=off GOOS=linux CGO_ENABLED=0 go vet ./extension/offlinemaps/...`.

Android emulator runs (`scripts/android_smoke.py --services`), physical-device
offline map pack downloads over real tile servers, metered/unmetered network
transitions on hardware, and TalkBack checks are **NOT RUN**.
