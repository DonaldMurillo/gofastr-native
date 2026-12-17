# Media library (`gofastr.medialibrary/v1`)

`extension/medialibrary` is a compiled adapter API 2 service extension
(`gofastr.medialibrary/v1`) with no external dependencies. It
provides bounded, read-only Android `MediaStore` and iOS PhotoKit album and item inspection,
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
| `list-albums` | List accessible albums sorted by item count, title, and opaque ID. May prompt for library access on first use, only from a user action. | `maxAlbums`: `1..64`. |
| `browse-album` | Paginate items inside a previously listed opaque `albumId`. | `limit`: `1..32`, `offset`: `0..10000`. |
| `thumbnail` | Export a bounded JPEG or PNG thumbnail for a previously listed or staged opaque `assetId`. | `maxDimension`: `32..512`, `maxBytes`: `1..36864` (36 KiB raw so base64 + JSON stays within `extension.MaxServiceResult`, 64 KiB). |
| `pick-media` | Launch the system picker without requiring broad library access. Stage selected files privately and roll back the batch on failure. | `maxItems`: `1..16`, `maxItemBytes`: `1..64 MiB`, `maxTotalBytes`: `maxItemBytes..256 MiB`. |
| `release` | Delete one staged private asset (`assetId`) or all staged assets (empty `assetId`). | Single-asset release reports `0` or `1`. |

Each album or item metadata scan visits up to 4,096 asset rows across the
eligible collections, including rows it skips. Across picker requests, private
staging holds up to 16 files and 256 MiB. Release staged assets to free space
for subsequent selections.

### UIKit and PhotoKit

For album browsing, pass an app-specific purpose string when building for
iOS with `gofastr-native build`, `run` or `dev`. For example, a journal app
could use `--photo-library-usage "Browse albums to choose journal photos."`.
This sets `NSPhotoLibraryUsageDescription` in the generated Info.plist.
Omitting the flag or passing blank text leaves the key out, even when the
extension is registered. Scoped `pick-media` needs no purpose string.
Only `list-albums` requests authorization. If a prompt is needed but no
purpose string is configured, it returns `unsupported`. PhotoKit calls the
read grant `.readWrite`. The adapter performs no library writes.
The UIKit adapter reads the admitted-action context the host passes to
`perform` (an admitted action whose screen is still current and active).
Without it, `pick-media` settles as `cancelled` before presenting the picker,
and `list-albums` settles as `cancelled` instead of showing the authorization
prompt. `list-albums` still lists albums when access is already granted.
`access-status`, `browse-album`, `thumbnail` and `release` never prompt and
do not need an admitted action. The `perform` overload without a context
counts as not admitted. UIKit's `cancelled` outcome carries no message.

`access-status` never prompts. It maps undetermined to `none`, limited to
`partial`, authorized to `full`, denied or restricted to `denied`, and unknown
states to `unavailable`. With limited access, browse the synthetic Selected
album. [PhotoKit hides user albums under limited access](https://developer.apple.com/documentation/photokit/delivering-an-enhanced-privacy-experience-in-your-photos-app).
With full access the adapter examines up to 256 user collections, then the
Library collection with the remaining scan budget. Counts and pagination
cover supported formats in the scanned rows. Browsing returns newest
modifications first and uses zero for unknown byte counts.

Library handles use a process-local HMAC key. At delivery on the main queue,
the adapter checks the grant and re-fetches contributing assets under limited
access. If it cannot confirm visibility, it denies the result, clears library
handles, rolls back the pending batch and discards snapshots of assets no
longer visible to PhotoKit. Picker files copied directly from the system
provider remain independent of library access.
Refresh albums and items after a permission change. PhotoKit image and
resource requests disable network access. Missing local data can fail the
operation.

`PHPickerViewController` accepts multiple selections, including a mix of
photos and videos. The adapter streams visible PhotoKit resources and copies
other selections inside the system provider callback. The system controls
provider delivery. Private snapshots may contain original metadata. Only
generated names, random handles, media types, sizes and redrawn JPEG
thumbnails leave the staging layer. Paths, local identifiers, provider
errors and location metadata stay off the wire. Release snapshots when
finished. Release counts only confirmed removals. If deletion fails, retry
with the same handle or release all snapshots. Failed rollback deletions
still count against the budget and are retried on the next rollback, release
or staging request. Cancellation discards the pending batch. Termination
cleanup is best effort, with stale files cleared on the next staging
initialization.

### Core `photos/v1` `pick-media` (Android and iOS UIKit)

- For apps that only need multi-select mixed photo and video picking without
  album browsing or broad library permissions, core `nativeui` supports
  `photos/v1` `pick-media` (`FileRequest.MediaPick` with
  `device/photos.MediaPickRequest`) on native Android and native iOS UIKit,
  delivering ordered streamed `files.Handle` snapshots through `streambind`
  (Android) or `iosfilebind` (iOS UIKit). See
  [Android mixed photo and video picking](android.md#picking-multiple-photos-and-videos)
  and [UIKit mixed photo and video picking](../render/ios/docs/files.md#mixed-photo-and-video-picking-photosv1-pick-media).

### Android adapter API 2 notes

- `ExtensionHost.choose` delivers a single `Uri` per picker launch, so
  `pick-media` stages one user-selected item per invocation under adapter API 2
  (the pure-Java policy engine enforces multi-item batch bounds and rollback
  when multiple sources are supplied).
- The Android adapter reads the explicit-action flag that adapter API 2
  passes to `Extensions.ServiceFactory.perform` (true only for a current
  foreground user action). Without it, `pick-media` settles as `cancelled`
  before opening the system picker, and `list-albums` settles as `cancelled`
  instead of showing a permission prompt. `list-albums` still completes
  without an admitted action when library access is already granted.
  `access-status`, `browse-album`, `thumbnail` and `release` never show UI or
  prompts and do not need an admitted action. The `perform` overloads without
  the flag count as not admitted.
- The adapter also gates every operation on a resumed
  foreground hosting activity tracked through
  `Application.ActivityLifecycleCallbacks` plus
  `!isFinishing() && !isDestroyed()`, settling as `cancelled` when the hosting
  activity is not resumed.

## Android identifiers, permissions, and privacy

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
- **Native iOS (16+):** The UIKit host compiles `GofastrMediaLibrary.swift`
  and `MediaLibraryPolicy.swift` with the app.
- **WebView:** No adapter is bundled. Requests settle as `unsupported`.

## Verification

- **Swift checks:** `TestIOSMediaLibraryPolicy` exercises request bounds,
  title and MIME filtering, bounded copying, staging budgets, cancellation,
  queued selection changes, cleanup, which requests need an admitted action
  to start, and Go acceptance of Swift results.
- **Source contract:** `TestIOSMediaLibraryAdmittedActionGate` runs on any
  OS and checks the Swift source: the overload without a context forwards as
  not admitted, `pick-media` is refused before the busy check, the picker and
  the authorization prompt each sit behind `context.canPresent`, and listing
  with access already granted is not gated.
  On Linux, run as a non-root user to exercise read-only directory retries.
  `TestIOSMediaLibraryCompile` compiles the adapter with the UIKit renderer
  for arm64 when the iOS SDK is available on macOS.
- **NOT RUN:** Physical iPhone PhotoKit access, limited selection changes,
  picker and cloud-provider behavior, and VoiceOver.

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
