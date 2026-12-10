package windows

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"runtime"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

const mediaTextFixture = "# Agenda\n<em>Plain text</em>"

var mediaInk = color.RGBA{R: 35, G: 182, B: 105, A: 255}

type mediaFixture struct {
	version atomic.Int32
	watches atomic.Int32
	opens   atomic.Int32
	drafts  behavior.DraftStore
}

func openMediaFixture(t *testing.T, live bool) (*window, *mediaFixture) {
	t.Helper()
	return openMediaFixtureWithPDF(t, live, nil)
}

func openMediaFixtureWithPDF(t *testing.T, live bool, decode winhost.PDFDecode) (*window, *mediaFixture) {
	t.Helper()
	f := &mediaFixture{}
	f.version.Store(1)
	source := image.NewRGBA(image.Rect(0, 0, 380, 152))
	draw.Draw(source, source.Bounds(), image.NewUniform(mediaInk), image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	photo, err := nativeui.NewImage("park", "A green park", encoded.Bytes(), 380)
	if err != nil {
		t.Fatal(err)
	}
	thumb := photo
	thumb.Destination = "/photo"
	agenda := nativeui.Attachment{ID: "agenda", Name: "Work & home.md", MediaType: "text/markdown", Size: len(mediaTextFixture), Destination: "/agenda"}
	pdf := nativeui.Attachment{ID: "map", Name: "map.pdf", MediaType: "application/pdf", Size: 42, Destination: "/map"}
	pdfData := fixtures.TwoPagePDF(450, 300)
	if decode != nil {
		pdf.Size = len(pdfData)
	}
	photoFile := nativeui.Attachment{ID: photo.ID, Name: "park.jpg", MediaType: "image/jpeg", Size: len(photo.Data), Destination: "/photo"}
	removed := false
	app, err := nativeui.NewWithExtensions("/", []extension.Definition{media.Definition()},
		nativeui.Route{Path: "/", Screen: func(_ context.Context, req nativeui.Request) (nativeui.Screen, error) {
			list := &nativeui.List{}
			count := 60
			if live {
				list.SearchKey = "query"
				list.Selection = &nativeui.Selection{Key: "picked"}
				count += int(f.version.Load()) - 1
			}
			for i := range count {
				id := strconv.Itoa(i)
				row := nativeui.Row{ID: id, Title: "Note " + id, Destination: "/note/" + id}
				if live {
					row.Destination = ""
				}
				list.Rows = append(list.Rows, row)
			}
			screen := nativeui.Screen{Title: "Notes", List: list}
			if live {
				screen.Live = &nativeui.Live{Version: strconv.Itoa(int(f.version.Load()))}
				screen.Values = req.Values
				block, err := media.Block("files", media.Content{Attachments: []nativeui.Attachment{agenda}})
				screen.Components = []extension.Component{block}
				return screen, err
			}
			return screen, nil
		}, Watch: func(context.Context, nativeui.Request, string) (string, error) {
			f.watches.Add(1)
			return strconv.Itoa(int(f.version.Load())), nil
		}},
		nativeui.Route{Path: "/note/{id}", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			content := media.Content{Attachments: []nativeui.Attachment{pdf}}
			if !removed {
				content.Attachments = append([]nativeui.Attachment{agenda}, content.Attachments...)
			}
			block, err := media.Block("files", content)
			return nativeui.Screen{Title: "Note", Images: []nativeui.Image{thumb}, Components: []extension.Component{block},
				Requires: []nativeui.Requirement{{Capability: nativeui.Capability(media.Name)}},
				Form: &nativeui.Form{Style: "document", Fields: []nativeui.Field{{Key: "body", Label: "Body", Kind: "multiline", Value: "Saved body"}},
					Draft: &nativeui.Draft{Key: "note"}}}, err
		}},
		nativeui.Route{Path: "/agenda", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			block, err := media.Block("files", media.Content{Preview: &nativeui.FilePreview{File: agenda, Caption: "Meeting agenda", PreviewTitle: "Markdown source", Text: mediaTextFixture}})
			return nativeui.Screen{Title: "Attachment", Components: []extension.Component{block}, Actions: []nativeui.Action{{ID: "remove", Label: "Remove", Primary: true}}}, err
		}, Actions: map[string]nativeui.Handle{"remove": func(context.Context, nativeui.Request) (nativeui.Result, error) {
			removed = true
			return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "pop"}}, nil
		}}},
		nativeui.Route{Path: "/map", Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
			preview := &nativeui.FilePreview{File: pdf}
			contract, _ := nativeui.RendererContract(ctx)
			if contract.Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable {
				preview.PDF = &files.Document{Name: pdf.Name, MediaType: pdf.MediaType, Data: pdfData}
			}
			return nativeui.Screen{Title: "Attachment", FilePreview: preview}, nil
		}},
		nativeui.Route{Path: "/photo", Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Attachment", FilePreview: &nativeui.FilePreview{File: photoFile}, Images: []nativeui.Image{photo}}, nil
		}},
	)
	if err != nil {
		t.Fatal(err)
	}
	f.drafts, err = behavior.NewFileDraftStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: f.drafts})
	if err != nil {
		t.Fatal(err)
	}
	binding := App{Name: "Attachment fixture", ID: "dev.example.attachment", Root: app.Root,
		Start: func(string) error { return nil }, Stop: func() error { return nil },
		Command: func(payload string) (string, error) {
			// Count actual protocol opens, outside the screen renderer (which may render again).
			var cmd nativeui.Command
			if err := json.Unmarshal([]byte(payload), &cmd); err != nil {
				return "", err
			}
			if cmd.Kind == "open" && (cmd.Route == "/agenda" || cmd.Route == "/photo" || cmd.Route == "/map") {
				f.opens.Add(1)
			}
			return backend.CommandJSON(t.Context(), payload)
		}}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	w, err := newWindow(binding)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.close)
	w.pdf.decode = decode
	w.controller = nativeframe.NewController(rendererWithPDF(decode), binding, w, w.runner)
	w.update()
	showWindow.Call(w.hwnd, 1) // SW_SHOWNORMAL
	w.controller.Start(t.TempDir())
	pump(t, w)
	return w, f
}

func mediaItemNamed(t *testing.T, p *pane, key string) *mediaControl {
	t.Helper()
	if p.media != nil {
		for _, item := range p.media.items {
			if item.spec.key == key {
				return item
			}
		}
	}
	t.Fatalf("no media control %s", key)
	return nil
}

func mediaKeyDown(t *testing.T, w *window, hwnd, key, flags uintptr) {
	t.Helper()
	msg := message{Window: hwnd, Message: wmKeyDown, WParam: key, LParam: flags | 1}
	if !w.translate(&msg) {
		if handled, _, _ := isDialogMessage.Call(w.hwnd, uintptr(unsafe.Pointer(&msg))); handled == 0 {
			dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

func assertMediaPixel(t *testing.T, w *window, p *pane, item *mediaControl) {
	t.Helper()
	assertMediaPixelColor(t, w, p, item, mediaInk)
}

func assertMediaPixelColor(t *testing.T, w *window, p *pane, item *mediaControl, want color.RGBA) {
	t.Helper()
	// Ask the HWND's paint path to draw into a DIB so another window on
	// the desktop cannot cover the sampled pixels.
	area := clientRect(item.hwnd)
	dc, _, _ := createMemoryDC.Call(0)
	defer deleteDC.Call(dc)
	header := bitmapInfoHeader{width: int32(area.width()), height: -int32(area.height()), planes: 1, bits: 32}
	header.size = uint32(unsafe.Sizeof(header))
	var bits unsafe.Pointer
	bitmap, _, err := createDIB.Call(dc, uintptr(unsafe.Pointer(&header)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 {
		t.Fatal(err)
	}
	defer deleteObject.Call(bitmap)
	old, _, _ := selectObject.Call(dc, bitmap)
	defer selectObject.Call(dc, old)
	if item.button != nil {
		draw := drawItem{ControlType: odtButton, Item: item.hwnd, DC: dc, Rect: area}
		sendPtr(p.media.hwnd, wmDrawItem, uintptr(item.button.id), unsafe.Pointer(&draw))
	} else {
		send(item.hwnd, wmPrintClient, dc, 0)
	}
	gdi32.NewProc("GdiFlush").Call() // Complete drawing before reading the DIB memory.
	x, y := area.width()/2, area.height()/2-w.px(8)
	pixels := unsafe.Slice((*byte)(bits), area.width()*area.height()*4)
	i := (y*area.width() + x) * 4
	got := color.RGBA{R: pixels[i+2], G: pixels[i+1], B: pixels[i], A: 255}
	near := func(channel, want uint8) bool { return int(channel) >= int(want)-4 && int(channel) <= int(want)+4 }
	if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) {
		t.Fatalf("preview pixel %v, want %v", got, want)
	}
}

func TestWindowAttachmentPreviews(t *testing.T) {
	w, fixture := openMediaFixture(t, false)
	list := w.panes[0].list
	selectListRow(list, 32)
	pump(t, w)
	if w.controller.Depth() == 1 {
		w.controller.OpenRow(0, 32)
		pump(t, w)
	}
	p := w.panes[len(w.frame.Panes)-1]
	const topIndex = lvmFirst + 39 // LVM_GETTOPINDEX
	listTop := send(list, topIndex, 0, 0)
	thumb := mediaItemNamed(t, p, "screen/image/park")
	assertMediaPixel(t, w, p, thumb)
	// Click the bottom edge of the thumbnail, outside the image pixels.
	area := clientRect(thumb.hwnd)
	point := uintptr(5 | (area.height()-5)<<16)
	send(thumb.hwnd, 0x0201, 1, point) // WM_LBUTTONDOWN, MK_LBUTTON
	send(thumb.hwnd, 0x0202, 0, point) // WM_LBUTTONUP
	pump(t, w)
	if w.sheet == nil || w.sheet.owner != w || isWindowEnabled(w.hwnd) || fixture.opens.Load() != 1 {
		t.Fatal("the full thumbnail did not open one owned modal preview")
	}
	photo := mediaItemNamed(t, w.sheet.panes[0], "screen/image/park")
	assertMediaPixel(t, w.sheet, w.sheet.panes[0], photo)
	assertPassivePhotoUIA(t, w, photo.hwnd)
	resizeEP(w.sheet, sheetWidthEP, minHeightEP)
	panel := w.sheet.panes[0].media
	setFocus.Call(panel.hwnd)
	mediaKeyDown(t, w.sheet, panel.hwnd, 0x23, 0) // End
	if panel.offset == 0 || panel.offset+panel.height != panel.total {
		t.Fatal("the keyboard did not scroll the passive preview to the end")
	}
	mediaKeyDown(t, w.sheet, focused(), 0x1b, 0) // Escape
	pump(t, w)
	if w.sheet != nil || focused() != thumb.hwnd || !isWindowEnabled(w.hwnd) {
		t.Fatal("Escape did not dismiss the preview and restore thumbnail focus")
	}

	body := control(t, p, "body")
	// Simulate text set by an accessibility client. A multiline WM_SETTEXT
	// does not send an edit notification.
	setText(body, "Unsaved body")
	send(body, 0x00b1, 2, 6) // EM_SETSEL
	before, _ := w.controller.State(p.view.Level)
	agenda := mediaItemNamed(t, p, "component/files/file/agenda")
	pdf := mediaItemNamed(t, p, "component/files/file/map")
	mediaKeyDown(t, w, thumb.hwnd, 0x09, 0) // Tab
	if focused() != agenda.hwnd {
		t.Fatal("Tab did not reach the next card")
	}
	checkControlUIA(t, w, agenda.hwnd, func(el *uiaObject) error {
		return el.check("Work & home.md, "+nativeui.FileDescription("text/markdown", len(mediaTextFixture)), uiaButton, 1)
	})
	mediaKeyDown(t, w, agenda.hwnd, 0x09, 0)
	if focused() != pdf.hwnd || p.media.offset == 0 {
		t.Fatalf("Tab focus %#x, want %#x; media offset %d", focused(), pdf.hwnd, p.media.offset)
	}
	setFocus.Call(agenda.hwnd)
	mediaKeyDown(t, w, agenda.hwnd, 0x0d, 0)     // Enter
	mediaKeyDown(t, w, agenda.hwnd, 0x0d, 1<<30) // held Enter
	send(agenda.hwnd, bmClick, 0, 0)             // duplicate click while opening
	pump(t, w)
	if w.sheet == nil || routeAt(w, p.view.Level+1) != "/agenda" || fixture.opens.Load() != 2 {
		t.Fatal("Enter did not open exactly one text preview")
	}
	text := mediaItemNamed(t, w.sheet.panes[0], "component/files/text")
	assertReadOnlyMediaUIA(t, w, text.hwnd)
	mediaKeyDown(t, w.sheet, text.hwnd, 0x0d, 1<<30) // held Enter after focus moved
	pump(t, w)
	if w.sheet == nil {
		t.Fatal("held Enter activated the sheet's Remove action")
	}
	setFocus.Call(text.hwnd)
	mediaKeyDown(t, w.sheet, text.hwnd, 0x1b, 0)
	pump(t, w)
	after, _ := w.controller.State(p.view.Level)
	draft, found, err := fixture.drafts.Load(t.Context(), "note")
	var start, end uint32
	send(body, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end))) // EM_GETSEL
	if w.sheet != nil || focused() != agenda.hwnd || after.Instance != before.Instance || !after.Dirty || after.Values["body"] != "Unsaved body" ||
		control(t, p, "body") != body || windowText(body) != "Unsaved body" || start != 2 || end != 6 ||
		err != nil || !found || draft.Current["body"] != "Unsaved body" {
		t.Fatalf("preview lost the editor, selection or draft: %+v, selection %d:%d, stored %v, %v", after, start, end, found, err)
	}
	if w.wideNow && (send(list, topIndex, 0, 0) != listTop || !slices.Equal(selectedRows(list), []int{32})) {
		t.Fatal("preview changed the list viewport or selection")
	}
	setFocus.Call(pdf.hwnd)
	assertAndInvokeMediaUIA(t, w, pdf.hwnd, "map.pdf, "+nativeui.FileDescription("application/pdf", 42))
	pump(t, w)
	if w.sheet == nil || fixture.opens.Load() != 3 {
		t.Fatal("UI Automation Invoke did not open the PDF preview")
	}
	notice := mediaItemNamed(t, w.sheet.panes[0], "screen/notice")
	if windowText(notice.hwnd) != "No preview is available for this file." || len(w.sheet.panes[0].media.items) != 2 {
		t.Fatal("the unsupported PDF has no metadata or fallback message")
	}
	mediaKeyDown(t, w.sheet, focused(), 0x1b, 0)
	pump(t, w)
	if focused() != pdf.hwnd {
		t.Fatal("dismissing the PDF did not restore focus")
	}
	setFocus.Call(agenda.hwnd)
	mediaKeyDown(t, w, agenda.hwnd, 0x20, 0) // Space is delivered to the native button.
	send(agenda.hwnd, 0x0101, 0x20, 1)       // WM_KEYUP
	pump(t, w)
	if w.sheet == nil || fixture.opens.Load() != 4 {
		t.Fatal("Space did not open the text preview")
	}
	send(w.sheet.sheetDefault.hwnd, bmClick, 0, 0) // Remove
	pump(t, w)
	if w.sheet != nil || w.mediaItem(agenda.hwnd) != nil || !sameInstance(w, p.view.Level, before) || windowText(body) != "Unsaved body" {
		t.Fatal("attachment removal left a stale control or replaced the dirty editor")
	}
}

func TestWindowAttachmentReturnsToLiveList(t *testing.T) {
	w, fixture := openMediaFixture(t, true)
	p := w.panes[0]
	w.controller.Query(0, "query", "Note")
	pump(t, w)
	w.controller.Select(0, []int{35, 36})
	send(p.list, lvmEnsureVisible, 42, 0)
	const topIndex = lvmFirst + 39 // LVM_GETTOPINDEX
	listTop := send(p.list, topIndex, 0, 0)
	waitFor(t, w, func() bool { return fixture.watches.Load() > 0 })
	card := mediaItemNamed(t, p, "component/files/file/agenda")
	send(card.hwnd, bmClick, 0, 0)
	pump(t, w)
	if w.sheet == nil {
		t.Fatal("live list did not open the attachment sheet")
	}
	fixture.version.Store(2)
	mediaKeyDown(t, w.sheet, focused(), 0x1b, 0)
	waitFor(t, w, func() bool { return send(p.list, lvmGetItemCount, 0, 0) == 61 })
	state, _ := w.controller.State(0)
	if w.sheet != nil || state.Values["query"] != "Note" || windowText(p.search) != "Note" ||
		!slices.Equal(selectedRows(p.list), []int{35, 36}) || send(p.list, topIndex, 0, 0) != listTop ||
		mediaItemNamed(t, p, "component/files/file/agenda").hwnd != card.hwnd || focused() != card.hwnd {
		t.Fatalf("live refresh lost query, selection, scroll, or focus: %+v, top %d (was %d)", state, send(p.list, topIndex, 0, 0), listTop)
	}
}
