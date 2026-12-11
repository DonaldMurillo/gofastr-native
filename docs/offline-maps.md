# Offline maps

`extension/offlinemaps` provides the `gofastr.offlinemaps/v1` compiled device
service extension (adapter API 2) for bounded offline raster map tile packs on
native Android. Register `offlinemaps.Definition()` with
`nativeui.NewWithExtensions` and send typed requests through
`nativeui.ServiceRequest.Extension`.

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
  `http://`, userinfo, backslashes, whitespace, control characters, fragments,
  dot path segments, and unsupported `{...}` placeholders are rejected.
- **Attribution and names**: plain UTF-8 without control characters (`Name`
  1..96 bytes, `Attribution` 1..128 bytes).
- **Bounding box**: finite Web Mercator coordinates with
  `-85.0511 <= south <= north <= 85.0511` and `-180 <= west <= east <= 180`.
  `offlinemaps.TileCount` computes the deterministic Slippy Map tile count and
  enforces `1 <= count <= 512` before any network request starts.
- **Metered networks**: `allowMetered` defaults to `false`. On a metered
  connection, downloads settle as `denied` without fetching tiles unless the
  request opts in.

## Android adapter behavior

`GofastrOfflineMaps.java` implements `Extensions.ServiceFactory` using only
`ExtensionHost` and standard Android SDK API 24+ APIs (`HttpsURLConnection`
without redirects, `ConnectivityManager`, and app-private storage under
`context.getFilesDir()/gofastr-offlinemaps/`). The manifest declares
`android.permission.INTERNET` and `android.permission.ACCESS_NETWORK_STATE`.

`OfflineMapsPolicy.java` owns the pure-Java Slippy Map tile enumeration,
per-tile PNG/JPEG/WebP magic-byte verification, byte and pack-count limits,
metered-network gating, single-settlement, and lifecycle cancellation. Downloads
stage tiles and metadata in a `.tmp` directory and rename atomically into place
only after all tiles validate; cancellation, activity pause, owner loss,
disposal, invalid imagery, or budget overflow immediately delete the staging
directory. `clear` removes stored packs and sweeps any orphaned `.tmp`
directories.

iOS and WebView adapters are not included; renderers without a compiled adapter
settle requests as `unsupported`.

## Verification

- `GOWORK=off go test -count=1 ./extension/offlinemaps/... ./extension/extensionlint ./extension/extensiontest ./internal/repocheck`:
  covers manifest and contract checks (`extensiontest.Check`,
  `extensionlint.Static`), Slippy Map `TileCount` math and Go/Java agreement,
  all five operations, template and bounds rejection, `nativeui.NewWithExtensions`
  admission through `nativeuitest`, JVM execution of unmodified
  `OfflineMapsPolicy.java`, and `javac --release 11` compilation of
  `GofastrOfflineMaps.java` and `OfflineMapsPolicy.java` against the Android SDK
  and bundled renderer.
- `GOWORK=off go vet ./extension/offlinemaps/...` and
  `GOWORK=off GOOS=linux CGO_ENABLED=0 go vet ./extension/offlinemaps/...`.
- `GOWORK=off go run ./cmd/gofastr-native extension check --pkg ./extension/offlinemaps --java`.

Android emulator runs, physical-device offline map pack downloads over real tile
servers, and TalkBack checks are **NOT RUN**.
