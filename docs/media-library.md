# Media library (`gofastr.medialibrary/v1`)

`extension/medialibrary` is a compiled adapter API 2 service extension
(`gofastr.medialibrary/v1`) with zero external Go or Android dependencies. It
provides bounded, read-only Android `MediaStore` album and item inspection,
bounded thumbnail export, scoped system-picker media staging, runtime
permission status reporting, and staged-asset cleanup without modifying core
`nativeui` or renderer packages.

## Operations and bounds

Register `medialibrary.Definition()` with `nativeui.NewWithExtensions` and
build typed requests with `medialibrary.Service(req)`. Every request and
completed result is strictly validated in Go (`DisallowUnknownFields` across
top-level and nested objects, per-operation allowed key checks, UTF-8 plain
text without control characters or path separators, and explicit numeric
bounds):

| Operation | Purpose | Key bounds |
| --- | --- | --- |
| `access-status` | Read current OS media library grant (`none`, `partial`, `full`, `denied`, `unavailable`) without prompting. | `kind`: `photo`, `video`, or `mixed`. |
| `list-albums` | List accessible `MediaStore` albums sorted by item count, title, and opaque ID. When access is `none`, prompts for declared photo, video, or legacy storage permissions that have not been requested. | `maxAlbums`: `1..64`. |
| `browse-album` | Paginate items inside a previously listed opaque `albumId`. | `limit`: `1..32`, `offset`: `0..10000`. |
| `thumbnail` | Export a bounded JPEG or PNG thumbnail for a previously listed or staged opaque `assetId`. | `maxDimension`: `32..512`, `maxBytes`: `1..36864` (36 KiB raw so base64 + JSON stays within `extension.MaxServiceResult`, 64 KiB). |
| `pick-media` | Launch Android's system picker via `ExtensionHost.choose` without broad library permissions, staging into an app-private cache directory with rollback on failure. | `maxItems`: `1..16`, `maxItemBytes`: `1..64 MiB`, `maxTotalBytes`: `maxItemBytes..256 MiB`. |
| `release` | Delete one staged private asset (`assetId`) or all staged assets (empty `assetId`). | Single-asset release reports `0` or `1`. |

Each album or item metadata scan visits up to 4,096 cursor rows across the
eligible collections, including rows it skips. Across picker requests, private
staging holds up to 16 files and 256 MiB. Release staged assets to free space
for subsequent selections.

### Adapter API 2 notes

- `ExtensionHost.choose` delivers a single `Uri` per picker launch, so
  `pick-media` stages one user-selected item per invocation under adapter API 2
  (the pure-Java policy engine enforces multi-item batch bounds and rollback
  when multiple sources are supplied).
- Adapter API 2 `Extensions.ServiceFactory.perform` does not receive Go's
  explicit-action flag. The Android adapter gates every operation on a resumed
  foreground hosting activity tracked through
  `Application.ActivityLifecycleCallbacks` plus
  `!isFinishing() && !isDestroyed()`, settling as `cancelled` when the hosting
  activity is not resumed.

## Opaque identifiers, permissions, and privacy

- **No OS paths or raw URIs on the wire.** Album IDs (`album-<32hex>`) and
  asset IDs (`media-<32hex>`) are derived with a random process-scoped
  HMAC-SHA256 key inside the shared process-wide `MediaLibraryPolicy`. Raw
  `MediaStore` row IDs, `content://` URIs, and filesystem paths never cross the
  wire, are never queried via `MediaStore.MediaColumns.DATA`, and are never
  logged. Unknown, fabricated, or path-traversal IDs are refused before
  touching `ContentResolver` or disk.
- **Path-free errors.** `IOException` and `SecurityException` messages from the
  OS are never forwarded into `ServiceResult.Message`; failures settle with
  fixed plain-text messages.
- **Android permissions.** The extension manifest declares
  `READ_MEDIA_IMAGES`, `READ_MEDIA_VIDEO`,
  `READ_MEDIA_VISUAL_USER_SELECTED` (Android 14+ partial access), and
  `READ_EXTERNAL_STORAGE` (API 24–32). Capability and operation discovery never
  checks or requests permissions. On Android 14 and later, the adapter checks
  each collection for selected rows independently and records permission
  prompts by media kind. A selected-photo grant leaves the first video
  request eligible to prompt. See [Android's selected-media permission
  guide](https://developer.android.com/about/versions/14/changes/partial-photo-video-access#handle-media-reselection).
- **Selected media changes.** Background workers detect selected access.
  The delivery callback gives a worker up to 100 ms to recheck the selected
  rows that contributed to album counts, item pages, and thumbnails.
  Thumbnails also check the row before and after loading. The callback checks
  runtime grants before publishing. If the grant narrows, a contributing row
  disappears, or the worker cannot verify visibility in time, the operation
  settles as `denied` and clears cached library handles. If a query times out
  in flight, a separate thread signals cancellation to the provider. While
  the query or cancellation is still running, delivery denies further
  selected-row checks, limiting in-flight verification to one shared worker.
  Refresh the album list before browsing again.
- **Lifecycle cancellation and recreation.** Active `MediaStore` queries and
  thumbnail loads cancel via `CancellationSignal` when the owning activity
  pauses, stops, or is destroyed. Queued results also cancel if the owner
  pauses before delivery, even if it resumes before the callback runs.
  Delivery cancels if the owning activity is finishing, destroyed, or no
  longer resumed. The shared policy preserves opaque ID lookups and enforces
  one operation at a time across activity recreation.
- **Privacy disclosure.** Album titles, media item metadata, exported
  thumbnails, and staged private files stay in-process on the device unless the
  Go application explicitly transmits them elsewhere.

## Platform support

- **Native Android (API 24+):** Supported via `GofastrMediaLibrary.java` and
  `MediaLibraryPolicy.java` compiled with the host renderer.
- **iOS and WebView:** No iOS or WebView adapter is bundled; apps omit the
  capability on those targets and service requests settle as `unsupported`.

## Verification

- **Go contract and runtime tests (`extension/medialibrary`):**
  `extensiontest.Check`, `extensionlint.Static`, request/result validation and
  mutation guards, unknown-field and traversal rejection, and
  `nativeui.NewWithExtensions` end-to-end admission through `nativeuitest`.
- **CI-runnable JVM checks (standard JDK):**
  - `TestAndroidMediaLibraryPolicyJVM` runs unmodified `MediaLibraryPolicy.java`
    against `testdata/MediaLibraryPolicyTest.java` (albums, pagination, opaque
    ID isolation, traversal/unknown-ID refusal, thumbnail bounds and header
    checks, staging byte-budget rollback, API 24–34+ permission classification,
    busy guard, lifecycle cancellation, and path-free I/O error sanitization).
  - `TestAndroidGofastrMediaLibraryAdapterJVM` compiles and runs unmodified
    `GofastrMediaLibrary.java` and `MediaLibraryPolicy.java` against minimal
    Android stubs (capability/operation advertisement, permission prompting and
    denial per media kind, selected-row removal and activity finish at final
    album, item, and thumbnail delivery, visibility check timeouts before and
    during a provider query, shared worker availability, sticky pause
    cancellation, worker-only provider queries, resumed-activity gate,
    owner-specific pause/stop/destroy filtering,
    single-settlement delivery via `host.post`, process-wide policy sharing
    across activity recreation, and picker cancel recovery).
- **Local Android SDK compile (`TestAndroidMediaLibraryCompileAgainstSDK` and
  `gofastr-native extension check --pkg ./extension/medialibrary --java`):**
  Compiles unmodified `GofastrMediaLibrary.java` and `MediaLibraryPolicy.java`
  against the host Android renderer and local `android-36` `android.jar`
  (`--release 11`). **SKIPPED in CI** when no Android SDK is installed.
- **NOT RUN:** Android emulator runtime, physical-device `MediaStore` queries
  and scoped storage / Android 14+ partial access permission prompts, and
  TalkBack checks.
