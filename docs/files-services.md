# Typed file services

The single Notes application now demonstrates **import, export, and private
attachments** using shared Go screen/action definitions. UIKit, AppKit and the
mobile WebView renderer consume the same `nativeui.FileRequest`. Application authors
write no JavaScript, Swift, HTML, CSS, or screen templates. The separate
[photo capability](photos-services.md) also uses this lifecycle and private
storage. Native Android uses the Storage Access Framework; see
[Android](android.md).

## Application API

An action returns a picker request and the route registers its typed Go
continuation, following the same model as presentation behaviors:

```go
nativeui.Route{
    Path: "/files",
    Screen: renderFiles,
    Actions: map[string]nativeui.Handle{
        "import": func(context.Context, nativeui.Request) (nativeui.Result, error) {
            return nativeui.Result{Files: &nativeui.FileRequest{
                ID: "import", Commit: true,
                Pick: &files.Pick{Title: "Import note", Extensions: []string{".txt", ".md"}, MaxBytes: files.MaxBytes},
            }}, nil
        },
    },
    Files: map[string]nativeui.FileRespond{
        "import": importDocument,
    },
}
```

`importDocument` receives `nativeui.FileResult` containing a validated
`*files.Document` (`Name`, `MediaType`, `Data`). It still validates actual content
and authorizes its business mutation; filename filters and MIME labels do not
prove content safety. Cancelled/denied/unsupported/failed tasks never invoke the
continuation. `Commit` serializes the mutating continuation, not the time the OS
picker is open. Unexpected commit errors are unknown outcomes, never automatic
retries.

Export returns `FileRequest{ID: "export", Export: &document}`. No continuation is
required: export is a renderer side effect, not a repository write. Exporting a
note uses the latest submitted buffer without saving or clearing its draft.

`device/files.Store` supplies `Put`, `List`, `Read`, and `Delete` for small
attachments. Stored `File` metadata contains an opaque random handle, filename,
media type, and byte count. Reads and deletes require the original application
collection. Notes verifies note visibility through its owner-scoped service
before each attachment operation, and groups attachments by saved note ID.
Attachment storage is separate from the Notes repository.

## Stream a file

UIKit, AppKit, Win32, Windows GPU, Linux GTK 4 and native Android support
`stream` under `files/v1`. Linux GPU also offers it after a successful
[portal probe](#import-multiple-files). AppKit, Win32, Windows GPU and Linux
GTK 4 advertise the `drop` operation alongside `stream` for single-file pane
drops (`Screen.FileDropAction`). Check
`nativeui.RendererContract(ctx)` and
`contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileStreamOperation)`
(or `nativeui.FileDropOperation`) for `nativeui.SupportAvailable` before offering
a stream or drop action.

Return a `StreamPick` from an action and register its ID in `Route.Files`.
The application sets a positive `MaxBytes` for the private snapshot on disk.
An import that exceeds the limit fails before the continuation runs.

```go
return nativeui.Result{Files: &nativeui.FileRequest{
    ID: "import",
    StreamPick: &files.StreamPick{Title: "Choose a file", MaxBytes: 64 << 20},
}}, nil
```

The successful continuation receives `FileResult.Handle`. Use `Info()` for
the filename, media type and observed byte count. `Open()` starts a fresh
reader each time. Close each reader after use. The continuation owns the
handle when the file result settles successfully, and must call `Close()` when
the app no longer needs the snapshot. `Close()` revokes open readers too.
Closing a handle twice is safe. The runtime closes the handle itself when the
continuation fails, when the `Result` it returns is rejected, or when a
protected screen locks before the result settles. Do not keep the handle for
later use in those cases.

Return a `StreamExport` with a filename, media type and a Go source factory.
This example exports an imported handle which the app still owns.

```go
info := handle.Info()
return nativeui.Result{Files: &nativeui.FileRequest{
    ID: "export",
    StreamExport: &files.StreamExport{
        Name: info.Name, MediaType: info.MediaType,
        Open: func(context.Context) (io.ReadCloser, error) { return handle.Open() },
    },
}}, nil
```

The renderer opens the source on a worker after the user chooses a destination.
The factory must honor cancellation. The renderer closes the source, and its
`Close` must safely interrupt a pending read. The file effect still shares
the foreground slot with other pickers and presentations. The adapters move
bytes in buffers of at most 32 KiB. Only operation metadata and a task ID pass
through the command JSON. The app never receives a selected path or provider URI.

To share imported `*files.Handle` snapshots larger than 1 MiB without loading
them into JSON or RAM, check
`contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareStreamFiles)`
and pass `sharing.StreamFileFromHandle(handle)` entries in
`sharing.Request.StreamFiles` (up to `sharing.MaxFiles` files and
`files.MaxStreamBytes`, 64 MiB combined). Native Android, Win32, and Windows GPU
support streamed outgoing file shares; see
[Streamed file sharing on Windows and Android](design/device-services.md#streamed-file-sharing-on-windows).

UIKit uses a Files folder picker for streamed exports. Dismissing it leaves
the source unopened. After selection, UIKit stages the copy in the chosen
folder and publishes it under `Name` after a clean copy and close. An existing
file with the same name is preserved and the export fails.

AppKit, Windows and Linux GTK 4 write to a temporary file beside the
destination and replace it after a clean copy and close. In AppKit, Win32
and Linux GTK 4, the active window or sheet owns both the chooser and the
copy dialog. Use Cancel or Escape in the copy dialog to stop the transfer.
AppKit and Linux GTK 4 cancel if the owner closes or the owning sheet ends
before the export starts its final rename, and refuse symlinks and
non-regular files on Open. Open rechecks the selected file's extension and
byte limit before streaming it. The Linux renderer requires GTK 4.12 or
later. It uses the portal-capable `GtkFileDialog` via `purego` and falls back
to `GtkFileChooserNative` when the `GtkFileDialog` symbols are missing.
Both choosers filter extensions in the dialog.

On AppKit, a pane or app sheet whose screen sets `Screen.FileDropAction`
accepts a single local file drop when the renderer and runtime have negotiated
both `stream` and `drop` under `files/v1`. Drop admission requires the
front pane and its current editor revision. It is blocked while busy or
while an alert sheet or standalone application-modal window covers the pane.
Drag hover checks only the pasteboard payload and pane eligibility. After
a drop, the worker resolves Finder file references and checks for a regular
file, rejecting directories, symlinks, Finder aliases, special files,
disallowed extensions, and oversized files. The worker checks the opened
file descriptor again before streaming. The owning window or sheet holds
the cancellable copy sheet, and the live editor draft is preserved on
success, cancellation, or rejection. Stopping the renderer disables drops,
cancels an active copy, and releases outstanding stream tickets before
backend shutdown.

Android reads from the selected Storage Access
Framework provider, including streams that cannot seek. Android creates a
new document for each export and asks the provider to delete it if the copy
is interrupted. A provider can refuse deletion or defer its own writes after
the stream closes. An imported handle owns a private copy for the current
process. The adapter retains no permission grant for the original document.
Android cancels a running import or export when the activity pauses, for
example when the screen turns off or the person switches apps. The Android
picker shows every file type. A file with an extension outside `Extensions`,
a provider name longer than 200 bytes or an unparseable provider media type
then fails the import instead of being filtered or renamed. Windows filters
extensions in the dialog.

## Persistent document bookmarks

Native Android, iOS UIKit, macOS AppKit, Win32, and Windows GPU advertise the
`bookmarks` operation alongside `stream` under `files/v1` when streamed file
transfers and the platform's document picker are available. Check
`nativeui.RendererContract(ctx)` and
`contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileBookmarkOperation)`
for `nativeui.SupportAvailable` before offering bookmark actions. Protocol
negotiation requires `stream` whenever `bookmarks` is advertised.

Each bookmark operation requires an explicit non-committing screen action that
preserves the editor, and a registered continuation in `Route.Files`. Returning
a bookmark request from a continuation is refused.

- **`files.PickBookmark`**: opens the system document picker, checks extension
  and `MaxBytes` bounds, stores an opaque identifier (`bm-<32 hex>`, up to
  `files.MaxBookmarks` = 32 entries) in app-private storage, and returns
  `FileResult.Bookmark` (`ID`, canonical leaf `Name`, `MediaType`, `Size`,
  `Status`) and `FileResult.GrantStatus` (`active`). On Android, the host
  requests a read-only persistable SAF grant and settles as `denied` or
  `unsupported` without storing a broken entry if the OS refuses it. On iOS
  UIKit, the host opens the selected regular file from
  `UIDocumentPickerViewController(..., asCopy: false)` while holding
  security-scoped access (`startAccessingSecurityScopedResource()` /
  `stopAccessingSecurityScopedResource()` via `defer`), validates the file via
  component-wise `openat(..., O_SEARCH | O_DIRECTORY | O_NOFOLLOW)` traversal
  and final `openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK)` plus `fstat`
  (`S_IFREG`), creates iOS bookmark data
  (`URL.bookmarkData(options: .minimalBookmark, ...)`), and persists the
  opaque record, canonical POSIX path (`F_GETPATH`), and `(st_dev, st_ino)`
  identity in an app-private `0700` directory via atomic `0600` temp file +
  `fsync` + `renameat` excluded from backups. On macOS AppKit, the host opens
  the selected regular file with component-wise
  `openat(..., O_SEARCH | O_DIRECTORY | O_NOFOLLOW)` traversal and final
  `openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK)` plus `fstat` (`S_IFREG`),
  rejecting symlinks, ancestor symlinks, directories, FIFOs, sockets, device
  nodes, Finder aliases, and packages, and stores macOS bookmark data
  (`URL.bookmarkData`, pairing security-scoped access when applicable),
  canonical POSIX path (`F_GETPATH`), and `(st_dev, st_ino)` file identity in
  an app-private `0700` directory via atomic `0600` temp file + `fsync` +
  `renameat` excluded from backups. On Windows, the host opens the selected
  regular file without following reparse points (`FILE_FLAG_OPEN_REPARSE_POINT`),
  rejects symlinks, junctions, directories, NTFS alternate data streams, and
  non-disk handles, and records its canonical volume path and file identity
  (`VolumeSerialNumber`, `FileIndexHigh`, `FileIndexLow`) via atomic hardened
  replacement (`internal/privatefile`). The host publishes the bookmark only
  while the originating window or screen still owns the picker, rolling back
  guaranteed-once if the owner (primary window, secondary window, or sheet)
  closes, cancels, or fails validation before settlement. Updates that exceed
  the 256 KiB store limit or the 32-entry cap fail closed and preserve saved
  bookmarks.
- **`files.ReopenBookmark`**: verifies the opaque identifier and backing grant
  or file identity, then streams a fresh bounded snapshot through the stream
  bridge into `FileResult.Handle` behind a cancellable progress dialog or sheet.
  Reopening works after an app restart as long as access remains intact,
  including when the backing file was updated in place. On iOS UIKit, the host
  resolves the stored bookmark (`URL(resolvingBookmarkData:options:[], ...)`)
  inside paired security-scoped access, coordinates the read with
  `NSFileCoordinator`, reopens via component-wise `O_SEARCH | O_NOFOLLOW`,
  verifies canonical path (`F_GETPATH`) and `(st_dev, st_ino)`, refreshes stale
  bookmark data atomically when `isStale` is true, and streams directly from
  the validated file descriptor in bounded chunks into `iosfilebind` without
  reopening by path. On macOS AppKit, the
  host resolves the stored bookmark with `.withoutUI` and `.withoutMounting`
  (pairing security-scoped access when applicable), reopens via component-wise
  `O_NOFOLLOW`, verifies canonical path (`F_GETPATH`) and `(st_dev, st_ino)`
  match the stored record, and streams directly from the validated file
  descriptor in 32 KiB chunks into `macfilebind` without reopening by path. On
  Windows, the host reopens without following reparse points, checks regular
  disk file type, canonical path, and file identity before opening a snapshot,
  and excludes concurrent writers and renames (`FILE_SHARE_READ`) while
  streaming. If access was revoked (or denied by file permissions/ACLs on
  iOS/macOS/Windows), the host removes the stale entry and invokes the continuation
  with `Status: EffectDenied`, `GrantStatus: files.BookmarkRevoked`, and a
  `nil` handle. If the backing document was deleted, replaced with a different
  file or non-regular entry, or the bookmark is missing, it settles with
  `Status: EffectFailed`, `GrantStatus: files.BookmarkExpired`, and a `nil`
  handle. Oversized files or extension mismatches fail closed without removing
  a valid bookmark. Neither case opens a partial snapshot, and an unsuccessful
  reopen cannot commit editor state.
- **`files.ListBookmarks`**: returns stored opaque bookmarks in
  `FileResult.Bookmarks` with live `Status` (`active`, `revoked`, or `expired`)
  verified without reading file bytes. Corrupt or tampered UIKit, AppKit, and
  Windows store files fail closed without overwriting disk state.
- **`files.ForgetBookmark`**: removes the stored entry atomically and reports
  `GrantStatus: files.BookmarkRevoked`. On Android, when a forget or reopen
  removes the last bookmark for a URI, the host releases its OS read grant.

Raw `content://` URIs and filesystem paths never cross into Go replies, traces,
or errors. Other renderers (including macOS/Linux GPU, GTK, WebView, and TUI)
do not advertise `bookmarks` and refuse bookmark requests as unsupported.

## Import multiple files

Native Android, [UIKit](#import-multiple-files-on-uikit), the generated AppKit
host, Win32, Windows GPU, and Linux GTK 4 advertise `multi-import` alongside
`stream` under `files/v1`. Linux GPU offers both operations and bounded Open
and Save when its prompt-free startup probe finds XDG Desktop Portal
`FileChooser` version 1 or later on the session bus. Only local file URIs are
accepted. Linux GTK 4 uses `GtkFileDialog.open_multiple` (with
`GtkFileChooserNative` fallback when `GtkFileDialog` symbols are missing).
See [Linux GPU file handling](design/status.md#linux-gpu-window).

A custom AppKit stream host enables
`multi-import` by passing a `finishMultiImport` callback to
`GofastrMacFileStreams.init`. Check the renderer contract for
`FileMultiImportOperation` (`multi-import`) under `files/v1` before offering
the action. Return a `MultiPick` and register its ID in `Route.Files`.

```go
return nativeui.Result{Files: &nativeui.FileRequest{
    ID: "import-files",
    MultiPick: &files.MultiPick{
        Title: "Choose files", Extensions: []string{".txt", ".md"},
        MaxFiles: 8, MaxBytes: 16 << 20, MaxTotalBytes: 64 << 20,
    },
}}, nil
```

`MaxFiles` must be 1 through `files.MaxPickedFiles` (32). Both byte limits
must be positive. The active AppKit or Win32 window or sheet owns the Open
panel or dialog and its cancellable copy sheet or dialog. Windows GPU opens
the system picker from its window and shows the cancellable copy dialog in
that window. The host keeps selected paths and rejects the whole selection if
any file cannot be copied or the selection exceeds a limit. Cancelling the
picker or copy UI discards all snapshots and keeps the editor's draft and
focus.

The continuation receives `FileResult.Handles` in the order returned by
the platform picker. Each handle is a private snapshot for the current
process. The application owns every handle after successful settlement and
must close each one. The runtime revokes the whole set if the continuation
or its result fails, or if the owner disappears before settlement.

On native Android, multi-file import uses `Intent.ACTION_OPEN_DOCUMENT` with
`CATEGORY_OPENABLE` and `EXTRA_ALLOW_MULTIPLE`, deriving advisory
`EXTRA_MIME_TYPES` from `Extensions` when every requested extension maps to a
known MIME type. The adapter preserves `ClipData` selection order (falling back
to a single `Intent.getData()` URI), revalidates leaf display names, extension
suffixes, count, per-file byte limits, and combined byte budgets before and
during sequential chunked streaming, and rejects invalid or unreadable
selections whole without calling `FinishMultiImport`. A cancellable progress
dialog (`"Importing files…"`) opens after the activity resumes with the
originating screen still current. If the descriptor has no declared length,
the importer checks the bytes read against the provider's file size when
available. User cancellation, activity pause during copy, owner loss, or
activity teardown cancels and releases the transfer immediately.

### Import multiple files on UIKit

Native iOS UIKit advertises `multi-import` alongside `stream` under `files/v1`
when the generated host binds `render/ios/iosfilebind`, and selectively
downgrades back to `stream` if an older Go runtime rejects `multi-import`.
`MultiPick` opens `UIDocumentPickerViewController` with
`allowsMultipleSelection = true` and `UTType` allowlists derived from
`Extensions`. The adapter preserves picker selection order, pairs
`startAccessingSecurityScopedResource()` and
`stopAccessingSecurityScopedResource()` for every selected URL, revalidates
leaf names, lowercase extensions, regular-file status (`O_NOFOLLOW`,
`S_IFREG`), file count (`1..MaxFiles`), per-file `MaxBytes`, and combined
`MaxTotalBytes` before and during chunked streaming, and rejects invalid,
oversized, symlink, non-regular, or unreadable batches whole by releasing
the transfer and cleaning up all scratch files without calling
`FinishMultiImport`. Backgrounding stops in-progress transfers. A completed
batch awaiting admission can settle successfully if the ticket remains live,
or as cancelled if revocation wins. Selected paths stay in UIKit.
See [UIKit typed files adapter](../render/ios/docs/files.md).

<a id="import-a-folder-on-windows"></a>
<a id="import-a-folder-on-windows-or-android"></a>

## Import a folder

macOS AppKit, Win32, Windows GPU, Linux GTK 4, native Android, and native iOS
UIKit support `FileFolderImportOperation` (`folder-import`) alongside `stream`
under `files/v1`. AppKit advertises it when `GofastrMacFileStreams` supplies
`finishMultiImport` and selectively drops it during `hello` when an older Go
runtime rejects the operation. Linux GTK 4 advertises it when
`GtkFileDialog.select_folder` or `GtkFileChooserNative` resolves, and uses the
same bounded `openat`/`O_NOFOLLOW` folder scanner as Linux GPU. Linux GPU
advertises it when the XDG Desktop Portal reports [FileChooser version 3 or later](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.FileChooser.html).
Versions 1 and 2 still support Open, Save, streams and multi-file import.
Check `nativeui.RendererContract(ctx)` and
`contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileFolderImportOperation)`
for `nativeui.SupportAvailable` before offering a folder import action.

Return a `FolderPick` from an explicit, non-committing screen action and
register its ID in `Route.Files`:

```go
return nativeui.Result{Files: &nativeui.FileRequest{
    ID: "import-folder",
    FolderPick: &files.FolderPick{
        Title: "Choose folder", Extensions: []string{".txt", ".md"},
        MaxFiles: 16, MaxBytes: 16 << 20, MaxTotalBytes: 64 << 20,
        Recursive: true,
    },
}}, nil
```

`Title` must be non-empty plain UTF-8 up to 200 bytes. `MaxFiles` must be 1
through `files.MaxFolderFiles` (32), `MaxBytes` must be 1 through
`files.MaxFolderFileBytes` (64 MiB), and `MaxTotalBytes` must be at least
`MaxBytes` and at most `files.MaxFolderTotalBytes` (256 MiB). Optional
`Extensions` must be lowercase `.ext` suffixes. When `Recursive` is false, only
direct regular files in the selected folder are imported; when `Recursive` is
true, subdirectories up to `files.MaxFolderDepth` (4) levels deep are walked
and imported handle names are sanitized relative POSIX paths (`sub/notes.txt`).
The scan limit is 8,192 entries, including directories and filtered files.
Dot-prefixed names follow the same extension rules as other names.

Native Android advertises the operation when the system can open
`ACTION_OPEN_DOCUMENT_TREE`. After the activity resumes, a worker queries
the selected tree through `DocumentsContract`. Only the relative display
names, media types and streamed bytes cross the file bridge. The app gets
private snapshots without a persistent tree grant. SAF exposes documents
and directories, so the importer cannot inspect underlying filesystem links.
It rejects repeated document IDs, duplicate sibling names, unsafe paths,
virtual or partial documents, incomplete listings and empty selections.
Unknown sizes are allowed. The importer counts bytes during copying and
rejects size mismatches. Cancelling the picker or progress dialog, pausing
during the scan or copy, losing the screen, or encountering a provider
error discards the whole batch.

Linux GPU requests one directory with `OpenFile` and `directory=true`.
It accepts a local `file://` URI with an empty authority or ASCII
`localhost` in any letter case. It opens each component relative to its
parent directory descriptor without following links. The host filters files
by extension during the scan using Unicode case folding. A recursive Linux
import fails if it encounters a directory beyond level 4. Windows skips
deeper directories. Both hosts scan at most 8,192 entries, including files
excluded by the extension filter.

macOS AppKit presents `NSOpenPanel` attached to the active window or sheet with
`canChooseDirectories = true`, `canChooseFiles = false`,
`allowsMultipleSelection = false`, `resolvesAliases = false`, and
`treatsFilePackagesAsDirectories = false`. After selection, a background worker
pairs security-scoped access (`startAccessingSecurityScopedResource()` /
`stopAccessingSecurityScopedResource()`), resolves the chosen root directory
component-by-component with `openat(..., O_SEARCH | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)`
(working through execute-only `0111` ancestor directories while refusing symlink
ancestors, symlink roots, and macOS packages selected as root), descends into
subdirectories up to `files.MaxFolderDepth` (4) via
`openat(..., O_RDONLY | O_DIRECTORY | O_NOFOLLOW | O_CLOEXEC)` and `fdopendir`
(skipping macOS package bundles such as `.app`/`.rtfd`/`.pages` and deeper
subdirectories beyond level 4), sorts entries deterministically in UTF-8 order,
and streams matched regular files directly from
`openat(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC)` descriptors in
32 KiB chunks into `macfilebind` behind a cancellable progress sheet. Symlinks,
Finder aliases, FIFOs, sockets, device nodes, directory cycles, empty match sets,
limit overflows (`MaxFiles`, `MaxBytes`, `MaxTotalBytes`, or the 8,192-entry scan
cap), unreadable entries (`denied`), mid-copy size/identity changes, and
cancellations abort the entire batch and discard all staged scratch files without
calling `FinishMultiImport`. Raw OS paths never cross the wire.

Windows opens the native folder chooser via `IFileOpenDialog`
(`FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST | FOS_NOCHANGEDIR`)
parented to the owning window or modal sheet.

macOS AppKit, Linux GPU and Windows scan and copy matching files off the UI
thread behind a cancellable progress dialog or sheet. OS folder paths stay in the
host. Symlinks,
Windows reparse points, directory cycles, non-regular files, empty selections,
over-count batches, oversized files, combined-byte overflow, changed file
identity or size, and cancellations fail the whole batch and release earlier
snapshots. Windows requires a read handle that excludes writes and renames
while each file is copied. If a writer already holds the file, the batch fails.

Native iOS UIKit advertises `folder-import` alongside `stream`, `multi-import`,
and `bookmarks` when `GofastrIOSFileStreams` (`iosfilebind`) is wired (with
selective legacy `hello` downgrade stripping only `folder-import` against older
Go runtimes; iOS WKWebView never advertises it). UIKit presents
`UIDocumentPickerViewController(forOpeningContentTypes: [.folder])` with
`allowsMultipleSelection = false`, pairs `startAccessingSecurityScopedResource()` /
`stopAccessingSecurityScopedResource()`, and runs a hardened two-phase
descriptor-pinned scan and copy off the main thread (`O_SEARCH | O_DIRECTORY |
O_NOFOLLOW | O_CLOEXEC` ancestor resolution, `openat` + `fdopendir` descent up
to depth 4 skipping deeper directories and package bundles, `NSFileCoordinator`
per-file read coordination, `O_RDONLY | O_NOFOLLOW | O_NONBLOCK | O_CLOEXEC`
descriptor streaming, `com.apple.FinderInfo` alias checks, and pre-copy/post-EOF
`fstat` modification detection). Any symlink, Finder alias, FIFO/device,
package root, limit overflow, mid-copy modification, permission error, user
cancel, swipe-dismiss, backgrounding, owner departure, or privacy lock discards
all staged scratch files whole without calling `FinishMultiImport`. See
[UIKit typed files adapter](../render/ios/docs/files.md#bounded-folder-import-filesv1-folder-import).

On completion, the Go continuation receives `FileResult.Handles` sorted
deterministically by relative POSIX name, reusing the multi-import ownership
and revocation model. Cancelling, failing, or closing the owning window or
sheet revokes pending snapshots and preserves unsaved form drafts and focus.

An edit that supersedes the screen revision before the folder copy settles
cancels the import and preserves the newer draft.

Persistent document bookmarks are implemented on native Android, macOS AppKit,
Win32, and Windows GPU.
[Resumable transfers](resumable-transfers.md) run in the app process on
native Android and UIKit. After a restart, query `status` and explicitly
`resume` paused work. No system background job continues the transfer.

## File cards in a screen

`Screen.Attachments` displays metadata and a registered local detail destination:

```go
nativeui.Attachment{
    ID: file.Handle, Name: file.Name, MediaType: file.MediaType,
    Size: file.Size, Destination: detailRoute,
}
```

These accessible, full-row controls supplement a form or text screen; they are
not another list-screen model. Each screen accepts at most 64 cards, with unique
nonempty IDs of at most 128 bytes, validated leaf filenames/MIME types, and sizes
between zero and 1 MiB. They contain no file bytes or device paths. Destinations
must resolve to a registered route, whose handler still authorizes access.
Photos with valid previews use `Screen.Images`; other attachments use file
cards. Storage alone does not add either representation to a screen.

### PDF previews on Windows

Win32 and Windows GPU support `pdf-preview/v1`. Win32 advertises the capability
when the local Windows PDF APIs are available. When `nativeui.RendererContract(ctx)`
reports it as available, a detail route can attach an authorized
`files.Document` to `nativeui.FilePreview.PDF`. Supply
`application/pdf`, 1 MiB or less of content, and the same filename, MIME type,
and byte count as `FilePreview.File`. The source is the document's bytes. The
renderer opens no device path or remote URL.

In Notes, add a PDF to a saved note, open its attachment card, then choose
**Preview PDF**. **Previous page** and **Next page** show one page at a time.
The Windows decoder uses in-memory streams. It admits page dimensions up to
16,384 DIPs per edge, requests up to 768 DIPs per edge, and checks that the
result fits within 2,048 pixels per edge and 17 MiB of PNG data before decoding.
Each page request has a 10-second deadline. The window cancels the request
and discards pending results when the preview closes or changes. Escape
returns to the attachment card and retains the note's draft.

If PDF preview is unavailable, the detail view shows file metadata and the
existing fallback. If a page fails to render, the detail view shows a
message and retains the file actions.
The decoder uses [Windows.Data.Pdf](https://learn.microsoft.com/en-us/uwp/api/windows.data.pdf.pdfdocument.loadfromstreamasync).

### PDF previews on macOS

AppKit advertises `pdf-preview/v1` and consumes the same `FilePreview.PDF`
snapshot (`application/pdf`, 1 MiB or less, matching `FilePreview.File`
filename, MIME type, and byte length, with a `%PDF-` signature). No device
path or remote URL is opened.

Inside the owned preview sheet (or detail pane), AppKit renders no PDF on
display alone; choose **Preview PDF** to start rendering page 1. At most one
PDF preview is active per renderer/window: activating **Preview PDF** on
another viewer cancels any in-flight render and clears the prior viewer's
decoded bytes and page bitmap first. AppKit parses the in-memory document
with `PDFKit` and rasterizes one page at a time off the main thread into a
static `NSImage` bitmap so untrusted PDFs never run JavaScript or expose
interactive annotations or external links. Shared bounds (verified against
`device/files.MaxBytes` and `render/internal/winhost`) admit up to 1 MiB,
source page boxes up to 16,384 points per edge, a logical display target up
to 768 points per edge, rendered bitmaps capped at 2,048 pixels per edge,
and a 10-second per-page deadline. AppKit also enforces an AppKit-specific
page-count cap (`maxPageCount = 1000`), which is not a shared Windows bound.
`PDFKit` parsing and `drawPDFPage` can keep the worker busy past the
10-second deadline. The deadline cancels the request and discards its late
result. Each renderer's worker holds one running request and at most one
waiting request. A newer request replaces the waiting payload, and a
timeout or dismissal drops its waiting payload immediately. **Previous page**
and **Next page** controls (disabled at page boundaries), a `Page N of M` label, and
Left/Right Arrow or Page Up/Page Down keys (only when keyboard focus is
inside the PDF viewer) navigate pages. Encrypted, password-locked, empty,
zero-page, corrupt, or out-of-bounds PDFs show a clear unavailable message
while retaining file metadata and actions. Closing the preview sheet or
owning window cancels in-flight rendering, releases retained bytes and
bitmaps, and restores the source screen's draft, selection, and focus.

### Print a PDF on Windows

Win32 and Windows GPU advertise `print/v1` with the `pdf` operation when the
Windows print dialog and PDF APIs are available. The capability check opens no
dialog. The user selects a printer in Windows when they print.

Check `contract.OperationSupport(nativeui.CapabilityPrint, nativeui.PrintPDFOperation)`
for `nativeui.SupportAvailable` before offering **Print PDF**. In the action,
authorize and read the app-owned attachment using its store handle. Return a
bounded PDF snapshot through the service API.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "print", Print: &nativeui.PrintRequest{PDF: document},
}}, nil
```

Register `Route.Services["print"]` to receive the outcome. Return an announcement
to display it on the current screen. The action and continuation preserve the
draft. The foreground service ID prevents duplicate dispatch in the window.

The request accepts up to 1 MiB with `application/pdf` and a PDF header. The
renderer parses the snapshot in memory before opening `PrintDlgExW` for the
window or sheet. It accepts up to 64 pages and uses the PDF raster limits
above for each page. Windows accepts all pages or one page range. The adapter
renders selected pages one at a time and sends them to the print destination
the user selected. It opens no source path, starts no external PDF viewer, and
uploads no document.

Cancel closes without submitting a job, including when the user clicked Apply
before closing. An unavailable provider reports unsupported. The adapter
reports completion after `EndDoc` succeeds.
That confirms job submission to Windows. Final printer delivery is unverified.
[Print dialog outcomes](https://learn.microsoft.com/en-us/windows/win32/api/commdlg/ns-commdlg-printdlgexw) · [EndDoc](https://learn.microsoft.com/en-us/windows/win32/api/wingdi/nf-wingdi-enddoc)

In Notes, open a PDF attachment and choose **More → Print PDF**. On a Win32
attachment sheet, use the **Print PDF** button. The attachment, control focus
and note draft stay in place when the print result is shown.

### PDF previews and printing on UIKit

UIKit advertises `pdf-preview/v1` as available and advertises `print/v1` with
the `pdf` operation (`nativeui.PrintPDFOperation`) when
`UIPrintInteractionController.isPrintingAvailable` is true (or `unavailable`
otherwise). During `hello`, UIKit strips `pdf-preview/v1`, `print/v1`,
`lifecycle/v1`, or `operations` if connected to an older Go runtime that does
not recognize them. Local link preflight reads capability support from the
returned contract and allows a fallback only when the route opts in. If a
legacy reply omits the contract, preflight uses the successful request.
Cold links wait for negotiation. Both the original requirements and those of
the freshly rendered route must pass preflight before the link opens.

Direct `Screen.FilePreview` attachments and `gofastr.media/v1` attachments
such as those in Notes show a **Preview PDF** button. Opening the preview
uses the window's one viewer and serial worker. UIKit validates
`application/pdf`, a plain leaf filename, matching metadata and byte count,
the 1 MiB ceiling, and the `%PDF-` signature before opening the in-memory
document through CoreGraphics. Each page has a 10-second deadline and renders
onto an opaque white background capped at 2,048 pixels per edge. Encrypted,
corrupt, empty, over-1,000-page, and over-16,384-point-page PDFs show an
accessible unavailable notice. **Previous page** and **Next page** update
the `Page N of M` status.

Closing, switching, or suspending the preview clears its bitmap and cancels
delivery of pending results. A draw already running releases the worker when
it returns. A retained screen refreshes its media on the current instance
before resuming. An explicit unknown-command reply from an older runtime
uses the legacy route render. A direct preview keeps its page for the same
document, starts at page one for changed bytes, and closes if the attachment
disappears.

For `PrintRequest` (`print/v1`, operation `pdf`), UIKit accepts an explicit
non-committing foreground screen action while the owning view controller is
visible and active. Before presenting `UIPrintInteractionController`, it
validates the 1 MiB PDF snapshot in memory via `CoreGraphics` (refusing
encrypted, corrupt, zero-page, >1,000-page, and >16,384-point inputs without
opening a print sheet), sanitizes the job name to at most 128 UTF-8 bytes
without control characters, and enforces a single active print task and single
settlement. Outcomes map to `completed` (handoff to the iOS print system, not
physical paper delivery), `cancelled`, `unsupported`, or `failed`. Departing
the owning screen, closing its sheet, or backgrounding the app cancels and
dismisses the print sheet cleanly. Interactive iOS Simulator UI runs, physical
iOS device AirPrint / print-sheet runs, and VoiceOver checks are **NOT RUN**.

### PDF previews on Android

Native Android advertises `pdf-preview/v1` as available. When a detail screen
supplies an authorized `FilePreview.PDF` matching `FilePreview.File`, the
renderer shows a **Preview PDF** button and decodes nothing until the user taps
it. At most one PDF preview remains active in the activity at a time; opening a
second preview closes the first.

The Android viewer validates the leaf filename, `application/pdf` media type,
matching byte count up to 1 MiB, `%PDF-` header, and absence of `/Encrypt`
before staging a private cache file for `android.graphics.pdf.PdfRenderer`. It
admits 1 to 1,000 pages with source dimensions up to 16,384 points per edge,
caps rendered `ARGB_8888` bitmaps at 2,048 pixels per edge on a white
background, and gives each page a 10-second UI deadline. **Previous page**,
**Next page**, and **Close preview** navigate one page at a time with TalkBack
descriptions. Closing, navigating, detaching, pausing/stopping, or locking a
protected screen closes the viewer. If the renderer is busy, it releases the
descriptor and cache file after the native call returns. New previews use
the same worker. See [Android PDF previews and printing](android.md#pdf-previews-and-printing).

### Print a PDF on Android

Native Android advertises `print/v1` with the `pdf` operation when Android's
`PrintManager` is available. The capability check opens no dialog.

Printing uses the same Go `ServiceRequest{ID: "print", Print: &PrintRequest{PDF: document}}`
contract as Windows and requires an explicit, non-committing foreground screen
action. Before presenting the system print sheet, `PdfPrint` validates the
1 MiB byte cap, `application/pdf` media type, `%PDF-` header, absence of
`/Encrypt`, and 1–64 page count (matching the shared Go print page limit) via
`PdfRenderer` with a 10-second staging timeout. The `PrintDocumentAdapter`
streams from a private cache file on a worker, closes the destination before
each result, and retains the source for retries while the sheet is open.
Completion confirms submission to Android's print service. Physical printer
delivery is unverified. See
[Android PDF previews and printing](android.md#pdf-previews-and-printing).

### Scan documents on Android

Native Android builds with `--android-document-scan` and camera access enabled
advertise `FileDocumentScanOperation` (`scan-document`) alongside `stream`
under `files/v1` when an installed camera app can handle image capture. Check
`contract.OperationSupport(nativeui.CapabilityFiles, nativeui.FileDocumentScanOperation)`
for `nativeui.SupportAvailable` before offering a scan action.

Return a `DocumentScan` request from an explicit action that preserves the
screen and editor, and register its ID in `Route.Files`:

```go
return nativeui.Result{Files: &nativeui.FileRequest{
    ID: "scan",
    DocumentScan: &files.DocumentScan{MaxPages: 4, MaxBytes: files.MaxScanBytes},
}}, nil
```

`MaxPages` must be 1 through `files.MaxScanPages` (8) and `MaxBytes` must be 1
through `files.MaxScanBytes` (16 MiB). The renderer captures pages through the
system camera app into private temporary storage, normalizes EXIF orientation
without keeping source metadata, builds a multi-page PDF, and streams it back
through the private file bridge as `scan.pdf` (`application/pdf`). Go verifies
the metadata, byte limit, and `%PDF-` signature before delivering
`FileResult.Handle` to the continuation. The continuation owns the handle on
success and must call `Close()`. Cancellation, denial, unsupported providers,
owner loss, and protected-screen locks discard temporary files and revoke the
transfer without running the continuation. See
[Android document scanning](android.md#document-scanning). Other platforms'
document scanning, native PDF preview, and PDF OCR remain tracked in
[#93](https://github.com/DonaldMurillo/gofastr-native/issues/93).

### Print a PDF on macOS (AppKit)

AppKit advertises `print/v1` with the `pdf` operation. It uses the same
`nativeui.PrintRequest`, `Route.Services` continuation, non-committing explicit
action rule, and 1 MiB / `application/pdf` / `%PDF-` snapshot contract as
Windows.

Before constructing or presenting print UI, the AppKit adapter validates the
operation (`pdf`), exact `application/pdf` media type, canonical leaf filename
(up to 200 UTF-8 bytes without path separators, control characters, traversal,
or reserved names), strict base64 payload within 1 MiB, `%PDF-` signature, and
in-memory `PDFDocument(data:)`. It refuses encrypted or locked documents,
zero-page documents, documents with more than 64 pages, and pages wider or
taller than 16,384 points with `EffectFailed` without echoing raw PDF bytes.

For a valid document on the foreground owning window or app sheet, AppKit
builds an `NSPrintOperation` from `PDFDocument` with the filename as
`jobTitle`, fit pagination, and both print and progress panels enabled, and
presents it modally as a sheet attached to that owner. A non-foreground owner
settles as `EffectDenied`, concurrent print requests fail without disturbing
the active operation, and loss of the owning window or sheet dismisses the
print sheet and settles once as `EffectCancelled`. An unsuccessful callback
settles as `EffectCancelled` when AppKit reports a cancelled job disposition.
An unsuccessful callback with any other disposition settles as `EffectFailed`.
Completion confirms handoff to macOS printing. Physical printer delivery remains
unverified. Outcomes keep the mounted editor, live draft, text selection, and
pane focus in place.

### Local text recognition on Windows

The Win32 and Windows GPU renderers advertise `ocr/v1` with the `recognize`
operation when they can create an OCR engine for an installed Windows profile
language. The check activates the engine without loading an image or asking for
permission. Use `nativeui.RendererContract(ctx)` and
`contract.OperationSupport(nativeui.CapabilityOCR, ocr.Recognize)` to decide
whether to offer the action. Windows may require package identity for the
[Windows.Media.Ocr API](https://learn.microsoft.com/en-us/uwp/api/windows.media.ocr).

After the user chooses the action, return a service request and register its ID
in `Route.Services`. The application supplies bytes from one image it has
already authorized. PNG and JPEG are accepted up to 1 MiB and 2,048 pixels on
each edge. An image must also fit the Windows recognizer's limit.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID: "read-image",
    OCR: &ocr.Request{Operation: ocr.Recognize, Image: document},
}}, nil
```

The image stays in memory. Only the admitted operation and its opaque ID cross
the command JSON boundary. Windows receives decoded pixels and returns plain
text locally off the UI thread. The continuation receives
`ServiceResult.OCR.Text` on completion, up to 16 KiB of UTF-8. An empty string
means the engine found no text. The continuation also receives cancellation,
provider-unavailable and failure statuses. Cancel or Escape cancels the active
recognition (in the GPU progress dialog or the Win32 status-bar cancel control)
and returns focus to the previous control. Closing an owner revokes its request
and drops late results. The renderer preserves the open editor, selection and
draft.

In Gallery, open **Device → Text recognition** in Win32 or Windows GPU and
choose **Recognize text**. The sample image contains `SAMPLE TEXT`. Camera
document scanning, PDF OCR, and OCR on other renderers remain outside this
operation.

## Renderer and runtime boundary

- `files/v1` advertises compiled support, not a permission grant. UIKit supplies
  document pickers, AppKit supplies Open and Save As panels, and WebView
  advertises a browser fallback.
- Runtime issues an opaque `fileId` during read-only `complete` settlement.
  `file-result` requires the issuing connection, screen, request identity, and
  that exact pending ID. There is one foreground slot per connection, shared
  with alerts/dialogs/sheets. Close/expiry releases it.
- A committing import requires a resolved save outcome at ticket issuance
  and when the result arrives. A pending or unknown save returns
  `save_pending` or `save_unknown` and releases any staged files.
  Unsaved edits alone do not block an import.
- The desktop controller includes the `fileId` in `complete`. If the result
  never arrived, the runtime releases the matching unclaimed task and its
  snapshots. If the handler is still running, the controller keeps the
  request ID and file ID and checks again automatically. Select **Check
  result** or call `Controller.Complete()` to check sooner. Both paths
  retry `complete` without sending `file-result` again.
- Accepted results are deduplicated by request identity plus content fingerprint.
  Only `complete` may be retried to observe settlement. Changed input under an
  existing identity is rejected; an accepted continuation never executes twice
  within the retained session. This is not crash-proof exactly-once delivery.
- UIKit reads/copies selected files off the UI thread and releases temporary
  access. Only bounded bytes and metadata cross the Go boundary. No paths, URLs,
  or arbitrary filesystem permissions are handed to application screens.
- AppKit attaches each panel to the action's window or app sheet. It rechecks
  the pick's extension and byte limit, coordinates reads and atomic writes on a
  worker, and releases any security-scoped access after the transfer. It
  reports cancellation and provider errors with shared result statuses. The
  editor stays open after Save As and its draft remains available. Bounded
  outgoing file sharing (up to four documents totaling 1 MiB) uses `sharing/v1`
  `files`; see [AppKit file sharing](design/device-services.md#appkit-file-sharing).
- Browser selection/download needs an explicit user gesture after the Go
  response. The library supplies that dialog; a browser download means
  **download initiated**, not independently verified external persistence.

All screen definitions and adapter assets remain bundled. This file transfer is
local, through gomobile or the existing in-memory WebView transport; it does not
add remote executable presentation or upload attachments to a server.

## Notes workflows

- **Notes → Files → Import note:** choose a UTF-8 `.txt` or `.md` file. The first
  line becomes its title (an initial Markdown `# ` is removed); remaining text
  becomes the body. Empty, binary, oversized, or invalid notes do not save.
- **Note → Export:** export the current title/body as Markdown, including
  unsaved edits. On AppKit, Export is in the editor's More menu and opens Save As.
  Cancelling leaves the note and draft unchanged.
- **Saved note → More → Add file:** attach a file directly, then see its filename,
  type, and size below the note body. **More → Attachments** opens the full list.
  Opening a card shows its detail screen, export, and removal confirmation.
- Text attachments show literal UTF-8 up to 16 KiB at a valid character boundary.
  AppKit renders bounded PDFs in owned preview sheets with `PDFKit`; Win32 and
  Windows GPU open PDFs through **Preview PDF**. Export uses the original
  stored bytes for every file type.
- Opening Attachments or a file card preserves unsaved note text. Forward
  navigation requires a durably stored draft and no pending/unknown save;
  failure reports a visible error instead of silently refusing navigation.
  Returning refreshes file cards/photos without replacing editor controls.

## Deliberate prototype limits

- The original `Pick`, `Photo` and `Export` operations use bounded base64
  handoffs and keep the **1 MiB maximum** per transfer.
- Attachment storage: **16 MiB of content / 64 files per installation**. Metadata
  and base64 storage overhead are additional. Atomic file replacement, private
  directory/file modes, root-confined opens, collection checks, and random
  handles are implemented. This is sandbox storage, **not encryption at rest**.
- One shared `Store` per installation process; quotas are process-coordinated,
  not a multi-process transaction/lock service. Disk access is synchronous Go
  work, never work for the native UI thread.
- No cloud sync, arbitrary filesystem browsing from Go, background transfer, or
  cross-launch deduplication of import mutations. Persistent document bookmarks
  are implemented on native Android (via Storage Access Framework persistable
  read grants), macOS AppKit (via app-private identity-verified macOS bookmark
  stores), and Windows (Win32 and Windows GPU via app-private identity-verified
  stores), and are unavailable on other renderers.
- Extension/MIME labels are advisory. Notes performs UTF-8/content validation;
  future consumers must provide their own parsers and safety policy.
- Device-provider errors and real-device signing/permissions still need physical
  device testing. Consult renderer-specific notes under `render/*/docs/files.md`
  and the verification evidence in `docs/design/agent-notes.md`.

## Verification evidence

- `go test ./internal/simtest -run TestNotesFilesWebView -count=3` passes for both iOS and
  Android styling through the real in-memory bridge. The test imports a file,
  verifies actual downloaded unsaved Markdown bytes, exercises attachment
  add/export-cancel/remove, verifies visible cards and text previews, keeps dirty
  note text across navigation/direct attachment, and checks 200% text size.
- Earlier acceptance (November 4, 2026): a fresh gomobile bind/link/install/launch
  on the iPhone 17 Pro simulator (iOS 26.5) opens real UIKit document pickers.
  Cancellation returns to Notes;
  exporting an unsaved editor preserves its buffer/draft; importing that
  exported Markdown returns a saved editor with the same title/body.
- File-card acceptance (November 5, 2026): a native rebuild displays an existing
  private attachment and opens its detail/text preview through accessibility.
  This fixture was added through the public Go file-result boundary, not the OS
  picker. Fresh picker/export GUI acceptance is incomplete: Simulator coordinate
  control failed with `noWindowsAvailable`, and toolbar items were absent from
  the available accessibility tree. Do not count this as a provider-flow retest.
- `examples/notes/notesnative/collections_live_test.go` covers the public binding boundary,
  task identities, duplicate results, attachment persistence across restart,
  invalid input, and shared file/presentation ownership. Renderer tests also
  exercise Swift DTOs/bounded I/O and browser settlement/recovery.
- These checks do not establish physical-device/provider, VoiceOver/IME, or
  actual WKWebView/Android WebView chooser/download acceptance. Chromium's
  Android styling is not native Android validation. Physical-camera acceptance
  is tracked separately in
  [photo services](photos-services.md).
- Gallery on Windows GPU saved and re-imported 2,097,152 bytes through the
  system pickers. Its reported SHA-256 matched the saved file. Cancelling the
  Open dialog returned to Files with a cancelled outcome.
- Native Android Gallery built and signed for ARM64 and x86-64 with the SDK
  and generated binary bindings. Android emulator, physical-device multi-file
  picker, provider, and TalkBack acceptance were NOT RUN.
- Linux GTK 4 (`render/linux`) portable unit tests cover `files/v1` `stream`
  advertisement, legacy `hello` downgrade, streamed Open and Save round-trips
  without raw OS path leaks, extension filter construction, symlink/non-regular/oversize
  rejection, sheet-close and window-close cancellation with worker teardown,
  and late-result discard, and `GOOS=linux CGO_ENABLED=0` vet and test-binary
  compilation pass. Live Linux GTK 4 desktop runs (Wayland/X11 portal dialogs)
  and Orca screen-reader checks are **NOT RUN**.
