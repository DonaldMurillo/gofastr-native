# Typed device services and bounded live reads

The Go request and transport contract dates to November 5, 2026. Platform
behavior and device checks are documented in the
[implementation status](status.md). Existing files/photos and legacy
`share/v1` remain compatible.

## Public API

- `device/notifications.Request{Operation, Identifier, Title, Body, Route, Date,
  Time string}` exposes `Validate() error`; operations are `Schedule`, `Cancel`,
  `Status` (`schedule`, `cancel`, `status`). Identifiers are application-scoped,
  1–128 ASCII token bytes (`A-Z`, `a-z`, `0-9`, `.`, `_`, `:`, `-`). Scheduling
  requires a title (maximum 200 UTF-8 bytes), body at most 64 KiB, a registered
  local route, canonical `YYYY-MM-DD` and `HH:MM`. Go validates the calendar
  shape; only the host can reject past/nonexistent **device-local** times.
  Cancel/status accept only an identifier, never request permission, and do not
  schedule. A schedule action is the only permission-requesting operation.
- `device/sharing.Request{Title, Text string; Files []files.Document; StreamFiles []StreamFile}`
  exposes `Validate() error`: nonempty text, inline files, or streamed files,
  title at most 200 bytes, text at most 64 KiB, at most four documents, inline
  files each at most 1 MiB with **combined decoded bytes at most 1 MiB**, or up
  to four non-duplicate active streamed `*files.Handle` snapshots (cannot mix
  inline `Files` and `StreamFiles`) with **combined bytes at most 64 MiB**
  (`sharing.MaxStreamBytes` / `files.MaxStreamBytes`). `sharing.Clipboard` describes an explicit clipboard
  operation. An omitted operation or `sharing.ClipboardWrite` writes text.
  An empty text write clears the clipboard. `sharing.ClipboardRead` reads text
  and takes no input. Clipboard text must be valid UTF-8 without NUL bytes and
  at most 64 KiB. `sharing.ClipboardReadImage` and
  `sharing.ClipboardWriteImage` transfer bounded PNG images.
  `sharing.ClipboardReadFiles` and `sharing.ClipboardWriteFiles` transfer
  [bounded documents](#reading-and-copying-clipboard-files). Clipboard
  requests carry bytes directly and have no file path field.
- `device/audio.Request{Title string; MaxSeconds, MaxBytes int}` exposes
  `Validate() error` and `Accept(files.Document, durationMillis int) error`.
  Zero limits use `DefaultMaxSeconds` (60) / `DefaultMaxBytes` (1 MiB); positive
  limits cannot exceed those maxima. Title is required and at most 200 bytes.
  Successful recordings require nonempty content and positive reported duration
  within the admitted limits. Hosts enforce actual recording elapsed time and
  must stop on backgrounding/interruption; there is no background recording or
  speech-recognition service.
- `audio.Document{File files.Document; DurationMillis int}.Validate()` applies
  maximum recording bounds to private playback bytes. `nativeui.Attachment.Audio
  *audio.Document` optionally embeds playback. Its filename, media type and byte
  count must match attachment metadata. This is local play/pause/seek input,
  never a remote streaming URL. Players stop/release on departure/interruption.

Accepted audio MIME/container pairs are AAC ADTS (`audio/aac`), AAC M4A/MP4
(`audio/mp4`, `audio/x-m4a`), WebM/Opus (`audio/webm`), Ogg/Opus (`audio/ogg`,
`application/ogg`), and PCM/float WAV (`audio/wav`, `audio/wave`, `audio/x-wav`).
Content must match the container signatures; arbitrary filenames and MIME alone
are insufficient. ADTS frames, MP4 top-level boxes, Ogg page bounds and WAV
chunks are bounded/checked. WebM must identify EBML/WebM, an Opus track and a
segment. This is **not a full media decoder**, codec verifier, compressed-stream
duration calculator or malware scanner. Platform support may be narrower;
unsupported playback/recording must be disclosed, not transcoded silently.

## Service lifecycle and wire fields

`nativeui.ServiceRequest` has `ID string`, exactly one of `Notification
*notifications.Request`, `Share *sharing.Request`, `Clipboard
*sharing.Clipboard`, `Audio *audio.Request`, and `Commit bool`. Its exported
`Validate()` checks shape; application validation also requires an immutable
`Route.Services map[string]ServiceRespond` entry and registered reminder route.
`ServiceRespond` is `func(context.Context, Request, ServiceResult) (Result, error)`.

`ServiceResult` has `Status EffectStatus`, optional `Message`, `Permission`,
`Identifier` strings (each at most 512 UTF-8 bytes without control characters),
optional `File *files.Document`, and `DurationMillis int`. An identifier, when
present, must match the admitted reminder. Non-audio and unsuccessful results
must contain **neither file nor duration**. A completed clipboard read must
include `Clipboard *sharing.ClipboardResult` with the requested content.
A text result has a `text` field that can be empty. An image result has an
`image` field with `mediaType` and base64-encoded `data`. A file result has
a `files` array of documents with `name`, `mediaType` and base64-encoded
`data`. The result must contain exactly one of these formats. A write or
unsuccessful read has no clipboard content.

1. Explicit registered `action` returns `Result.Service`. The runtime validates
   and deep-copies the exact request. Do not execute its OS work yet.
2. `complete` with that action's request ID admits the service, reauthorizing the
   current source action and checking unchanged admission inputs. Its response
   includes `response.service` and opaque `serviceId`; `ServiceRequest.ID` names
   the continuation and is **not** the opaque identity.
3. The adapter records the opaque ID before performing the operation **once**.
   It sends a fresh request ID, `kind: "service-result"`, `serviceId`, observed
   `serviceResult`, current `values`, and current `revision`.
4. Go validates bytes/status/target against the admitted immutable request and
   reauthorizes the currently available source action before invoking the
   continuation once. Current editable fields reach it; row, selection, query
   and other noneditor targets cannot drift. All valid statuses, including
   `cancelled`, `denied`, `unsupported`, `failed`, reach Go for honest feedback.
   Application continuations must check `Status == EffectCompleted` before
   writing attachments. Unsuccessful results cannot clear/save editor state.
   On GTK window or sheet close, `serviceClosing` lets clipboard and URL
   continuations use the admitted fields if the current draft is invalid.
   The current draft stays available for the leave prompt.
5. `complete` with the service-result request ID settles effects and releases
   the foreground owner. Replayed old completion cannot reissue a settled
   service. Foreign/closed/resolved opaque IDs never run the continuation.

Capabilities are `notifications/v1`, `sharing/v1`, `clipboard/v1`, `audio/v1`,
`live/v1`; `share/v1` remains the older string-sharing effect. A capability is a
renderer fact, not a permission grant. Service requests can be admitted even
when support is unavailable: the adapter returns `unsupported` through the
typed result so Go can render status. `Screen.Requires` still enforces hard
capability requirements before a screen opens.

Repeating reminders require `repeating-notifications/v1`, and notification
action buttons require `notification-actions/v1`. The runtime checks for
available support before admitting a repeat or action buttons so renderers
without support (including WebView and older hosts) fail explicitly
with `unsupported` instead of silently dropping the repeat or buttons. Android
displays at most three action buttons per notification (`notifications.MaxActions`),
and every action route must be registered on the Go app. See
[Android local reminders](../android.md#local-reminders) and
[UIKit reminders](../../render/ios/docs/services.md#reminders-actions-inline-replies-and-badge-counts).

### Reading clipboard text

AppKit, macOS GPU, Win32, Windows GPU, and native Android advertise `read` and
`write` for `clipboard/v1` when the clipboard service is available. Check
`contract.OperationSupport(nativeui.CapabilityClipboard, sharing.ClipboardRead)`
using the contract from `nativeui.RendererContract(ctx)` when building an
action that needs to read text. The runtime refuses a read before sending it
to a renderer that has not advertised `read`. This protects the clipboard
when a legacy renderer interprets every clipboard request as a write.

Return the following service request from a user-chosen action and register
its ID in `Route.Services`.

```go
nativeui.Result{Service: &nativeui.ServiceRequest{
    ID:        "read-clipboard",
    Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardRead},
}}
```

The continuation receives `outcome.Clipboard.Text` when `outcome.Status` is
`nativeui.EffectCompleted`. The Windows host opens the clipboard once using the
originating window or sheet and reads Unicode text. An empty string in the
text format is a successful read. An empty clipboard or one without text
returns a failure without a text result. Clipboard contention, unreadable
data and text over the byte limit also return failures. A missing window
returns `unsupported`.

Native Android checks for the system clipboard service during discovery.
Reading requires an explicit action from the current, resumed screen in a
focused window. If the screen changes or loses focus while the action is
pending, the host cancels the read. The Android host reads the primary clip
once and accepts one `text/plain` item with directly supplied text. URI and
intent items, multiple items, missing text, NUL, malformed Unicode and text
over 64 KiB return a failure with no clipboard content. An empty string in a
plain-text item completes successfully. Android can deny access or return no
clip under its clipboard policy. See [Android clipboard access](../android.md#clipboard).

The renderer leaves the editor and its draft in place. Clipboard text travels
only in the typed outcome. Keep it out of logs, status messages and automatic
saves. A lost acknowledgement can be checked with `complete` using the
service-result request ID. The renderer reports when it cannot confirm the
result and does not read the clipboard again during recovery. The ordinary
editor Paste command still inserts text with the editor's existing behavior.

In Gallery, open **Device → Clipboard**, choose **Copy text**, then **Read
clipboard**. The result displays the byte count. The read action appears
when the renderer advertises it.

### Reading and copying clipboard images

AppKit, Win32, Windows GPU, native Android, and UIKit advertise `read-image` and `write-image`
for `clipboard/v1` when clipboard support is available (on Windows, when the
host can register the `PNG` format; on Android, when `ClipboardManager` is
available). UIKit advertises image operations alongside text `write` and can
remove the image operations during a legacy `hello` retry. UIKit leaves text
`read` unavailable. Check each operation with `contract.OperationSupport` from
`nativeui.RendererContract(ctx)`. The runtime refuses either image operation
before admission if the renderer has not advertised it, refuses image reads
from continuations and file drops, and omits raw image bytes from pre-admission
action replies and settled replay state.

Use `sharing.Clipboard{Operation: sharing.ClipboardReadImage}` in a service
request returned from a user-chosen action. A successful read delivers
`outcome.Clipboard.Image` to the registered Go continuation. To copy an image,
use `sharing.ClipboardWriteImage` and pass a
`sharing.ClipboardImage{MediaType: sharing.ClipboardPNGMediaType, Data: pngBytes}`
in the request's `Image` field. The completed write returns a status without
echoing image bytes. Writing an image replaces the clipboard contents. Raw
image bytes are omitted from pre-admission action and `service-result` replies,
traces, and retained action records.

On AppKit, a successful explicit image read can return a write of the same
PNG bytes from its service continuation. This does not authorize a different
image, a text operation, a file-drop action, or another read.
UIKit can admit a PNG write from a successful service continuation while the
originating screen still owns the foreground task.

On Windows, both operations use the registered Windows format `PNG`, also used by
[Chromium's Windows clipboard](https://chromium.googlesource.com/chromium/src/+/23dba352a47777b57933ffedae93b481f7d5d76e/ui/base/clipboard/clipboard_format_type_win.cc).
On macOS AppKit, both operations are PNG-only (`public.png`): writes validate
the PNG before clearing `NSPasteboard`, and reads accept only `public.png`
(trimming trailing bytes after `IEND` and returning the PNG bytes including
ancillary chunks, matching Windows).
The encoded PNG can be at most 1 MiB, and each side can be at most 2048 pixels.
The host decodes the PNG to verify its content before transfer. On Windows, a
read copies at most 1 MiB from native memory and excludes bytes after the PNG
end so Windows allocation padding stays local, and a clipboard with only
bitmap, DIB, file or text formats returns `unsupported`. On AppKit,
`NSPasteboard.data(forType: .png)` loads the pasteboard item before checking
the 1 MiB bound, and a pasteboard holding only TIFF, JPEG, file URLs, text, or
no items returns `unsupported`.

On Windows and AppKit, the action runs on the originating window's thread while its window or
sheet is in the foreground. A background window returns `denied`, and
a missing owner returns `unsupported` on Windows or `cancelled` on AppKit.
Clipboard contention, unreadable memory and invalid or oversized images return
`failed`.

On native Android, both `read-image` and `write-image` require an explicit
action from the current, resumed screen in a focused window. Losing focus or
ownership cancels the operation (`cancelled`). A queued read checks ownership
before querying the provider and again before opening its stream. The main
thread checks ownership before delivering image bytes or setting the clipboard.
Writes validate the PNG before staging a read-only `content://` URI through
`TransferProvider` and clean up the previous staged file on overwrite, text
write/clear or disposal.
Reads accept one `content://` image item: valid bounded static PNGs pass
through, bounded static JPEG and WebP images transcode to a bounded PNG, empty
or non-image or animated clipboards return `unsupported`, corrupt or oversized
images return `failed`, and OS security refusals return `denied`.

On UIKit, both image operations require an admitted action and an active
foreground scene. Background, inactive, or unadmitted operations return
`cancelled` without touching the pasteboard. Reads look only for `public.png`
and return `unsupported` when absent or `denied` when data is withheld. Writes
validate strict base64 and PNG bounds before replacing the pasteboard with a
single PNG item. UIKit may materialize the whole item before checking the
1 MiB limit, which applies before decoding and sending bytes to Go.

Recovery uses the observed outcome and current draft without
reopening the clipboard. The runtime keeps binary image bytes out of raw action
replies, traces, errors, and retained post-settlement replay state; keep image
bytes out of status messages, diagnostic logs and automatic saves.

### Reading and copying clipboard files

AppKit, Win32, Windows GPU, native Android, and native iOS UIKit advertise
`read-files` and `write-files` independently under `clipboard/v1` (on Android,
`read-files` requires `ClipboardManager` and `ContentResolver`, and
`write-files` also requires the private `TransferProvider` authority; AppKit,
Android, and UIKit `hello` strip only the unsupported file operations when
connecting to an older Go runtime). Check that
`contract.OperationSupport` for the chosen operation returns
`nativeui.SupportAvailable`. The runtime refuses fallback support, an absent
operation, a file drop or a continuation. Discovery never inspects clipboard
contents. Each operation requires a new screen action.

Return a service request from a registered action to read files.

```go
return nativeui.Result{Service: &nativeui.ServiceRequest{
    ID:        "paste-files",
    Clipboard: &sharing.Clipboard{Operation: sharing.ClipboardReadFiles},
}}, nil
```

On completion, the continuation receives `outcome.Clipboard.Files`.
To copy files, use `sharing.ClipboardWriteFiles` and set `Clipboard.Files`
to a `[]files.Document`. Both directions accept one to four nonempty
documents with plain UTF-8 filenames, valid media types and at most 1 MiB
of decoded data in total. A single invalid document rejects the batch.
Writes return only status and message. Keep filenames and bytes out of
announcements and logs. The runtime omits write payloads from initial
action replies and drops them from action records on admission or refusal.

Windows uses the Unicode
[`CF_HDROP` file list](https://learn.microsoft.com/en-us/windows/win32/shell/clipboard#cf_hdrop).
The originating window or sheet must own the foreground. Losing foreground
returns `denied`, as does a file permission refusal. A missing owner or
missing file format returns `unsupported`. Busy access, malformed lists
and invalid files return `failed`. No unsuccessful read returns content.

The host closes the clipboard before opening files. Reads accept regular
files on fixed local drives, with at most 64 path components. Network and
device paths, alternate streams, directories and reparse points are refused.
Only the basename and bytes leave the host, with a media type inferred from
the extension or `application/octet-stream` for unknown extensions.
Writes stage temporary copies using the Windows share policy before replacing
the clipboard. Both file sharing and clipboard writes require a temporary
directory on a fixed local drive and refuse reparse points along the staging
path. Successful copies are scheduled for removal after 15 minutes.
If the process exits first, a later file share or clipboard write prunes
expired copies. Paste before expiry. Windows applications that read the
clipboard can access the staged paths and files during that interval.

Native Android requires an explicit screen action and active focused-window
ownership for both `read-files` and `write-files`, settling as `cancelled` if
focus or ownership is lost at any point. Writes validate every filename, media
type, strict base64 payload and the 1–4 file / 1 MiB combined budget before
staging read-only `content://` URIs through `TransferProvider`, building a
multi-item `ClipData` that preserves item order and MIME types, and cleaning up
and revoking any prior staged clipboard batch only after publication succeeds
(rolling back all staged files on partial staging failure, clipboard errors or
focus loss). Reads accept one to four `content://` URI items, reject empty or
text-only clipboards with `unsupported`, reject non-`content://` schemes (such
as `file://`), intent items, mixed clips, empty files and >4 items with
`failed`, enforce the 1 MiB combined streaming ceiling by actual bytes read
rather than `OpenableColumns.SIZE`, sanitize display names with safe fallbacks,
resolve MIME types via `ContentResolver.getType` with `application/octet-stream`
fallback, and settle `SecurityException` as `denied`. See
[Android clipboard access](../android.md#clipboard).

On macOS AppKit, both `read-files` and `write-files` require an admitted
explicit screen action from the foreground window or sheet. Background windows
return `denied` and a lost owner returns `cancelled` without touching
`NSPasteboard` or staging files. Writes validate 1–4 nonempty documents, the
1 MiB combined byte limit, strict RFC 4648 base64 payloads, plain UTF-8
filenames (at most 200 bytes, rejecting `/`, `\`, `:`, control characters, `.`,
`..`, and Unicode-whitespace-only names with Go `unicode.IsSpace` parity), and
RFC 2045 media types (at most 128 bytes with quoted-string-aware semicolon
handling) before staging copies atomically in an app-private temporary directory
(`0700` directories and `0600` files, one numbered slot per file so duplicate
or case-equivalent filenames keep their exact basename) and writing the ordered
`NSURL`s via `NSPasteboard.writeObjects`. Staging failures roll back the new
batch without touching the pasteboard; prior staged batches are removed only
after `writeObjects` succeeds, on a subsequent clipboard text/image overwrite,
or on renderer teardown. Reads accept 1–4 local regular `file://` URLs
(including Finder file-reference URLs) from `NSPasteboard`, returning
`unsupported` for empty, text-only, image-only, web-URL-only, or other non-file
pasteboards, `denied` for file permission errors, and `failed` for mixed
pasteboards, non-`file://` or remote-host URLs, remote/non-local volumes,
symlinks, Finder aliases, packages, directories, FIFOs, devices, sockets,
0-byte files, >4 items, or combined reads exceeding 1 MiB. Reads verify paths
with `lstat`, `URLResourceValues`, `open(..., O_RDONLY | O_NOFOLLOW | O_NONBLOCK)`,
`fstat` (`S_ISREG` and device/inode match), and bounded chunked reading up to
the remaining byte budget, sanitize display names with `"file-1"`..`"file-4"`
fallbacks, and infer MIME types via `UTType(filenameExtension:)` with
`application/octet-stream` fallback.

On native iOS UIKit, both `read-files` and `write-files` require an admitted
explicit screen action on an active foreground scene; background, inactive, or
unadmitted requests settle as `cancelled` without touching `UIPasteboard`, and
iOS WKWebView hosts omit and refuse both operations as `unsupported`. Discovery
never probes `UIPasteboard.general`. Writes validate 1–4 nonempty documents,
the 1 MiB combined decoded byte limit, strict RFC 4648 base64 payloads, plain
UTF-8 leaf filenames (at most 200 bytes, rejecting `/`, `\`, `:`, control
characters, `.`, `..`, and Unicode-whitespace-only names with Go
`unicode.IsSpace` parity), and RFC 2045 media types (at most 128 bytes with
quoted-string-aware parameter validation and base-type normalization) off the
main thread before mapping each MIME type to a concrete `UTType` (`public.utf8-plain-text`,
`com.adobe.pdf`, `public.png`, `public.jpeg`, `public.json`,
`public.comma-separated-values-text`, `public.data`, or a concrete non-dynamic
`UTType(mimeType:)` with `public.data` fallback) and writing raw file bytes plus
leaf-filename and media-type metadata via
`UIPasteboard.general.setItems(_:options:)`, without writing OS file paths.
Reads pre-inspect metadata-only item counts and type identifiers
(`numberOfItems` and `types(forItemSet:)`) before accessing `itemProviders` or
reading data, returning `unsupported` with zero data or `itemProviders` reads
for empty, bare plain-text, rich-text (`public.rtf`, `public.html`,
`com.apple.webarchive`, `public.xhtml`, ignoring UIKit-synthesized
`com.apple.rtfd` when accompanied by a flat rich-text representation), web-URL
(`public.url`, `public.url-name`), or unregistered non-file pasteboards,
`failed` with zero data or `itemProviders` reads for file-URL
(`public.file-url`), directory, symlink, alias, standalone `com.apple.rtfd`,
package, bundle, mixed, or >4-item pasteboards, `denied` when
`UIPasteboard` withholds data for an advertised item, and `failed` for 0-byte
items or batches exceeding 1 MiB combined. Only after pre-inspection succeeds do
reads fetch `itemProviders` (at most once per call, lazily for items lacking
explicit filename metadata). Accepted items preserve item order,
sanitize filenames (synthesizing `clipboard-1.<ext>`..`clipboard-4.<ext>` when
absent or invalid), and normalize media types to concrete MIME values matching
`device/sharing`. See
[UIKit sharing and clipboard](../../render/ios/docs/services.md#sharing-and-clipboard).

### Sharing files on Windows

Use `contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareFiles)`
with the contract from `nativeui.RendererContract(ctx)` to discover the
Windows file-sharing operation. Return a `ServiceRequest` with a `Share`
request containing the admitted `files.Document` values from an explicit
action. The request can include text and a title. Register its ID in
`Route.Services` to receive the outcome.

Win32 and GPU use the originating HWND to open Windows Share. The host
validates the request and Windows filenames, writes private temporary
copies, and opens each copy as a `StorageFile`. It supplies just those files
to the chooser via read-only `DataPackage.SetStorageItems`. See Microsoft's
[desktop Share contract](https://learn.microsoft.com/en-us/windows/apps/develop/windows-integration/integrate-sharesheet-send),
[StorageFile lookup](https://learn.microsoft.com/en-us/uwp/api/windows.storage.storagefile.getfilefrompathasync),
[storage item package API](https://learn.microsoft.com/en-us/uwp/api/windows.applicationmodel.datatransfer.datapackage.setstorageitems),
and [filename rules](https://learn.microsoft.com/en-us/windows/win32/fileio/naming-a-file).

A completed outcome means Windows received the package for its chooser.
Delivery is unconfirmed. The host removes staged copies if it observes
cancellation before settlement or if the provider fails. After handoff,
the copies can stay for 15 minutes so the chooser or target can read them
after the action settles. A later file share clears expired copies if the
process exited before cleanup.

### Streamed file sharing on Windows

Win32, Windows GPU, and native Android advertise `sharing.ShareStreamFiles`
(`stream-files`) alongside `text` and `files` under `sharing/v1` when file
sharing (and on Android, `streambind` plus the private `TransferProvider`) is
available. Non-Windows GPU (Linux and macOS) and other renderers omit
`stream-files`, and the runtime strips `stream-files` during `hello` for
renderers other than `android`, `win32`, and `gpu`. Native Android selectively
strips only `stream-files` during `hello` if an older Go runtime rejects it,
keeping `text` and `files` intact.

Check `contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareStreamFiles)`
for `nativeui.SupportAvailable` before offering a streamed share action. From an
explicit, non-committing screen action (`Commit: false`, preserving the screen
and editor), return a `ServiceRequest` whose `Share.StreamFiles` slice holds
one to four `sharing.StreamFile` values built from live `*files.Handle`
snapshots via `sharing.StreamFileFromHandle(handle)` (optionally accompanied by
`Title` and `Text`, and never mixed with inline `Files`).

- **Admission and ownership**: Streamed shares are withheld from initial and
  replayed `action` replies and admitted only on `complete`. Continuations and
  file drops are refused. Before admission, `nativeui.Runtime` verifies every
  handle is active, non-duplicate, within `sharing.MaxStreamBytes` (64 MiB
  combined), and owned by the current screen session's active snapshot table
  (rejecting forged, external, foreign-session, and revoked handles before
  reaching the renderer).
- **Wire boundary and chunked staging**: `StreamFile.Handle` is excluded from
  JSON (`json:"-"`). Only wire metadata (`name`, `mediaType`, `size`) crosses
  JSON; validated handles move once in process through `internal/sharebridge`
  keyed by the opaque `ServiceID`. On Windows, the host streams each snapshot
  off the UI thread in 32 KiB chunks into private, pinned, fixed-drive staging
  subdirectories (`<temp>/gofastr-native-outgoing/share-<rand>/<index>/<name>`)
  without buffering multi-MiB payloads in RAM, re-verifying safe Windows leaf
  filenames, byte sizes, and `MaxStreamBytes` during copy, then hands the staged
  paths to `IDataTransferManagerInterop` (`DataPackage.SetStorageItems`). On
  native Android, `render/android/streambind` exposes a one-shot, read-only
  chunked bridge (`<= 32 KiB` chunks) observing source-handle revocation without
  exposing raw OS paths or handle pointers to Java; `StreamShare.java` streams
  each file off the main thread into per-index subdirectories under the private
  read-only `TransferProvider` (`<cacheDir>/mobile-transfers/sh-<uuid>/<index>/<name>`)
  so duplicate filenames never collide, re-checks source-handle revocation right
  before launching `Intent.createChooser` with `Intent.ACTION_SEND` (1 file) or
  `Intent.ACTION_SEND_MULTIPLE` (2–4 files), `ClipData`,
  `FLAG_GRANT_READ_URI_PERMISSION`, and a package-scoped, nonce-matched
  one-shot `PendingIntent` (`FLAG_ONE_SHOT | FLAG_IMMUTABLE`) target-chosen
  callback registered with `RECEIVER_NOT_EXPORTED` on Android 13+. Choosing a
  target app settles as `completed` (noting Android does not confirm recipient
  delivery), while dismissing the chooser without choosing a target settles as
  `cancelled`.
- **Cancellation and cleanup**: User cancellation, provider failure, source
  handle revocation, privacy lock, screen departure, or window/activity teardown
  cancels the share context, closes all open readers/file handles, and removes
  the staging directory immediately before handoff. On live share handoff,
  staged copies follow a 15-minute post-handoff retention (with bounded cache
  sweeping on Android) so the chooser or target app can finish reading them
  after settlement. Settlement is one-shot with replay rejection and preserves
  the live editor draft.

### AppKit clipboard and external links

Register a `Route.Services` continuation and return a `ServiceRequest` from
the corresponding action. For `Clipboard`, use `sharing.ClipboardRead` to
get text in `ServiceResult.Clipboard`, or `sharing.ClipboardWrite` with
the text to copy. Empty write text clears the pasteboard under the same `write`
operation. A plain-text entry containing an empty string is a valid read.
Missing, unreadable, invalid UTF-8, NUL-containing or oversized text yields
`EffectFailed` without clipboard content.

For PNG images, check `contract.OperationSupport` for
`sharing.ClipboardReadImage` (`read-image`) or `sharing.ClipboardWriteImage`
(`write-image`) under `clipboard/v1`. Image writes decode strict base64 and
validate PNG signature, chunk CRCs, pixel dimensions (up to 2048 pixels per
side), byte ceiling (1 MiB), trailing-byte absence, and full image decode before
calling `clearContents()` on `NSPasteboard`, so invalid writes never alter the
existing pasteboard. Image reads are PNG-only (`public.png`, returning exact
PNG bytes up to `IEND`, including ancillary chunks); `NSPasteboard.data(forType: .png)`
loads the pasteboard item before checking the 1 MiB bound. Empty, text-only,
TIFF-only, JPEG-only, file-URL, or other non-PNG pasteboards return
`EffectUnsupported` without a payload; corrupt or oversized PNGs return
`EffectFailed`; non-foreground windows return `EffectDenied`.

AppKit allows a successful `read-image` continuation to write back the exact
PNG bytes it received. A different image, a text operation, a clipboard file
operation, or a clipboard request from a file drop requires a separate screen
action.

For clipboard files, check `contract.OperationSupport` for
`sharing.ClipboardReadFiles` (`read-files`) or `sharing.ClipboardWriteFiles`
(`write-files`) under `clipboard/v1`. AppKit advertises both operations in
`hello` and selectively strips unsupported file operations if an older Go
runtime rejects them while preserving text and image clipboard operations.
See [Reading and copying clipboard files](#reading-and-copying-clipboard-files).

For an external URL, return `OpenURL: &links.Open{URL: "https://example.org/help"}`.
Check `contract.OperationSupport(nativeui.CapabilityOpenURL, links.OpenOperation)`
when offering the action. The `device/links` contract validates absolute
HTTP(S) targets without credentials. AppKit uses `NSWorkspace.open` and
reports `EffectCompleted` when macOS accepts the handoff or `EffectFailed`
when it rejects it. Acceptance confirms the handoff only.

AppKit resolves the opaque service admission on the originating window or
app sheet. If it loses that owner before the OS call, it sends `EffectCancelled`.
The continuation receives the original action target and the latest editor
values. Keep clipboard text in the typed result and use a plain announcement
for status. An outcome-only continuation keeps the mounted controls and their
selection. The standard Edit menu continues to use AppKit's responder chain.

The macOS GPU renderer (`render/desktop`) advertises the same `clipboard/v1`
(`read`, `write`) and `open-url/v1` (`open`) operations over the shared
`render/nativeframe` controller. Clipboard reads, writes and clears and
external URL opens require a direct screen action. Continuations and file
drops cannot admit these requests. The GPU window must be active, key and
visible to start an operation.

Clipboard operations use the system pasteboard's `public.utf8-plain-text`
representation. Reads require an original plain-text representation and
reject missing, unfulfilled promised, system-translated, oversized,
NUL-containing or invalid UTF-8 text without returning a payload.
Reads cancel if focus is lost before
delivery. Writes validate up to 64 KiB of UTF-8 without NUL and publish that
type regardless of text prefixes. An empty write clears the pasteboard.

External links validate through `device/links` and invoke
`/usr/bin/open -- <url>` off the UI thread with a timeout and redacted errors.
A close request cancels the pending operation and settles the result before
running the usual keep-or-discard draft checks. Clipboard workers check
cancellation around synchronous pasteboard calls and suppress a result
after owner loss.

### AppKit text sharing

Check `contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareText)`
before offering a Share action. Register its `Route.Services` continuation
and return `ServiceRequest{ID: "share", Share: &sharing.Request{Title: title, Text: text}}`
from the action. Text must be nonempty UTF-8 without NUL and fit in 64 KiB.
The optional title is at most 200 UTF-8 bytes without control characters.
AppKit sends one plain-text item to the system chooser and sets the chosen
provider's subject when a title is supplied. Providers decide how to use it.

The runtime admits the request on `complete` for the explicit action.
The renderer opens the chooser from the originating pane of the foreground
window or app sheet. AppKit advertises `text` and `files` under `sharing/v1`;
requests from continuations are refused before admission. See
[AppKit file sharing](#appkit-file-sharing) for bounded document requests.

`EffectCompleted` confirms AppKit's provider handoff callback. Recipient
delivery remains unconfirmed. Chooser dismissal, a provider reporting user
cancellation and loss of the originating window or sheet return
`EffectCancelled`. A provider error or an unconfirmed handoff after 30 seconds
returns `EffectFailed`. Each result contains a status and a plain message.

The Go continuation receives the admitted action values in
`request.ServiceValues` and the current validated values in `request.Values`.
If newer form edits fail validation, the continuation uses the admitted values
and the editor keeps the newer draft. A changed target outside the form still
returns `conflict`, and this fallback applies only to sharing: clipboard and
open-URL results with an invalid form still fail validation. An outcome-only
continuation keeps the
mounted editor, its selection and focus. The host can retransmit the same
result once if its acknowledgement is lost. The runtime uses the result
identity to return the prior observation without rerunning the continuation.
The owner can lose key-window status while the provider runs, so the adapter
checks foreground status before opening and tracks window or sheet loss
through settlement.

### AppKit file sharing

Check `contract.OperationSupport(nativeui.CapabilitySharing, sharing.ShareFiles)`
before offering a file-sharing action. Register its `Route.Services`
continuation and return
`ServiceRequest{ID: "share", Share: &sharing.Request{Title: title, Text: text, Files: documents}}`
from the explicit action. Requests can carry up to four documents
(`sharing.MaxFiles`) whose individual and combined decoded sizes fit within
1 MiB (`sharing.MaxBytes`), with optional text up to 64 KiB and an optional
title up to 200 UTF-8 bytes without control characters.

The runtime admits file shares on `complete` only when the renderer advertised
`files` under `sharing/v1` and refuses requests from continuations or drops.
Before touching disk or presenting `NSSharingServicePicker`, the AppKit adapter
validates document count, base64 payloads, individual and combined byte limits,
MIME media types, and filenames (rejecting empty names, names over 200 UTF-8
bytes, path separators, control characters, NUL bytes, traversal segments,
leading or trailing spaces, trailing dots, and reserved characters or device
names).

Valid payloads are written to an operation-private temporary directory
(`0700` directories and `0600` files) with one numbered subdirectory per
document so duplicate or case-equivalent filenames keep their exact spelling.
AppKit passes the staged file URLs (after optional text) to
`NSSharingServicePicker`, sets `subject` when a title is supplied, and removes
the temporary directory immediately on completion, cancellation, provider
failure, 30-second timeout, or loss of the owning window or sheet. Invalid or
rejected requests never create temporary files or open the chooser. Continuation
settlement, live-draft retention, and byte-identical result retry follow the
same contract as [AppKit text sharing](#appkit-text-sharing).

### Linux GTK 4 PNG clipboard and file sharing

The Linux GTK 4 renderer (`render/linux`) advertises `write` and `write-image`
under `clipboard/v1` (plus asynchronous bounded `read` and `read-image` on
Wayland displays), `open` under `open-url/v1`, and `files` under `sharing/v1`
when GTK 4.12+ `GtkFileLauncher` symbols resolve.

`write-image` validates bounded PNGs (up to 1 MiB and 2048 pixels per side)
before calling `gdk_content_provider_new_for_bytes` and
`gdk_clipboard_set_content`. On Wayland, `read-image` streams `image/png`
asynchronously up to 1 MiB + 1 byte under a 5-second timeout and `GCancellable`,
settling `G_IO_ERROR_NOT_SUPPORTED` as `EffectUnsupported` and oversized or
corrupt PNGs as `EffectFailed`.

For `sharing/v1` (`files`), GTK verifies owner UID and `0700` permissions on
`<DataDir(app.ID)>/share/`, pins it with `os.OpenRoot`, prunes staged
directories older than 15 minutes, stages one validated document (`0700`/`0600`),
and launches `GtkFileLauncher` with `always-ask = true` (routing through XDG
Desktop Portal `OpenURI.OpenFile` where available) under a 30-second deadline.
Multi-file requests (`len(Files) > 1`) and requests with a non-empty `Text`
payload settle cleanly as `EffectUnsupported` without staging files; `Title` is
not separately forwarded by `GtkFileLauncher`, and `text` / `stream-files`
remain unadvertised. Cancellation, dismissal, provider failure, timeout, or
owner loss deletes the staged copy immediately through the pinned root;
completed handoff confirms desktop chooser handoff only (recipient delivery is
unconfirmed) and retains the staged copy for 15 minutes.

### Windows OS media transport controls (`media-controls/v1`)

Win32 (`render/windows`) and Windows GPU (`render/desktop`) advertise
`publish`, `clear`, and `observe-controls` under `media-controls/v1` when
Windows System Media Transport Controls WinRT interop
(`ISystemMediaTransportControlsInterop`) can be activated. macOS and Linux GPU
omit `media-controls/v1`, and `render/nativeframe` downgrades `media-controls/v1`
selectively when connecting to older Go runtimes.

Explicit non-committing screen actions return
`ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{...}}`
(refusing continuations, file drops, and committing or draft-clearing actions).
When `RuntimeOptions.Events` is attached, `nativeui` negotiates
`media-controls/v1` `observe-controls` and live publication updates for `win32`
and `gpu` without requiring `lifecycle/v1`; `AppEvents.SubscribeMediaControls()`
delivers validated remote transport commands (`play`, `pause`, `stop`, `next`,
`previous`, `seek`) with strictly monotonic positive nanosecond timestamps, and
a completed non-stopped `Publish` returns `ServiceResult.MediaControls`
(`*nativeui.MediaControlsPublication`) so the player can issue asynchronous
`Update(ctx, request)` state updates or clears. `BackgroundAudio` is an Android
foreground-service lifecycle flag; on Windows desktop, SMTC sessions remain
bound to the owning top-level window `HWND` until cleared, stopped, or closed
whether `BackgroundAudio` is `false` or `true`.

The Windows host (`render/internal/winhost`) binds lazily per top-level window
`HWND` via `ISystemMediaTransportControlsInterop::GetForWindow`, updates
`PlaybackStatus`, `DisplayUpdater` music properties (`Title`, `Artist`,
`AlbumTitle`), timeline properties, `ISystemMediaTransportControls2` playback
rate, and enables only `AllowedActions`. Remote callbacks are filtered against
the active `AllowedActions`, negative seeks are dropped, seeks past positive
durations are clamped to the published duration, secondary windows own
independent `HWND` bindings without disturbing the primary window, and `Clear`
or window teardown unregisters COM event tokens and releases all COM objects.

### Foreground ownership and recovery

The per-connection foreground owner is shared with presentations and files.
The owner is held until service-result **completion**, not just receipt. Closing
releases the owner, but late results stay invalid. `Commit` continuations share
the mutation mutex. An internal failure is an **unknown mutation**: the retained
session locks out new actions even after completion, preserves dirty drafts,
and requires inspecting/reconciling data rather than blind retries.

Recovery may repeat read-only `complete`. A repeated service-result with the
same request identity must match the original service ID, observed result,
revision and values; it only returns the recorded outcome. Neither path repeats
OS work or a Go write. Hosts must not rerun a share, clipboard operation, recording,
notification schedule or continuation to recover uncertain transport. The
one-shot ledger is process-local, capped at 64 actions per retained instance,
with a result slot required before admitting OS work; it is not durable
exactly-once OS delivery. An 8 MiB command-envelope bound also
applies. A crash/restart does not authorize replaying unobserved work.

Adapters own caret/IME/dirty-buffer preservation. Clipboard is explicit-action
only; Web Share fallback downloads must be labeled downloads, not actual
sharing. A plain browser does not implement system reminder scheduling through
an in-page timer. Secure MediaRecorder support is optional. Native providers
use temporary private files with cleanup.

## Live reads

`Screen.Live *Live`, `Live{Version string}`, and `Route.Watch Watch` declare
observation. `Watch` is `func(context.Context, Request, string) (string, error)`.
Tokens are nonempty, at most 256 UTF-8 bytes, without control characters;
applications should include an epoch to avoid token reuse after restart.

`kind: "watch"` sends `dataVersion` and the **already rendered authorized query**
(search/filter/page keys only), not a changed editor buffer or selected IDs.
`Reply.DataVersion` and explicit `changed` report an observation only: no
navigation, screen replacement, editor checkpoint or mutation is performed.
Open responses also include the screen's data version. A different query needs
an explicit new `open` first. The runtime re-renders for authorization both
before waiting and before publishing a result.

Waiting releases the session lock, has a context deadline no later than ten
seconds, and returns when cancelled even if an application callback ignores its
context. A timeout is unchanged, not a fabricated update. Closing, opening a
replacement screen, superseding a semantic draft, or any subsequent nonwatch
command invalidates/cancels the pending generation. Stale completions cannot
publish a change. One callback per session and at most `MaxSessions` callbacks
per runtime may remain outstanding; callbacks **must honor context cancellation**
because Go cannot forcibly stop application goroutines.

Only adapters' visible live collection should watch. They cancel on departure,
coalesce replaceable read refreshes, use current query controls, retain still
valid selected IDs/scroll and never replace an editor buffer. This is
process-local observation, not remote sync or durable background execution.

## Deterministic task behavior

Zero-value `behavior.Task` is idle. `Begin(TaskRead|TaskMutation) (uint64, bool)`
returns an admitted generation. `Complete(generation, TaskState, message) bool`
settles that generation once; `Cancel(generation) bool` applies only to reads.
`Snapshot() TaskSnapshot` returns generation, kind, state, message and `CanRetry`.
States are `TaskIdle`, `TaskLoading`, `TaskSucceeded`, `TaskFailed`,
`TaskCancelled`, `TaskUnknown` (`idle`, `loading`, `success`, `error`,
`cancelled`, `unknown`). A newer read supersedes older reads; stale completions
do nothing. Pending mutations cannot be replaced/cancelled. Unknown mutations
stay nonretryable. Failed/cancelled reads expose explicit retry; this object
does not schedule, cancel OS work, or perform automatic retries. Messages are
bounded to 512 bytes, generations are monotonic, and transitions use no random
IDs or clocks. The gate is safe for concurrent completion/snapshot calls.

## Verification and implementation notes

Tests of the typed API use `Runtime.CommandJSON`, not internal handler calls.
Codec and Task tests are pure Go. The tests cover all four services, reminder
operations, all five outcomes, stale/foreign IDs, one-shot settlement and
recovery, current-draft preservation, exact result fingerprints, revoked source
actions, immutable input snapshots, unknown-write locks, cross-service
foreground contention, live cancellation/query authorization and obsolescence.

Run:

```sh
go test ./nativeui ./behavior ./device/notifications ./device/sharing ./device/audio
go test -race ./nativeui ./behavior ./device/notifications ./device/sharing ./device/audio
go vet ./nativeui ./behavior ./device/notifications ./device/sharing ./device/audio
GOWORK=off go test ./nativeui ./behavior ./device/notifications ./device/sharing ./device/audio
```

The owned-package test/race/vet matrix also passes with `GOWORK=off`. Existing
`device/files` and `device/photos` tests/race checks pass as well. The complete
`examples/notes/notesnative` consumer suite passes after the parallel Notes
worker's paging changes; no Notes source was edited by this slice.

### 2026-11-05 — One-shot services and cancellable watch
- Scope: device-services, nativeui, behavior/task.
- Trigger: cloning the files pattern can miss input drift, source reauthorization
  and cancellation bytes, or leave a live read holding the session mutex.
- Approach: freeze admitted requests, fingerprint complete observed results,
  reauthorize without dispatching the source action, lock unknown mutations,
  and invalidate watch generations before releasing/retiring sessions.
- Evidence: public-command regression tests in `nativeui/runtime_services_test.go`
  and `nativeui/runtime_live_test.go`, plus the command matrix above.
- Next time: keep OS execution outside recovery; test delayed completion after
  close/replacement and do not extend legacy file defects into service flows.
- Status: active; real-provider/browser acceptance belongs to the host workers.
