# Picture controls and previews on UIKit

In an editable [block document](blockeditor.md#what-an-editor-shows), tap the
ellipsis on a picture to edit its alt text, move it, delete it or replace it
when the document accepts uploads. The button’s accessibility label is
**Picture actions** and its value is the picture’s description. On very
narrow pictures, the button sits beside the image so each tap target has room.
Read-only documents omit this menu. Retry and upload controls stay in the row.

Tap the picture itself to open it in either mode. The opaque full-screen
overlay keeps the presenting screen attached. This matters because the host
disposes compiled components when their screen disappears.

The inline preview fits the decoded pixels to the available width and at most
four fifths of the window height. It remembers the dimensions when the pixels
leave the cache. The viewer fits the image below its controls, then zooms the
image alone. Repeated layout passes at the same size preserve zoom and pan.

A refresh that keeps the picture in the document leaves the viewer open.
When the picture session changes, the viewer clears the old pixels and asks
Go to load the address again. A refused load, a removed picture, a missing
session, another document or disposal closes the viewer. During a presentation
transition, it clears the picture immediately and finishes closing on arrival.

The Mac Catalyst checks in `TestUIKitEditorPicturesAndTables` and
`TestUIKitEditorPictureViewer` exercise the controls, presentation, refresh,
fit, zoom and teardown. **NOT RUN** on hardware with these checks are pinch
and double tap, rotation, the software keyboard and VoiceOver.
