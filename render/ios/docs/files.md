# UIKit typed files adapter

`GofastrFiles.swift` contains the optional `files/v1` wire model, bounded file
access, filename sanitation, result encoding, and one-shot delivery state.
`GofastrFileStreams.swift` contains the Foundation-only `GofastrIOSFileStreams`
bridge adapter, `DescriptorSnapshot` modification detection, and bounded chunked
streaming (`MobileFileStream`) for `StreamPick`, `MultiPick`, `FolderPick`,
`StreamExport`, `MediaPick`, and `ReopenBookmark`.
`GofastrFolderImport.swift` implements bounded descriptor-pinned folder import
(`MobileFolderImport`, `MobileFolderPickerPresenting`, and `MobileFolderImportTask`).
`GofastrBookmarks.swift` implements persistent app-private document bookmarks
(`MobileBookmarkStore` and `MobileBookmarkRollbackGuard`).
`GofastrFileController.swift` owns `UIDocumentPickerViewController` delegates
and bookmark task lifecycle. `GofastrForeground.swift`
coordinates one file task or presentation across every controller sharing the
host, preserving the originating editor and focus through presentation/file
chains. Native iOS builds bind `render/ios/iosfilebind` alongside the app
package; renderer `*.swift` files remain ordinary embedded Swift library code.

## File cards and editor navigation

`GofastrAttachments.swift` decodes optional `screen.attachments` and supplies
Dynamic Type file cards with full-row controls and stable accessibility IDs
`native.attachment.<id>`. Cards contain metadata and a local destination, never
file bytes/paths. The note composes cards below its body; returning refreshes
cards and photos without replacing text controls, the baseline, or the session.
Plain-text detail previews are supplied by Go, not parsed by the renderer.

Direct card navigation blocks pending/unknown saves and requires a successful,
durably stored checkpoint before leaving a dirty editor. Go action-driven
forward navigation enforces the same draft requirement in the shared runtime.
Neither path saves the note or discards newer text as a side effect.

## Wire and lifecycle

- `MobileResponse.files` and `MobileReply.fileId` are optional. Old responses and
  replies still decode unchanged; a legacy backend gets an explicit unsupported
  error rather than attempting a local continuation.
- Exactly one `pick`, `export`, `streamPick`, `multiPick`, `folderPick`, `streamExport`,
  `pickBookmark`, `reopenBookmark`, `forgetBookmark`, `listBookmarks`,
  `mediaPick`, `extension`, or optional `photo` is accepted. Photo acquisition shares the
  file result/lifecycle; see [photos.md](photos.md) for its bounded JPEG,
  camera permission, metadata, and device-acceptance contract. Legacy inline
  `pick` uses `forOpeningContentTypes:asCopy:true`; streamed `streamPick`,
  `multiPick`, and `pickBookmark` use `forOpeningContentTypes:asCopy:false`
  (with `allowsMultipleSelection = true` for `multiPick`). `folderPick` uses
  `UIDocumentPickerViewController(forOpeningContentTypes: [.folder])` with
  `allowsMultipleSelection = false`. Inline `export` uses
  `forExporting:asCopy:true`. Streamed export opens a folder picker in place
  and starts reading the source only after a folder is selected. Extension
  filters are normalized and checked again after selection.
- When `GofastrIOSFileStreams` is supplied by the generated host, `hello`
  advertises `files/v1` operations `["stream", "multi-import", "bookmarks",
  "folder-import"]`. If an older Go runtime rejects `folder-import`,
  `MobileHelloNegotiation` selectively downgrades `folder-import` while
  preserving `["stream", "multi-import", "bookmarks"]` (then strips `bookmarks`,
  then `multi-import` if an even older runtime rejects them), without dropping
  unrelated capabilities or operations. `MobileHost` records negotiated support
  (`supportsBookmarks`, `supportsFolderImport`, `supportsMediaPick`) on the
  active contract and refuses non-negotiated requests as `unsupported`.
- Streamed multi-file import preserves picker selection order, pairs
  `startAccessingSecurityScopedResource()` /
  `stopAccessingSecurityScopedResource()` via `defer` for every selected URL,
  revalidates leaf filenames, lowercase extensions, regular files (`O_NOFOLLOW`
  + `fstat` `S_IFREG`), file count (`1..MaxFiles`), per-file `MaxBytes`, and
  combined `MaxTotalBytes` before and during 32 KiB chunked streaming, and
  rejects invalid batches whole (calling `Release` to discard all scratch files
  without calling `FinishMultiImport`). Backgrounding cancels a transfer
  before its result is submitted. A submitted result keeps its ticket until Go
  can admit it. If the ticket is revoked before admission, Go settles the
  queued completion as cancellation without invoking the app continuation.
- A picker refused by the foreground coordinator sends a failed result. A
  streamed picker reply that crosses a suspension or comes from an unattached
  screen sends cancellation without presenting. The suspension check starts
  when the action or continuation is sent, including when the scene resumes
  before the first reply or `complete` recovers a lost reply. A removed owner cancels its
  active file task and closes the Go screen after the in-flight command
  settles, including any file task admitted by a late `complete` reply.
- Only the opaque `fileId` returned by read-only `complete` identifies a task.
  The app-authored `files.id` is not a path, action, or runtime identity.
- Each delegate/preparation outcome writes `file-result` once with a fresh
  request ID, that opaque `fileId`, `fileResult`, and current values/revision.
  Outcomes are `completed`, `cancelled`, `denied`, `unsupported`, or `failed`.
  Inline import completion contains `{name,mediaType,data}`. Streamed
  outcomes contain only the status. Export completion returns no bytes, URLs,
  or destination paths.
- A submitted outcome is never retried. A streamed completion explicitly
  rejected before admission can be followed by a cancellation with a fresh
  request ID. The read-only `complete` settlement handles results and
  continuation effects, including after an uncertain transport failure.
  Picker dismissal/transition completion precedes continuation application and
  focus restoration. Foreground work blocks leaving and new actions, without
  rebuilding fields, replacing marked text, or clearing local editing buffers.
- Cancellation and adaptive dismissal are de-duplicated against selection and
  read completion. A permission error maps to `denied`; unsupported file kinds
  and extension mismatches map to `unsupported`; local I/O/size failures map to
  `failed`. UIKit exposes cancellation/selection delegates, not a general file
  provider failure callback: provider errors handled inside its UI cannot be
  independently classified by this adapter.

## Streamed export

The worker pairs security-scoped access for the selected folder and coordinates
the write. It stages chunks in a temporary directory inside that folder and
moves the completed file into place after the source reaches EOF and the
destination handle closes. An existing filename fails the export and is
preserved. Cancellation before publication removes staging without publishing
a file. Once publication begins, the worker reports whether the move succeeded,
including if the scene suspends while the provider is finishing the move.
Locking the exporting screen immediately dismisses its picker and revokes its
editor and file ticket. If the source reached clean EOF, Go retains a bounded
status-only settlement for that export so UIKit can report the move outcome
using the original instance and file IDs. The runtime reserves up to 128
receipts separately from live screens. At capacity it reclaims a settled
receipt first. If every receipt is pending, it replaces the oldest one.
A new Files task uses its own worker while the retired provider finishes.
The retired screen sends neither editor values nor raw numeric drafts. The
runtime rejects either on a revoked export. The screen applies no continuation,
announcement, or focus change. Cancelling the folder picker leaves the source
unopened.

## Bounded inline handoff

Inline imports and exports are capped at **1 MiB (1,048,576 bytes)**. The
adapter hands the entire bounded buffer to Go as base64, not chunks; base64 adds roughly
one third to the payload size. A pick's smaller `maxBytes` is also enforced
(zero allows only empty files). Invalid limits/requests fail locally.

Security-scoped access, coordinated reading, MIME metadata lookup, and base64
encoding run on a serial background file queue. Import reads at most
`maxBytes + 1` bytes, never relying on provider-reported file size. Directories
and symlinks are rejected. The selected name is a sanitized last path component;
MIME is best effort with an `application/octet-stream` fallback. No arbitrary
file URL/path is included in commands. Export validates bounded base64 before
writing into a unique private temporary directory, sanitizes the leaf name, and
removes the directory after picker settlement/dismissal or preparation failure.

## Persistent document bookmarks

`GofastrBookmarks.swift` persists opaque `bm-<32 hex>` identifiers (capped at
32 entries and 256 KiB) in `document_bookmarks.json` inside an app-private
`0700` directory via atomic `0600` temp file + `fsync` + `renameat`, excluded
from backups. `PickBookmark` presents `UIDocumentPickerViewController(...,
asCopy: false)` so iOS provides a live security-scoped URL, pairs
`startAccessingSecurityScopedResource()` /
`stopAccessingSecurityScopedResource()` via `defer`, validates the selected
regular file via component-wise `O_SEARCH | O_DIRECTORY | O_NOFOLLOW` traversal
and `openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK)` + `fstat` (`S_IFREG`) +
`F_GETPATH` (rejecting symlinks, ancestor symlinks, directories, FIFOs, Finder
aliases, and packages), and stores iOS bookmark data (`URL.bookmarkData(options:
.minimalBookmark, ...)`) alongside canonical path and `(st_dev, st_ino)` file
identity. `ReopenBookmark` resolves the stored bookmark (`URL(resolvingBookmarkData:options:[], ...)`),
pairs security-scoped access, coordinates the read via `NSFileCoordinator`,
revalidates file identity via `O_SEARCH | O_NOFOLLOW`, refreshes stale bookmark
data atomically when `isStale` is true, and streams directly from the validated
file descriptor into `iosfilebind` with `MaxBytes` enforcement. `ListBookmarks`
probes live `active`/`revoked`/`expired` status without reading file bytes;
`ForgetBookmark` removes entries atomically and is idempotent. Corrupt store
files fail closed without clobbering disk state. Newly persisted bookmarks are
rolled back synchronously if `PickBookmark` is cancelled (by user, backgrounding,
owner/screen loss, privacy lock, or host teardown) or rejected by Go before
settlement, and teardown drains in-flight bookmark persistence cleanly.

## Verification and next time

Run `GOWORK=off go test ./cmd/gofastr-native ./render/ios/... ./nativeui`
and `GOWORK=off go vet ./...`.
The command package typechecks all bundled UIKit sources without Go bindings;
the renderer package executes actual Swift DTO, bounded I/O, filename, export,
permission mapping, and duplicate-callback state regressions on macOS.
Picker delegate checks exercise suspension after a successful submission,
owner loss before selection, export cancellation without a source read, and
locking the exporting owner during a blocked move and after publication but
before callback delivery. The blocked-move check selects a file in a new
picker and requires the import to finish before releasing the export.
Go checks cover revocation before result admission, status-only settlement
after privacy lock, lock screen admission at `MaxSessions=1`, and receipt
eviction at capacity. Source contract checks guard shared foreground
ownership, one-write/read-only-settle ordering, optional DTOs, and the
existing system-alert delegate fix.

On November 5, 2026, a fresh bound simulator build displayed the synthetic private
`files-qa.txt` card and opened its native detail/text preview via accessibility. The fixture
entered through the public Go file-result protocol, not a picker selection.
Fresh provider import/export GUI acceptance remains incomplete: coordinate
control returned `noWindowsAvailable`, while toolbar actions were missing from
the available accessibility tree. This does not replace the earlier acceptance
or prove that the current provider UI works.

Next time, exercise a fresh bind/link/launch on simulator or device before
claiming picker acceptance: test local/iCloud/provider import, multi-file
selection ordering and limits, export completion and cancellation, oversize
input, permission failure, presentation/file chains, dirty-editor IME/caret
retention, and navigation blocking. Interactive iOS Simulator runs, interactive iOS Simulator Files picker runs,
physical iOS device Files app multi-selection and persistent bookmarks,
iCloud/third-party File Provider security-scoped bookmarks, and VoiceOver
acceptance are **NOT RUN**. Automated typechecking,
optimized simulator compilation, Mac Catalyst UIKit checks, and Foundation
checks do not establish those UIKit/provider behaviors. Never assign an adaptive
`presentationController.delegate` to `UIAlertController`; that runtime
assertion remains guarded in the presentation adapter.

## Bounded folder import (`files/v1` `folder-import`)

`GofastrFolderImport.swift` implements bounded folder import (`FileRequest.FolderPick`
/ `files.FolderPick`) on native iOS UIKit:

- **Capability advertisement and gating:** Advertised under `files/v1` alongside
  `stream`, `multi-import`, and `bookmarks` only when `GofastrIOSFileStreams` is
  wired. iOS WKWebView hosts never advertise `folder-import` and refuse requests
  as `unsupported`. `MobileHelloNegotiation` selectively strips only
  `folder-import` when an older Go runtime rejects it, and `NativeScreenController`
  gates execution on `host.supportsFolderImport` and an explicit admitted
  foreground screen action (never while locked, backgrounded, or over an
  uncertain editor).
- **Picker and lifecycle:** `MobileSystemFolderPickerPresenter` (behind the
  injectable `MobileFolderPickerPresenting` seam) presents
  `UIDocumentPickerViewController(forOpeningContentTypes: [.folder])` with
  `allowsMultipleSelection = false`. Single active foreground slot, single
  settlement, and clean cancellation on user cancel, swipe-to-dismiss, owner
  departure, privacy lock, scene backgrounding (`didEnterBackground`), or host
  teardown. Security-scoped resource access is paired on every exit path via
  `defer`, and no OS paths ever appear on JSON wire messages.
- **Two-phase descriptor-pinned streaming (off the main thread):**
  - Resolves root ancestors component-by-component with
    `O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC` (handling `0111`
    execute-only ancestors safely while rejecting symlinked ancestors,
    symlinked roots, non-directories, and package roots) and verifies
    `F_GETPATH` fails closed.
  - Phase 1 walks directories with `openat(..., O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)`
    and `fdopendir`/`closedir` (keeping open FDs bounded at `<= MaxFolderDepth + 2`),
    respects `recursive` and `MaxFolderDepth == 4` (skipping deeper subtrees and
    package bundles such as `.rtfd`, `.pages`, `.bundle`), enforces the 8,192-entry
    scan cap, filters extensions case-insensitively, rejects symlinks, FIFOs,
    sockets, devices, and Finder aliases (`entryResourceFlags` fails closed on
    errors or missing values), sorts deterministically by UTF-8 relative POSIX
    path, allows zero-byte files at exact total budget, and captures
    `DescriptorSnapshot` `(st_dev, st_ino, st_size, st_mtimespec, st_ctimespec)`.
  - Phase 2 holds verified ancestor FDs, coordinates each file read off the main
    thread via `NSFileCoordinator` (`.withoutChanges`, ignoring the callback URL),
    opens via `openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)`,
    verifies `S_IFREG`, checks `fgetxattr(fd, "com.apple.FinderInfo", ...)` for
    `kIsAlias` (`0x8000`) plus fail-closed `F_GETPATH` resource inspection, and
    streams in 32 KiB chunks through `iosfilebind`, verifying `DescriptorSnapshot`
    pre-copy and post-EOF before `FinishImport`. Go-side cancellation
    (`checkTransferActive()`) is checked before `discard()` in error paths so
    Go-side cancellation maps to `cancelled` while permission errors map to
    `denied` and policy/modification errors map to `failed`, rolling back all
    staged scratch files whole on any error or cancel.
- **Verification:** Go, executable Swift, and Mac Catalyst UIKit checks cover
  `device/files` and `nativeui` `"uikit"` admission/refusal/forged outcomes,
  `inspect` profile parity, zero-warning iOS Simulator SDK typecheck, flat and
  recursive traversal (depth 4, UTF-8 sort, 0-byte exact budget, count/size/scan
  caps), security hardening (symlinks, `0111` ancestor, `0000` denied file,
  packages, Finder aliases + TOCTOU xattr check, fail-closed resource flags,
  FIFO, mid-copy growth and same-size in-place overwrite, `NSFileCoordinator`/
  `NSFilePresenter` coordination, Go-side cancellation before commit, balanced
  security-scoped access), Mac Catalyst presenter lifecycle, and end-to-end
  `iosfilebind` + `nativeui.Runtime` streaming. Interactive iOS Simulator and
  physical iPhone `UIDocumentPickerViewController` folder selection, iCloud and
  third-party File Provider folders, and VoiceOver checks are **NOT RUN**.

## Mixed photo and video picking (`photos/v1` `pick-media`)

`GofastrMediaPicker.swift` implements bounded multi-select mixed photo and
video picking (`FileRequest.MediaPick` / `photos.MediaPickRequest`) on native
iOS UIKit without duplicating the single-photo `extension/photos` adapter or
requesting broad `PHPhotoLibrary` access.

- **Capability advertisement and downgrade:** When `GofastrIOSFileStreams` is
  wired, native UIKit advertises `photos/v1` as `available` with operation
  `pick-media` (preserving `library` alongside `pick-media` when
  `extension/photos` is compiled in). iOS WKWebView hosts and builds without
  `files/v1` `stream` never advertise `pick-media`. `MobileHelloNegotiation`
  selectively strips `pick-media` when an older Go runtime rejects it
  (preserving `library`/`save` and all `files/v1` operations, or marking
  `photos/v1` `unavailable` when `pick-media` was its only operation).
  `MobileHost.supportsMediaPick` gates execution on negotiated support.
- **Picker and temporary-file rules:** `PHPickerViewController` (behind an
  injectable `MobileMediaPickerPresenting` seam) uses `selection = .ordered`,
  `selectionLimit = maxItems` (`1..10`), `preferredAssetRepresentationMode =
  .current`, and filters matching `Kinds` (`.images`, `.videos`, or both).
  Selected providers are processed sequentially in picker order off the main
  thread; every provider temporary file is opened with `O_RDONLY | O_NOFOLLOW |
  O_NONBLOCK`, verified with `fstat` (`S_IFREG`), validated, normalized or
  streamed, and metadata-probed completely before `loadFileRepresentation`'s
  completion handler returns.
- **Container and photo validation:** Video sniffing matches
  `device/photos/media.go` 1:1 (strict ISO-BMFF `ftyp` bounds, printable ASCII
  brands with zero-slot skipping, `qt  ` as `video/quicktime`, allowlisted MP4
  video major brands, rejection of still-image and audio brands such as `heic`,
  `mif1`, `avif`, and `M4A ` in both major and compatible slots, and strict
  EBML WebM `DocType == "webm"` verification). Videos stream directly from the
  validated file descriptor in `<= 32 KiB` chunks into `iosfilebind` without
  buffering the whole video in memory, with optional bounded `AVURLAsset`
  dimensions and duration metadata. Photos validate headers and decoded
  dimensions unconditionally (even when `MaxImageDimension == 0`), cap
  dimensions to `MaxImageDimension` when set, normalize JPEG/PNG and iOS
  HEIC/HEIF photos via ImageIO/CoreGraphics sRGB redrawing to strip EXIF, GPS,
  and camera metadata, and stream validated bytes into `iosfilebind`.
- **Atomicity and privacy:** Any validation error, per-item or combined byte
  overflow, item-count violation, user cancellation, scene backgrounding,
  privacy lock, owner loss, or host teardown cancels and releases the
  `iosfilebind` session without calling `FinishMultiImport`, cleaning up all
  staged scratch files and settling once. No OS paths, file URLs, or `PHAsset`
  identifiers cross the wire.
- **Verification:** Go tests cover `nativeui` `"uikit"` admission, refusal when
  `pick-media` or `files/v1` `stream` is missing, refusal on `"webview"` and
  desktop renderers, continuation/file-drop refusal, `revokedExport.settle`
  rejecting `Media`, and `inspect` profile parity. Executable Swift and Mac
  Catalyst UIKit tests cover `hello` advertisement and selective downgrade,
  ISO-BMFF/EBML parity, unconditional photo validation, HEIC-to-JPEG
  normalization with EXIF/GPS stripping, ordered multi-chunk streaming through
  real `iosfilebind` + `nativeui.Runtime`, byte/count caps, cancellation,
  backgrounding, owner loss, privacy lock, and zero-warning iOS Simulator SDK
  compilation. Interactive iOS Simulator and physical iPhone
  `PHPickerViewController` runs, iCloud Photos downloads, HEIC/ProRes camera
  roll assets, and VoiceOver checks are **NOT RUN**.

## PDF previews and system printing

`GofastrPDFPreview.swift` implements **Preview PDF** for both direct
`Screen.FilePreview` and `gofastr.media/v1`. Mounting and updating a
closed control leave it idle. The window owns the only viewer and its serial
worker. Switching controls or suspending the viewer clears the page bitmap
and fences stale callbacks. An active CoreGraphics draw holds the worker
until it returns, including after cancellation or timeout.

On back navigation or foreground resume, negotiated screens refresh media
with `render-media` on their current instance. UIKit includes the current
editor buffer revision because older runtimes check it before rejecting
unknown commands. The read retains the renderer contract used to
create PDF payloads and keeps the editor mounted. On an explicit
`invalid_request` reply with “Unknown mobile command.”, UIKit uses the legacy
route render with current screen values. Other command failures report a
refresh error.
A direct viewer resumes its previous page only when the refreshed attachment
ID, PDF metadata, and bytes still match. Changed documents start at page one
and missing attachments close the viewer. Disposed media components close
their viewer.

`GofastrPrint.swift` implements `print/v1` (`pdf` operation) through
`GofastrServiceRunner` and the shared `MobileForegroundCoordinator` slot. It
advertises `print/v1` as `available` (with operation `pdf`) only when
`UIPrintInteractionController.isPrintingAvailable` is true, validates the
in-memory PDF via `CoreGraphics` before presenting `UIPrintInteractionController`
through the injectable `MobilePrintPresenter` seam, sanitizes the job name to
`<= 128` UTF-8 bytes without control characters, enforces a single active print
task and single settlement, and cancels/dismisses cleanly on owning screen
departure, sheet close, or app backgrounding. `MobileHelloNegotiation` strips
`pdf-preview/v1`, `print/v1`, `lifecycle/v1`, or `operations` cleanly when
connecting to older Go runtimes. Route preflight uses the capability support
returned in the `hello` contract and honors requirements that allow fallback.
If a legacy reply omits the contract, preflight uses the capabilities from
the successful request. Cold links queue without probing device
capabilities. Both the original requirements and the current screen must pass
preflight against the accepted capabilities before opening.

The macOS Swift fixtures cover CoreGraphics rendering and bounds, worker
cancellation and timeout, and controlled print results. Run the mounted UIKit
regressions on a selected simulator using
`GOWORK=off GOFASTR_PDF_UIKIT_DEVICE=<simulator-id> go test ./render/ios -run '^TestPDFPreviewUIKitMounted$' -count=1`.
They check direct and media preview activation, window ownership, refresh and
page retention on a mounted controller, ordinary attachment updates on a
downgraded runtime after editor checkpoints, and link admission against a
Go-generated contract without draft support. The test app provides a window
scene and application bundle for the renderer and notification APIs.
Interactive iOS Simulator PDF preview and system print sheet, physical iOS
device PDF preview and AirPrint, and VoiceOver checks are **NOT RUN**.
