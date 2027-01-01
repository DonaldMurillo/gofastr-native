# Component gallery

`examples/gallery` is a separate app that exercises the `nativeui` screen contracts one at a time. Notes covers one product; the gallery covers the contracts, so you can watch how each renderer handles a single feature, see a refusal, or reproduce a bug without Notes data in the way.

The gallery keeps all state in memory except drafts. Saves never touch disk.

## Packages

| Package | Purpose |
|---|---|
| `examples/gallery/gallery` | The screens. `New()` returns the `*nativeui.App`. |
| `examples/gallery/gallerynative` | gomobile bind package for `--renderer native`: `Start`, `Stop`, `Root`, `Command`, `Render`, `Dispatch`. |
| `examples/gallery/galleryweb` | `Build(dataDir, platform, options)` composes the gallery with the WebView renderer inside an in-process `mobilehost`. It opens no listener. |
| `examples/gallery/cmd/gallery-sim` | Opens the WebView build in a phone-shaped Chromium window through `browsersim`. |

## Running it

In a browser, with no HTTP listener:

```
go run ./examples/gallery/cmd/gallery-sim --platform android --trace
go run ./examples/gallery/cmd/gallery-sim --platform ios --headless --screenshot gallery.png
go run ./examples/gallery/cmd/gallery-sim --describe
```

`--trace` prints redacted `gofastr-trace` lines to stderr. `--describe` prints the route registry as JSON and exits. The data directory and browser profile are temporary and removed on exit. Set `SIM_CHROME` or pass `--chrome` if Chromium is not found.

On a device or simulator, bind `gallerynative` the same way as Notes:

```
gofastr-native run --platform android-emu --renderer native --pkg ./examples/gallery/gallerynative
```

On AppKit, run `gofastr-native run --platform macos --renderer native
--pkg ./examples/gallery/gallerynative`. On Windows GPU, run
`gofastr-native run --platform windows --renderer gpu --pkg ./examples/gallery/gallerynative`.
Open **Device → Files**, export the 2 MiB sample, then import that file with
**Import large file**. Compare the reported size and SHA-256 with the
saved file.

In a Windows native or GPU window, drop the exported file from Explorer onto
the Files pane to run the same import and check the digest again. The pane
accepts one file up to 64 MiB.

On macOS (`--renderer native`) and Windows (`--renderer native` or
`--renderer gpu`), open **Controls → Progress indicator**. Focus **Advance**
and press it to step from zero to four files copied. The next press resets the
bar. Focus stays on the button.

On Win32, run `gofastr-native run --platform windows --renderer native
--pkg ./examples/gallery/gallerynative`. In **Controls**, choose **Open
draft in new window**. Enter text in the second window and close it with
**Keep draft**. Use the same button to reopen the draft.

Open **Device → Text recognition** in Win32 or Windows GPU and choose
**Recognize text** to read the bundled image with the local Windows recognizer.
The action appears when Windows has a recognizer for a profile language.

On native Android built with `--android-document-scan`, open **Device → Scan
document** and choose **Scan first page** to capture up to four camera pages
into one PDF. Gallery announces the PDF byte size and discards the scan.
Emulator, physical camera, and TalkBack checks are **NOT RUN**.

Add `--debug-trace` to enable tracing in the gallery's native binding. The
x86_64 Android gallery APK was built with that flag. Device installation,
launch and native log routing have not been checked for this change. See
[debugging](debugging.md) and the [validation record](developer-workflow.md#validation-record).

To list which screens open under each assumed renderer profile without a device, see `gofastr-native inspect` in [debugging](debugging.md).

## Screens

The root has four tabs.

| Route | Shows | Requires |
|---|---|---|
| `/gallery/fields` | Text, multiline, toggle, select, date and time fields with Validate and Save | editor |
| `/gallery/number` | Optional decimal offset from -10.5 to 10.5 mm, a disabled zero reference, and draft recovery | editor, number-field (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/gallery/progress` | Read-only file copy progress updated by Advance | progress (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/gallery/rich-text` | Read-only hours notice with bold text. Switch hours updates the notice. | rich-text (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/gallery/table` | Stock counts with sortable Item and Count columns, single selection, and a refresh action | table (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/gallery/table/{id}` | A stock note with draft recovery | editor |
| `/gallery/secure-text` | Masked sample text and an ordinary note that can be recovered from a draft | editor, secure-text-field (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/gallery/slider` | Gain from -12 to 12 dB in 3 dB steps, a disabled zero reference, and draft recovery | editor, slider (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/gallery/document` | Document form style | editor |
| `/gallery/draft` | Draft restore; Finish clears the draft | editor, drafts (fallback allowed) |
| `/gallery/unknown` | Simulate a lost save confirmation. **Reset demo** returns to Controls. | editor, presentation, navigation |
| `/lists/browse` | 60 rows with search, a parity filter, refresh and paging by 20; row 7 is disabled | none |
| `/lists/grid` | Fruit tiles with selection and Reverse order; use the arrow keys on desktop, and resize or rotate to reflow columns | grid when advertised (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, and WebView), ordinary list otherwise |
| `/lists/rows/{id}` | Row detail; out-of-range IDs return `not_found` | none |
| `/lists/actions` | Swipe actions, one destructive | none |
| `/lists/select` | Multi-select, at most 3 | none |
| `/lists/reorder` | Move steps up and down by stable ID. Open a step to edit a draft, then move it in a wide window. | list-reorder (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/lists/reorder/{id}` | Step detail with a recoverable notes draft | editor |
| `/lists/board` | A card board: hold a card to lift it, drag it to a place in any column, tap it to open it. A switch refuses the next move to show the card going back. | view (UIKit, native Android and WebView for the places; other view renderers drop on the column) |
| `/lists/board/cards/{id}` | Card detail with its column and place | none |
| `/lists/history` | Opens at entry 100 of 120 with a tint, loads twenty earlier entries near the top, and Go to entry 110 scrolls again | none |
| `/lists/thread` | A composer screen that opens at its newest message, follows sent messages, loads older ones near the top and finds message 45 | view |
| `/lists/empty` | Empty list state | none |
| `/lists/live` | A live list; Add bumps a version counter | live |
| `/lists/sections` | Select tasks, reverse their sections, and move a task with Mark done | sectioned-list (native Android, AppKit, UIKit, Win32, desktop GPU, Linux GTK 4, TUI, and WebView) |
| `/feedback/present/{kind}` | alert, confirmation, menu, dialog, sheet, single and multiple choice | presentation |
| `/feedback/effects/{effect}` | haptic, announcement and share effects | haptics or share fallback; announcement |
| `/feedback/navigation` | Push and pop | navigation |
| `/feedback/sheet` | Sheet open and dismiss | sheets (fallback allowed) |
| `/feedback/text`, `/feedback/images` | Plain text; two PNGs drawn by Go | none |
| `/device/capabilities` | Search built-in capabilities and filter by support level | none |
| `/device/capabilities/{id}` | Capability ID, support level and reported operations, or the renderer guide | none |
| `/device/files` | Small-file import and export, plus streams where advertised | files |
| `/device/document-scan` | Multi-page camera scan to one PDF; reports byte count and discards it | `files/v1` with `scan-document` for the action (native Android with `--android-document-scan`) |
| `/device/ocr` | Read a bundled sample image using the local Windows recognizer | `ocr/v1` with `recognize` for the action |
| `/device/clipboard`, `/device/share-text` | Clipboard and system share through device services | clipboard, sharing |
| `/device/brightness` | Set brightness to 40% and restore the previous value (window-scoped on Android; display-wide in full-screen scenes on UIKit with user-change preservation) | window-brightness (native Android and UIKit) |
| `/device/protected` | A protected screen with a lock route | privacy |

In **Device → Capability matrix**, choose a count to filter by status or search
by name or protocol ID. Open a feature to see its ID and any operations the
renderer reported. The list groups features when the renderer supports
sections. **Unavailable** means the renderer explicitly reported no support.
**Not advertised** means it omitted the capability. Outside a negotiated
connection, every status is **Unknown**. The WebView starts in this state
and updates the list after negotiation. Device support still depends on the
hardware, OS and permissions. The exported `gallery.Matrix` text report keeps
its original set of capabilities and order.

In **Controls → Simulated unknown save**, **Save** opens an alert and writes
nothing. **Reset demo** is the only choice. It returns you to Controls,
where you can reopen the demo for a fresh attempt. Real commits with an
unknown outcome still block retries and navigation.

In **Controls → Sortable table**, click a sortable column header on AppKit, or
use Tab and press Enter or Space on Windows, to change the order. Use the arrow
keys in the table to select a row. Press Enter (or double-click on AppKit) to
open its stock note. In a wide window, type a note, then sort or use **Refresh
counts** while the editor is still open.

In **Sectioned list**, pick a task and choose **Reverse sections** to see
the selection follow it. On AppKit and Win32, open the context menu on
**Review budget** (right-click, or Shift+F10 on Win32) to choose **Mark done**.
On Windows GPU, use the row's **Actions for Review budget** menu. On native Android,
swipe left on **Review budget** or open its **Actions for Review budget**
menu to choose **Mark done**.

In **Reorder a list**, on AppKit use each row's **Move Up** and **Move Down**
buttons, context-menu items, or Option+Up / Option+Down while focused on a row
to move enabled steps while preserving focus on the moved row.

A screen whose requirement the renderer lacks is refused before any handler
runs. Under the `webview` profile of `gofastr-native inspect`,
`/device/protected`, `/device/clipboard` and `/device/share-text` are refused
for privacy, clipboard and sharing. `/lists/sections`, `/lists/reorder`,
`/lists/grid`, `/gallery/table`, `/gallery/number`,
`/gallery/slider`, `/gallery/secure-text`, `/gallery/progress` and
`/gallery/rich-text` open. `TestInspectGalleryUnderSyntheticProfiles` checks
this.

## Tests

- `go test ./examples/gallery/...` renders and reaches every route, runs every declared action, checks validation keys, the simulated save and reset, requirement refusals, the capability list and text report, file import reporting and presentation results.
- `go test -tags gofastr_debugtrace ./examples/gallery/gallerynative` checks the tagged trace hook.
- `go test ./internal/simtest -run TestGalleryWebView` walks every tab and row in headless Chromium for both phone shapes and drives validation, save, simulated save recovery, a refusal, capability search, live updates, each presentation kind, an announcement, and push and pop. Set `SIM_SHOTS` to keep screenshots.
