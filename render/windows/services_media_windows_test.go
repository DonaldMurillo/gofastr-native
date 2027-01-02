//gofastr:test-reads examples/gallery/gallery/testdata/ocr.png

package windows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/device/deviceinfo"
	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/device/keepawake"
	"github.com/DonaldMurillo/gofastr-native/device/mediacontrols"
	"github.com/DonaldMurillo/gofastr-native/device/network"
	"github.com/DonaldMurillo/gofastr-native/device/ocr"
	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/device/speech"
	"github.com/DonaldMurillo/gofastr-native/examples/gallery/gallerynative"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/media"
	"github.com/DonaldMurillo/gofastr-native/internal/fixtures"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/internal/framefixture"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
	"golang.org/x/sys/windows"
)

func TestWindowServiceActions(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f := framefixture.NewServices(t)
	app := App{Name: "Editor", ID: "dev.example.editor", Start: f.Start, Stop: f.Stop, Root: f.Root, Command: f.Command}
	w, err := newWindow(app)
	mustErr(t, err)
	defer w.destroy()
	if services := w.DesktopServices(); services.ReadClipboard == nil || services.WriteClipboard == nil ||
		services.ReadClipboardImage == nil || services.WriteClipboardImage == nil || services.OpenURL == nil ||
		services.ReadClipboardFiles == nil || services.WriteClipboardFiles == nil ||
		services.KeepAwake == nil || services.ReadDeviceInfo == nil || services.ReadDeviceBattery == nil || services.ReadDeviceLocale == nil {
		t.Fatal("the Win32 window did not install the desktop services")
	}
	var writes, urls []string
	var reads int
	const sample = "clipboard sample"
	var shares []sharing.Request
	w.services = nativeframe.DesktopServices{
		ReadClipboard: func() nativeui.ServiceResult {
			reads++
			return nativeui.ServiceResult{Status: nativeui.EffectCompleted, Clipboard: &sharing.ClipboardResult{Text: sample}, Message: "Read text from the clipboard."}
		},
		WriteClipboard: func(text string) bool { writes = append(writes, text); return true },
		OpenURL:        func(url string) bool { urls = append(urls, url); return false },
		ShareText: func(title, text string, answer func(nativeui.EffectStatus)) {
			shares = append(shares, sharing.Request{Title: title, Text: text})
			answer(nativeui.EffectCancelled)
		},
	}
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)
	defer func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	initial, _ := w.controller.State(0)
	p := w.panes[0]
	body := control(t, p, "body")
	const draft = "draft café 🎵"
	setText(body, draft)
	click(w, w.hwnd, p.primary)
	pump(t, w)
	if !slices.Equal(writes, []string{draft}) || windowText(w.status) != "Copied to the clipboard." {
		t.Fatalf("clipboard writes %q, status %q", writes, windowText(w.status))
	}
	mustErrIf(t, len(p.commands) != 3 || p.commands[0].action != "open" || p.commands[1].action != "read" || p.commands[2].action != "share",
		"the Open Link, Read Clipboard or Share text action is missing")
	click(w, w.hwnd, p.commands[0])
	pump(t, w)
	if !slices.Equal(urls, []string{"https://example.org/help"}) || windowText(w.status) != "Could not hand off the link." || len(f.Calls) != 2 ||
		f.Calls[0].Outcome.Status != nativeui.EffectCompleted || f.Calls[1].Outcome.Status != nativeui.EffectFailed {
		t.Fatalf("URLs %q, status %q, continuations %+v", urls, windowText(w.status), f.Calls)
	}
	mustErrIf(t, reads != 0, "another action read the clipboard")
	click(w, w.hwnd, p.commands[1])
	pump(t, w)
	mustErrIf(t, reads != 1 || len(f.Calls) != 3 || f.Calls[2].Outcome.Clipboard == nil ||
		f.Calls[2].Outcome.Clipboard.Text != sample || windowText(w.status) != "Read text from the clipboard.",
		"the clipboard read did not settle through the Win32 window")
	click(w, w.hwnd, p.commands[2])
	pump(t, w)
	if len(shares) != 1 || shares[0].Title != "Editor text" || shares[0].Text != draft || len(f.Calls) != 4 ||
		f.Calls[3].Outcome.Status != nativeui.EffectCancelled || windowText(w.status) != "Sharing cancelled." {
		t.Fatalf("shares %+v, status %q, continuations %d", shares, windowText(w.status), len(f.Calls))
	}
	state, _ := w.controller.State(0)
	if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft || control(t, p, "body") != body || windowText(body) != draft {
		t.Fatalf("editor after services: %+v, text %q", state, windowText(body))
	}
}

func TestWindowKeepAwakeAndDeviceInfo(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var outcomes []nativeui.ServiceResult
	var rt *nativeui.Runtime
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title: "Device", Text: "Windows device services",
				Actions: []nativeui.Action{
					{ID: "info", Label: "Info", Primary: true},
					{ID: "battery", Label: "Battery"},
					{ID: "locale", Label: "Locale"},
					{ID: "awake", Label: "Keep awake"},
					{ID: "sleep", Label: "Allow sleep"},
				},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"info": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadInfo}}}, nil
			},
			"battery": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadBattery}}}, nil
			},
			"locale": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", DeviceInfo: &deviceinfo.Request{Operation: deviceinfo.ReadLocale}}}, nil
			},
			"awake": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", KeepAwake: &keepawake.Request{Enabled: true}}}, nil
			},
			"sleep": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "device", KeepAwake: &keepawake.Request{Enabled: false}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{"device": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
			outcomes = append(outcomes, outcome)
			return nativeui.Result{Announcement: outcome.Message}, nil
		}},
	})
	mustErr(t, err)
	app := App{
		Name: "Device", ID: "dev.example.device",
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{})
			return err
		},
		Stop:    func() error { return nil },
		Root:    func() string { return uiApp.Root() },
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	w, err := newWindow(app)
	mustErr(t, err)
	var awakeCalls []bool
	realKeepAwake := w.services.KeepAwake
	w.services.KeepAwake = func(enabled bool) bool {
		awakeCalls = append(awakeCalls, enabled)
		return realKeepAwake(enabled)
	}
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)
	for _, action := range []string{"info", "battery", "locale", "awake"} {
		w.controller.Action(0, action)
		pump(t, w)
	}
	mustErrIf(t, len(outcomes) != 4, "outcomes = %d, want 4", len(outcomes))
	mustErrIf(t, outcomes[0].Status != nativeui.EffectCompleted || outcomes[0].DeviceInfo.Info.Platform != "windows" ||
		outcomes[1].Status != nativeui.EffectCompleted || outcomes[1].DeviceInfo.Battery == nil ||
		outcomes[2].Status != nativeui.EffectCompleted || outcomes[2].DeviceInfo.Locale == nil || outcomes[3].Status != nativeui.EffectCompleted,
		"unexpected Win32 outcomes: %+v", outcomes)
	mustErrIf(t, !slices.Equal(awakeCalls, []bool{true}), "keep-awake calls before close = %v", awakeCalls)
	w.close()
	mustErrIf(t, !slices.Equal(awakeCalls, []bool{true, false}), "keep-awake calls after close = %v", awakeCalls)
}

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
	mustErr(t, png.Encode(&encoded, source))
	photo, err := nativeui.NewImage("park", "A green park", encoded.Bytes(), 380)
	mustErr(t, err)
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
	mustErr(t, err)
	f.drafts, err = behavior.NewFileDraftStore(t.TempDir())
	mustErr(t, err)
	backend, err := nativeui.NewRuntime(app, nativeui.RuntimeOptions{Drafts: f.drafts})
	mustErr(t, err)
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
	mustErr(t, err)
	t.Cleanup(w.close)
	w.pdf.decode = decode
	w.controller = nativeframe.NewController(rendererWithPDF(decode), binding, w, w.runner)
	w.update()
	showWindow.Call(w.hwnd, 1)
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
	gdi32.NewProc("GdiFlush").Call()
	x, y := area.width()/2, area.height()/2-w.px(8)
	pixels := unsafe.Slice((*byte)(bits), area.width()*area.height()*4)
	i := (y*area.width() + x) * 4
	got := color.RGBA{R: pixels[i+2], G: pixels[i+1], B: pixels[i], A: 255}
	near := func(channel, want uint8) bool { return int(channel) >= int(want)-4 && int(channel) <= int(want)+4 }
	mustErrIf(t, !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B), "preview pixel %v, want %v", got, want)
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
	area := clientRect(thumb.hwnd)
	point := uintptr(5 | (area.height()-5)<<16)
	send(thumb.hwnd, 0x0201, 1, point)
	send(thumb.hwnd, 0x0202, 0, point)
	pump(t, w)
	mustErrIf(t, w.sheet == nil || w.sheet.owner != w || isWindowEnabled(w.hwnd) || fixture.opens.Load() != 1, "the full thumbnail did not open one owned modal preview")
	photo := mediaItemNamed(t, w.sheet.panes[0], "screen/image/park")
	assertMediaPixel(t, w.sheet, w.sheet.panes[0], photo)
	assertPassivePhotoUIA(t, w, photo.hwnd)
	resizeEP(w.sheet, sheetWidthEP, minHeightEP)
	panel := w.sheet.panes[0].media
	setFocus.Call(panel.hwnd)
	mediaKeyDown(t, w.sheet, panel.hwnd, 0x23, 0)
	mustErrIf(t, panel.offset == 0 || panel.offset+panel.height != panel.total, "the keyboard did not scroll the passive preview to the end")
	mediaKeyDown(t, w.sheet, focused(), 0x1b, 0)
	pump(t, w)
	mustErrIf(t, w.sheet != nil || focused() != thumb.hwnd || !isWindowEnabled(w.hwnd), "Escape did not dismiss the preview and restore thumbnail focus")
	body := control(t, p, "body")
	setText(body, "Unsaved body")
	send(body, 0x00b1, 2, 6)
	before, _ := w.controller.State(p.view.Level)
	agenda := mediaItemNamed(t, p, "component/files/file/agenda")
	pdf := mediaItemNamed(t, p, "component/files/file/map")
	mediaKeyDown(t, w, thumb.hwnd, 0x09, 0)
	mustErrIf(t, focused() != agenda.hwnd, "Tab did not reach the next card")
	checkControlUIA(t, w, agenda.hwnd, func(el *uiaObject) error {
		return el.check("Work & home.md, "+nativeui.FileDescription("text/markdown", len(mediaTextFixture)), uiaButton, 1)
	})
	mediaKeyDown(t, w, agenda.hwnd, 0x09, 0)
	if focused() != pdf.hwnd || p.media.offset == 0 {
		t.Fatalf("Tab focus %#x, want %#x; media offset %d", focused(), pdf.hwnd, p.media.offset)
	}
	setFocus.Call(agenda.hwnd)
	mediaKeyDown(t, w, agenda.hwnd, 0x0d, 0)
	mediaKeyDown(t, w, agenda.hwnd, 0x0d, 1<<30)
	send(agenda.hwnd, bmClick, 0, 0)
	pump(t, w)
	mustErrIf(t, w.sheet == nil || routeAt(w, p.view.Level+1) != "/agenda" || fixture.opens.Load() != 2, "Enter did not open exactly one text preview")
	text := mediaItemNamed(t, w.sheet.panes[0], "component/files/text")
	assertReadOnlyMediaUIA(t, w, text.hwnd)
	mediaKeyDown(t, w.sheet, text.hwnd, 0x0d, 1<<30)
	pump(t, w)
	mustErrIf(t, w.sheet == nil, "held Enter activated the sheet's Remove action")
	setFocus.Call(text.hwnd)
	mediaKeyDown(t, w.sheet, text.hwnd, 0x1b, 0)
	pump(t, w)
	after, _ := w.controller.State(p.view.Level)
	draft, found, err := fixture.drafts.Load(t.Context(), "note")
	var start, end uint32
	send(body, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end)))
	mustErrIf(t, w.sheet != nil || focused() != agenda.hwnd || after.Instance != before.Instance || !after.Dirty || after.Values["body"] != "Unsaved body" ||
		control(t, p, "body") != body || windowText(body) != "Unsaved body" || start != 2 || end != 6 || err != nil || !found || draft.Current["body"] != "Unsaved body",
		"preview lost the editor, selection or draft: %+v, selection %d:%d, stored %v, %v", after, start, end, found, err)
	mustErrIf(t, w.wideNow && (send(list, topIndex, 0, 0) != listTop || !slices.Equal(selectedRows(list), []int{32})), "preview changed the list viewport or selection")
	setFocus.Call(pdf.hwnd)
	assertAndInvokeMediaUIA(t, w, pdf.hwnd, "map.pdf, "+nativeui.FileDescription("application/pdf", 42))
	pump(t, w)
	mustErrIf(t, w.sheet == nil || fixture.opens.Load() != 3, "UI Automation Invoke did not open the PDF preview")
	notice := mediaItemNamed(t, w.sheet.panes[0], "screen/notice")
	mustErrIf(t, windowText(notice.hwnd) != "No preview is available for this file." || len(w.sheet.panes[0].media.items) != 2,
		"the unsupported PDF has no metadata or fallback message")
	mediaKeyDown(t, w.sheet, focused(), 0x1b, 0)
	pump(t, w)
	mustErrIf(t, focused() != pdf.hwnd, "dismissing the PDF did not restore focus")
	setFocus.Call(agenda.hwnd)
	mediaKeyDown(t, w, agenda.hwnd, 0x20, 0)
	send(agenda.hwnd, 0x0101, 0x20, 1)
	pump(t, w)
	mustErrIf(t, w.sheet == nil || fixture.opens.Load() != 4, "Space did not open the text preview")
	send(w.sheet.sheetDefault.hwnd, bmClick, 0, 0)
	pump(t, w)
	mustErrIf(t, w.sheet != nil || w.mediaItem(agenda.hwnd) != nil || !sameInstance(w, p.view.Level, before) || windowText(body) != "Unsaved body",
		"attachment removal left a stale control or replaced the dirty editor")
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
	mustErrIf(t, w.sheet == nil, "live list did not open the attachment sheet")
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

type win32MediaBackend struct {
	mu       sync.Mutex
	sessions map[uintptr]*win32MediaSession
}

type win32MediaSession struct {
	mu       sync.Mutex
	hwnd     uintptr
	applied  []mediacontrols.Request
	clears   int
	onButton func(mediacontrols.Action)
	onSeek   func(int64)
}

func (b *win32MediaBackend) Bind(hwnd uintptr, onButton func(mediacontrols.Action), onSeek func(int64)) (winhost.MediaControlsSession, nativeui.EffectStatus) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = make(map[uintptr]*win32MediaSession)
	}
	s := &win32MediaSession{hwnd: hwnd, onButton: onButton, onSeek: onSeek}
	b.sessions[hwnd] = s
	return s, ""
}

func (s *win32MediaSession) Apply(request mediacontrols.Request) nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applied = append(s.applied, request)
	return nativeui.EffectCompleted
}

func (s *win32MediaSession) Clear() nativeui.EffectStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears++
	return nativeui.EffectCompleted
}

type observedMediaControls struct {
	*winhost.MediaControls
	observing atomic.Bool
}

func (o *observedMediaControls) Observe(handler func(mediacontrols.ControlEvent)) {
	o.MediaControls.Observe(handler)
	o.observing.Store(handler != nil)
}

func TestWindowMediaControlsEndToEndAndSecondaryIsolation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	events := new(nativeui.AppEvents)
	t.Cleanup(events.Close)
	published := make(chan *nativeui.MediaControlsPublication, 4)
	playing := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "Win32 Track",
		Artist:         "Win32 Artist",
		State:          mediacontrols.StatePlaying,
		PositionMillis: 1000,
		DurationMillis: 60000,
		PlaybackRate:   1.0,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPause, mediacontrols.ActionSeek},
	}
	secondaryPlaying := mediacontrols.Request{
		Operation:      mediacontrols.Publish,
		Title:          "Secondary Track",
		State:          mediacontrols.StatePaused,
		AllowedActions: []mediacontrols.Action{mediacontrols.ActionPlay},
	}
	uiApp, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Player",
				Text:    "Win32 media controls",
				Actions: []nativeui.Action{{ID: "play", Label: "Play", Primary: true}, {ID: "clear", Label: "Clear"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"play": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &playing}}, nil
			},
			"clear": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &mediacontrols.Request{Operation: mediacontrols.Clear}}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"media": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				if outcome.MediaControls != nil {
					published <- outcome.MediaControls
				}
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	}, nativeui.Route{
		Path: "/secondary",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Secondary",
				Text:    "Second window",
				Actions: []nativeui.Action{{ID: "play", Label: "Play Secondary", Primary: true}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"play": func(context.Context, nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{ID: "media", MediaControls: &secondaryPlaying}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"media": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				return nativeui.Result{Announcement: outcome.Message}, nil
			},
		},
	})
	mustErr(t, err)
	var rt *nativeui.Runtime
	app := App{
		Name: "Player",
		ID:   "dev.example.player",
		Root: uiApp.Root,
		Stop: func() error { return nil },
		Start: func(string) error {
			var err error
			rt, err = nativeui.NewRuntime(uiApp, nativeui.RuntimeOptions{Events: events})
			return err
		},
		Command: func(payload string) (string, error) { return rt.CommandJSON(context.Background(), payload) },
	}
	w, err := newWindow(app)
	mustErr(t, err)
	defer w.destroy()
	mustErrIf(t, winhost.MediaControlsAvailable() && w.DesktopServices().MediaControls == nil, "Win32 window did not install MediaControls service")
	backend := &win32MediaBackend{}
	primaryMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner: func(use func(uintptr)) {
			if w.closing {
				use(0)
				return
			}
			use(w.hwnd)
		},
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	observedMC := &observedMediaControls{MediaControls: primaryMC}
	w.mediaControls = primaryMC
	w.services.MediaControls = observedMC
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)
	defer func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	controlsCh, cancelSub := events.SubscribeMediaControls()
	defer cancelSub()
	click(w, w.hwnd, w.panes[0].primary)
	pump(t, w)
	var pub *nativeui.MediaControlsPublication
	select {
	case pub = <-published:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for publication handle")
	}
	backend.mu.Lock()
	primarySession := backend.sessions[w.hwnd]
	backend.mu.Unlock()
	mustErrIf(t, primarySession == nil || len(primarySession.applied) != 1 || primarySession.applied[0].Title != "Win32 Track", "primary SMTC session = %+v", primarySession)
	pumpSpeechUntil(t, w, func() bool { return observedMC.observing.Load() })
	primarySession.onButton(mediacontrols.ActionPause)
	select {
	case ev := <-controlsCh:
		if ev.Command != mediacontrols.ActionPause {
			t.Fatalf("command = %q, want pause", ev.Command)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pause event")
	}
	primarySession.onSeek(25_000 * 10_000)
	select {
	case ev := <-controlsCh:
		if ev.Command != mediacontrols.ActionSeek || ev.SeekPositionMillis != 25000 {
			t.Fatalf("seek event = %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for seek event")
	}
	paused := playing
	paused.State = mediacontrols.StatePaused
	paused.PlaybackRate = 0
	paused.PositionMillis = 25000
	paused.AllowedActions = []mediacontrols.Action{mediacontrols.ActionPlay}
	updateDone := make(chan nativeui.ServiceResult, 1)
	go func() {
		res, err := pub.Update(context.Background(), paused)
		if err != nil {
			t.Error(err)
		}
		updateDone <- res
	}()
	pumpSpeechUntil(t, w, func() bool {
		select {
		case res := <-updateDone:
			if res.Status != nativeui.EffectCompleted {
				t.Errorf("update status = %+v", res)
			}
			return true
		default:
			return false
		}
	})
	primarySession.mu.Lock()
	primaryApplied := len(primarySession.applied)
	primaryClears := primarySession.clears
	primarySession.mu.Unlock()
	mustErrIf(t, primaryApplied != 2 || primaryClears != 0, "primary applied=%d clears=%d, want 2, 0", primaryApplied, primaryClears)
	instance, err := initWindowClass()
	mustErr(t, err)
	sec, err := newTopLevel(app, nil, instance, w.hwnd)
	mustErr(t, err)
	secMC := winhost.NewMediaControls(winhost.MediaControlsOptions{
		WithOwner: func(use func(uintptr)) {
			if sec.closing {
				use(0)
				return
			}
			use(sec.hwnd)
		},
		RunOnThread: func(fn func()) { fn() },
		Backend:     backend,
	})
	sec.mediaControls = secMC
	sec.services = nativeframe.DesktopServices{MediaControls: secMC}
	sec.controller = nativeframe.NewController(renderer, app, sec, sec.runner)
	ready := false
	sec.controller.Connect("/secondary", func(connectErr error) {
		if connectErr != nil {
			t.Error(connectErr)
		}
		ready = true
	})
	pumpSpeechUntil(t, sec, func() bool { return ready })
	click(sec, sec.hwnd, sec.panes[0].primary)
	pump(t, sec)
	backend.mu.Lock()
	secSession := backend.sessions[sec.hwnd]
	backend.mu.Unlock()
	mustErrIf(t, secSession == nil || len(secSession.applied) != 1 || secSession.applied[0].Title != "Secondary Track", "secondary SMTC session = %+v", secSession)
	sec.close()
	secSession.mu.Lock()
	secClears := secSession.clears
	secSession.mu.Unlock()
	primarySession.mu.Lock()
	primaryClearsAfterSec := primarySession.clears
	primarySession.mu.Unlock()
	mustErrIf(t, secClears != 1 || primaryClearsAfterSec != 0, "secondary clears=%d primary clears=%d, want 1, 0", secClears, primaryClearsAfterSec)
	mustErr(t, w.controller.Shutdown())
	primarySession.mu.Lock()
	primaryFinalClears := primarySession.clears
	primarySession.mu.Unlock()
	mustErrIf(t, primaryFinalClears != 1, "primary clears after shutdown = %d, want 1", primaryFinalClears)
}

type uiaObject struct{ vtable *[58]uintptr }

const (
	uiaRelease     = 2
	uiaFromHandle  = 6
	uiaPattern     = 16
	uiaControlType = 21
	uiaName        = 23
	uiaFocusable   = 27
	uiaInvoke      = 3
	uiaValue       = 4
	uiaReadOnly    = 5
	uiaInvokeID    = 10000
	uiaValueID     = 10002
	uiaButton      = 50000
	uiaEdit        = 50004
	uiaImage       = 50006
)

var freeBSTR = windows.NewLazySystemDLL("oleaut32.dll").NewProc("SysFreeString")

//go:uintptrescapes
func (object *uiaObject) call(method int, args ...uintptr) error {
	result := syscallN(object.vtable[method], append([]uintptr{uintptr(unsafe.Pointer(object))}, args...)...)
	if method != uiaRelease && int32(result) < 0 {
		return fmt.Errorf("UI Automation method %d returned %#08x", method, uint32(result))
	}
	return nil
}

func (object *uiaObject) string(method int) (string, error) {
	var value *uint16
	if err := object.call(method, uintptr(unsafe.Pointer(&value))); err != nil {
		return "", err
	}
	defer freeBSTR.Call(uintptr(unsafe.Pointer(value)))
	return windows.UTF16PtrToString(value), nil
}

func (object *uiaObject) number(method int) (int32, error) {
	var value int32
	err := object.call(method, uintptr(unsafe.Pointer(&value)))
	return value, err
}

func (object *uiaObject) check(name string, kind, focusable int32) error {
	gotName, err := object.string(uiaName)
	if err != nil {
		return err
	}
	gotKind, err := object.number(uiaControlType)
	if err != nil {
		return err
	}
	gotFocusable, err := object.number(uiaFocusable)
	if err != nil {
		return err
	}
	if gotName != name || gotKind != kind || gotFocusable != focusable {
		return fmt.Errorf("UI Automation reported name %q, type %d, focusable %d. Want %q, %d, %d", gotName, gotKind, gotFocusable, name, kind, focusable)
	}
	return nil
}

func (object *uiaObject) pattern(id uintptr) (*uiaObject, error) {
	var pattern *uiaObject
	err := object.call(uiaPattern, id, uintptr(unsafe.Pointer(&pattern)))
	if err == nil && pattern == nil {
		err = fmt.Errorf("UI Automation pattern %d is missing", id)
	}
	return pattern, err
}

func checkControlUIA(t *testing.T, w *window, hwnd uintptr, check func(*uiaObject) error) {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		hr, _, _ := coInitializeEx.Call(0, 0)
		if int32(hr) < 0 {
			result <- fmt.Errorf("initialize UI Automation client: %#08x", uint32(hr))
			return
		}
		defer coUninitialize.Call()
		clsid, _ := windows.GUIDFromString("{ff48dba4-60ef-4201-aa87-54103eef594e}")
		iid, _ := windows.GUIDFromString("{30cbe57d-d9d0-452a-ab13-7ac5ac4825ee}")
		var client *uiaObject
		hr, _, _ = coCreateInstance.Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&client)))
		if int32(hr) < 0 {
			result <- fmt.Errorf("create UI Automation client: %#08x", uint32(hr))
			return
		}
		defer client.call(uiaRelease)
		var element *uiaObject
		if err := client.call(uiaFromHandle, hwnd, uintptr(unsafe.Pointer(&element))); err != nil {
			result <- err
			return
		}
		defer element.call(uiaRelease)
		result <- check(element)
	}()
	var failure error
	waitFor(t, w, func() bool {
		select {
		case failure = <-result:
			return true
		default:
			return false
		}
	})
	mustErr(t, failure)
}

func assertPassivePhotoUIA(t *testing.T, w *window, hwnd uintptr) {
	t.Helper()
	checkControlUIA(t, w, hwnd, func(el *uiaObject) error { return el.check("A green park", uiaImage, 0) })
}

func assertReadOnlyMediaUIA(t *testing.T, w *window, hwnd uintptr) {
	t.Helper()
	checkControlUIA(t, w, hwnd, func(el *uiaObject) error {
		if err := el.check("Markdown source", uiaEdit, 1); err != nil {
			return err
		}
		value, err := el.pattern(uiaValueID)
		if err != nil {
			return err
		}
		defer value.call(uiaRelease)
		readOnly, err := value.number(uiaReadOnly)
		if err != nil {
			return err
		}
		text, err := value.string(uiaValue)
		if err != nil {
			return err
		}
		if readOnly == 0 || text != "# Agenda\r\n<em>Plain text</em>" {
			return fmt.Errorf("UI Automation reported read-only %d and text %q", readOnly, text)
		}
		return nil
	})
}

func assertAndInvokeMediaUIA(t *testing.T, w *window, hwnd uintptr, name string) {
	t.Helper()
	checkControlUIA(t, w, hwnd, func(el *uiaObject) error {
		if err := el.check(name, uiaButton, 1); err != nil {
			return err
		}
		invoke, err := el.pattern(uiaInvokeID)
		if err != nil {
			return err
		}
		defer invoke.call(uiaRelease)
		return invoke.call(uiaInvoke)
	})
}

func pumpWait(t *testing.T, w *window, timeout time.Duration, msg string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		var msgWin message
		for {
			got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msgWin)), 0, 0, 0, 1)
			if got == 0 {
				break
			}
			if !w.translate(&msgWin) {
				translateMessage.Call(uintptr(unsafe.Pointer(&msgWin)))
				dispatchMessage.Call(uintptr(unsafe.Pointer(&msgWin)))
			}
		}
		if ready() {
			return
		}
		mustErrIf(t, time.Now().After(deadline), "%s", msg)
		time.Sleep(5 * time.Millisecond)
	}
}

func pumpUntil(t *testing.T, w *window, ready func() bool) {
	t.Helper()
	pumpWait(t, w, 5*time.Second, "condition never became true while pumping window messages", ready)
}

func TestWindowNetworkStatus(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	f := framefixture.NewNetwork(t)
	var hello *nativeui.Hello
	app := App{
		Name:  "Network",
		ID:    "dev.example.network",
		Start: f.Start,
		Stop:  f.Stop,
		Root:  f.Root,
		Command: func(payload string) (string, error) {
			var command nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &command))
			if command.Kind == "hello" {
				hello = command.Hello
			}
			return f.Command(payload)
		},
	}
	w, err := newWindow(app)
	mustErr(t, err)
	destroyed := false
	defer func() {
		if !destroyed {
			w.destroy()
		}
	}()
	if installed := w.DesktopServices().NetworkStatus != nil; installed != winhost.NetworkStatusAvailable() {
		t.Fatalf("Win32 NetworkStatus installed=%v, available=%v", installed, winhost.NetworkStatusAvailable())
	}
	var pending []func(network.Result, error)
	w.services = nativeframe.DesktopServices{NetworkStatus: func(answer func(network.Result, error)) { pending = append(pending, answer) }}
	w.controller = nativeframe.NewController(renderer, app, w, w.runner)
	w.controller.Start(t.TempDir())
	pump(t, w)
	mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityNetwork] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityNetwork], []string{network.Status}),
		"unexpected hello: %+v", hello)
	mustErrIf(t, len(pending) != 0, "opening the Win32 window queried network status")
	initial, _ := w.controller.State(0)
	p := w.panes[0]
	body := control(t, p, "body")
	const draft = "win32 network draft"
	setText(body, draft)
	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 1 })
	mustErrIf(t, !w.controller.Busy(), "expected controller to remain busy while network snapshot is pending")
	want := network.Result{Connected: true, Transport: "ethernet", Validated: true}
	w.post(func() { pending[0](want, nil) })
	pump(t, w)
	if w.controller.Busy() || len(f.Calls) != 1 || windowText(w.status) != "Connected to a network." || f.Calls[0].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[0].Outcome.Network == nil || *f.Calls[0].Outcome.Network != want {
		t.Fatalf("connected outcome=%+v status=%q busy=%v", f.Calls, windowText(w.status), w.controller.Busy())
	}
	state, _ := w.controller.State(0)
	if state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft || control(t, p, "body") != body || windowText(body) != draft {
		t.Fatalf("editor after connected snapshot: %+v, text %q", state, windowText(body))
	}
	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 2 })
	w.post(func() { pending[1](network.Result{Transport: "none"}, nil) })
	pump(t, w)
	if len(f.Calls) != 2 || windowText(w.status) != "No network connection." || f.Calls[1].Outcome.Status != nativeui.EffectCompleted ||
		f.Calls[1].Outcome.Network == nil || *f.Calls[1].Outcome.Network != (network.Result{Transport: "none"}) {
		t.Fatalf("disconnected outcome=%+v status=%q", f.Calls, windowText(w.status))
	}
	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 3 })
	w.post(func() { pending[2](network.Result{}, errors.New("timeout")) })
	pump(t, w)
	if len(f.Calls) != 3 || windowText(w.status) != "Could not read the network status." || f.Calls[2].Outcome.Status != nativeui.EffectFailed || f.Calls[2].Outcome.Network != nil {
		t.Fatalf("failed outcome=%+v status=%q", f.Calls, windowText(w.status))
	}
	click(w, w.hwnd, p.primary)
	pumpUntil(t, w, func() bool { return len(pending) == 4 })
	w.closing = true
	mustErr(t, w.controller.Shutdown())
	w.destroy()
	destroyed = true
	w.post(func() { pending[3](want, nil) })
	w.drain()
	mustErrIf(t, len(f.Calls) != 3, "late snapshot after window close ran continuation: %d", len(f.Calls))
}

func pumpOCRUntil(t *testing.T, w *window, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var msg message
		for {
			got, _, _ := peekMessage.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, 1)
			if got == 0 {
				break
			}
			target := w
			if w.sheet != nil {
				target = w.sheet
			}
			if !target.translate(&msg) {
				translateMessage.Call(uintptr(unsafe.Pointer(&msg)))
				dispatchMessage.Call(uintptr(unsafe.Pointer(&msg)))
			}
		}
		if done() {
			return
		}
		mustErrIf(t, time.Now().After(deadline), "condition did not settle")
		time.Sleep(5 * time.Millisecond)
	}
}

func editSelection(edit uintptr) (uint32, uint32) {
	var start, end uint32
	send(edit, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end)))
	return start, end
}

func TestMultiWindowCloseDuringOCR(t *testing.T) {
	sample, err := os.ReadFile("../../examples/gallery/gallery/testdata/ocr.png")
	mustErr(t, err)
	for _, name := range []string{"secondary", "primary"} {
		for _, recognizing := range []bool{true, false} {
			mode := "busy command"
			if recognizing {
				mode = "OCR"
			}
			t.Run(name+"/"+mode, func(t *testing.T) {
				var outcomes []nativeui.EffectStatus
				appDef, err := nativeui.New("/", nativeui.Route{
					Path: "/",
					Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
						return nativeui.Screen{
							Title: "Editor",
							Form: &nativeui.Form{Fields: []nativeui.Field{
								{Key: "body", Kind: "text", Label: "Text", Value: "saved"},
							}},
							Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text"}},
						}, nil
					},
					Actions: map[string]nativeui.Handle{
						ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
							doc := files.Document{Name: "sample.png", MediaType: "image/png", Data: sample}
							return nativeui.Result{Service: &nativeui.ServiceRequest{
								ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc},
							}}, nil
						},
					},
					Services: map[string]nativeui.ServiceRespond{
						ocr.Recognize: func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
							outcomes = append(outcomes, outcome.Status)
							return nativeui.Result{}, nil
						},
					},
				})
				mustErr(t, err)
				rt, err := nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{})
				mustErr(t, err)
				app := App{Name: "Editor", Root: appDef.Root, Start: func(string) error { return nil }, Stop: func() error { return nil },
					Command: func(payload string) (string, error) { return rt.CommandJSON(t.Context(), payload) },
				}
				main, second := &window{app: app}, &window{app: app}
				windows := &appWindows{main: main, secondary: second}
				target := second
				if name == "primary" {
					target = main
				}
				started := make(chan context.Context, 1)
				posted := make(chan func(), 1)
				workerLifetime, stopWorker := context.WithCancel(t.Context())
				t.Cleanup(func() {
					stopWorker()
					target.ocrWorkers.Wait()
				})
				prompts := 0
				holdReply := false
				for _, w := range []*window{main, second} {
					w.appWindows = windows
					surface := &portableOCRSurface{t: t}
					if w == target {
						surface.ask = func(nativeframe.LeavePrompt) string {
							prompts++
							mustErrLogIf(t, !slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled}), "draft prompt preceded OCR cancellation: %v", outcomes)
							return ""
						}
						surface.services.RecognizeText = ocrService(func() bool { return true }, workerLifetime, &w.ocrWorkers,
							func(apply func()) { posted <- apply },
							func(ctx context.Context, _ ocr.Request) (ocr.Result, error) {
								started <- ctx
								<-ctx.Done()
								return ocr.Result{}, ctx.Err()
							})
					}
					w.controller = nativeframe.NewController(renderer, app, surface, func(work func() func()) {
						apply := work()
						if w != target || !holdReply {
							apply()
						}
					})
					t.Cleanup(func() {
						if err := w.controller.Shutdown(); err != nil {
							t.Error(err)
						}
					})
				}
				main.controller.Start(t.TempDir())
				second.controller.Connect("/", func(err error) { mustErr(t, err) })
				mustErrIf(t, !main.controller.Started() || !second.controller.Started(), "controllers did not start")
				if recognizing {
					target.controller.Edit(0, "body", "unsaved draft")
				}
				holdReply = !recognizing
				target.controller.Action(0, ocr.Recognize)
				if !target.controller.Busy() || target.controller.RecognizingText() != recognizing {
					t.Fatalf("before close: busy=%t recognizing=%t", target.controller.Busy(), target.controller.RecognizingText())
				}
				var workerCtx context.Context
				if recognizing {
					select {
					case workerCtx = <-started:
					case <-time.After(5 * time.Second):
						t.Fatal("OCR worker did not start")
					}
				}
				target.requestClose()
				if !recognizing {
					mustErrIf(t, main.closing || second.closing || windows.quitting || prompts != 0, "close advanced while a command was busy")
					return
				}
				if !errors.Is(workerCtx.Err(), context.Canceled) || target.controller.RecognizingText() {
					t.Fatalf("close left OCR running: worker error=%v recognizing=%t", workerCtx.Err(), target.controller.RecognizingText())
				}
				(<-posted)()
				state, ok := target.controller.State(0)
				if prompts != 1 || target.closing || target.checkingClose || windows.quitting ||
					second.closing != (target == main) || !ok || !state.Dirty || state.Values["body"] != "unsaved draft" ||
					!slices.Equal(outcomes, []nativeui.EffectStatus{nativeui.EffectCancelled}) {
					t.Fatalf("close after OCR: prompts=%d primary closed=%t secondary closed=%t quitting=%t outcomes=%v state=%+v",
						prompts, main.closing, second.closing, windows.quitting, outcomes, state)
				}
			})
		}
	}
}

func TestWindowOCRControlled(t *testing.T) {
	sample, err := os.ReadFile("../../examples/gallery/gallery/testdata/ocr.png")
	mustErr(t, err)
	t.Run("unavailable", func(t *testing.T) {
		usePrivateTestDesktop(t)
		var hello *nativeui.Hello
		var contract nativeui.Contract
		appDef, err := nativeui.New("/", nativeui.Route{
			Path: "/",
			Screen: func(ctx context.Context, _ nativeui.Request) (nativeui.Screen, error) {
				contract, _ = nativeui.RendererContract(ctx)
				screen := nativeui.Screen{Title: "OCR", Text: "Sample"}
				if contract.OperationSupport(nativeui.CapabilityOCR, ocr.Recognize) == nativeui.SupportAvailable {
					screen.Actions = []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}}
				}
				return screen, nil
			},
		})
		mustErr(t, err)
		var rt *nativeui.Runtime
		app := App{
			Name: "OCR", ID: "dev.example.ocr", Root: appDef.Root, Stop: func() error { return nil },
			Start: func(string) error {
				var err error
				rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{})
				return err
			},
			Command: func(payload string) (string, error) {
				var cmd nativeui.Command
				if err := json.Unmarshal([]byte(payload), &cmd); err == nil && cmd.Kind == "hello" {
					hello = cmd.Hello
				}
				return rt.CommandJSON(t.Context(), payload)
			},
		}
		w := newStreamWindow(t, app)
		if installed := w.services.RecognizeText != nil; installed != winhost.OCRAvailable() {
			t.Fatalf("OCR service installed = %t, want winhost.OCRAvailable() = %t", installed, winhost.OCRAvailable())
		}
		w.services.RecognizeText = nil
		dir := t.TempDir()
		w.bindController(dir)
		w.update()
		w.controller.Start(dir)
		pump(t, w)
		mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityOCR] == nativeui.SupportAvailable || len(hello.Operations[nativeui.CapabilityOCR]) != 0 ||
			contract.OperationSupport(nativeui.CapabilityOCR, ocr.Recognize) == nativeui.SupportAvailable || shown(w.panes[0].primary.hwnd),
			"unavailable recognizer was advertised: hello=%+v contract=%+v", hello, contract)
	})
	t.Run("controlled", func(t *testing.T) {
		usePrivateTestDesktop(t)
		var outcomes []nativeui.ServiceResult
		appDef, err := nativeui.New("/", nativeui.Route{
			Path: "/",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:   "Editor",
					Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved"}}, Draft: &nativeui.Draft{Key: "editor"}},
					Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}, {ID: "sheet", Label: "Open sheet"}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
					doc := files.Document{Name: "private.png", MediaType: "image/png", Data: bytes.Clone(sample)}
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc}}}, nil
				},
				"sheet": func(context.Context, nativeui.Request) (nativeui.Result, error) {
					return nativeui.Result{Navigation: &nativeui.Navigation{Kind: "sheet", Route: "/sheet"}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{
				ocr.Recognize: func(_ context.Context, req nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
					outcomes = append(outcomes, outcome)
					if req.Values["body"] != "unsaved draft" {
						t.Errorf("OCR continuation saw body=%q, want unsaved draft", req.Values["body"])
					}
					if outcome.OCR != nil {
						return nativeui.Result{Announcement: outcome.OCR.Text}, nil
					}
					return nativeui.Result{}, nil
				},
			},
		}, nativeui.Route{
			Path: "/sheet",
			Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
				return nativeui.Screen{
					Title:   "Attachment",
					Text:    "Sample",
					Actions: []nativeui.Action{{ID: ocr.Recognize, Label: "Recognize text", Primary: true}},
				}, nil
			},
			Actions: map[string]nativeui.Handle{
				ocr.Recognize: func(context.Context, nativeui.Request) (nativeui.Result, error) {
					doc := files.Document{Name: "sheet.png", MediaType: "image/png", Data: bytes.Clone(sample)}
					return nativeui.Result{Service: &nativeui.ServiceRequest{ID: ocr.Recognize, OCR: &ocr.Request{Operation: ocr.Recognize, Image: doc}}}, nil
				},
			},
			Services: map[string]nativeui.ServiceRespond{
				ocr.Recognize: func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
					outcomes = append(outcomes, outcome)
					return nativeui.Result{}, nil
				},
			},
		})
		mustErr(t, err)
		var rt *nativeui.Runtime
		app := App{
			Name: "Editor", ID: "dev.example.ocr", Root: appDef.Root, Stop: func() error { return nil },
			Start: func(dir string) error {
				drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
				if err != nil {
					return err
				}
				rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{Drafts: drafts})
				return err
			},
			Command: func(payload string) (string, error) {
				reply, err := rt.CommandJSON(t.Context(), payload)
				mustErrLogIf(t, strings.Contains(reply, "private.png") || strings.Contains(reply, `"data":`), "the OCR source escaped through JSON")
				return reply, err
			},
		}
		type ocrJob struct {
			ctx     context.Context
			release chan struct{}
			result  ocr.Result
			err     error
		}
		started := make(chan *ocrJob, 8)
		var mu sync.Mutex
		calls := 0
		w := newStreamWindow(t, app)
		if w.cancelOCR != nil {
			w.cancelOCR()
			w.ocrWorkers.Wait()
		}
		ocrCtx, cancelOCR := context.WithCancel(t.Context())
		w.cancelOCR = cancelOCR
		w.services.RecognizeText = ocrService(
			func() bool { return true },
			ocrCtx,
			&w.ocrWorkers,
			w.post,
			func(ctx context.Context, req ocr.Request) (ocr.Result, error) {
				mu.Lock()
				calls++
				mu.Unlock()
				if !bytes.Equal(req.Image.Data, sample) {
					return ocr.Result{}, errors.New("recognizer received a different image")
				}
				job := &ocrJob{ctx: ctx, release: make(chan struct{})}
				started <- job
				<-job.release
				return job.result, job.err
			},
		)
		dir := t.TempDir()
		w.bindController(dir)
		w.update()
		w.controller.Start(dir)
		pump(t, w)
		p := w.panes[0]
		body := control(t, p, "body")
		const draft = "unsaved draft"
		setText(body, draft)
		setFocus.Call(body)
		send(body, 0x00b1, 2, 6)
		initial, _ := w.controller.State(0)
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job1 := <-started
		click(w, w.hwnd, p.primary)
		send(w.hwnd, 0x0000, 0, 0)
		if !shown(w.ocrCancel.hwnd) || windowText(w.status) != "Recognizing text…" || focused() != w.ocrCancel.hwnd {
			t.Fatalf("active OCR UI: cancel shown=%t status=%q focus=%#x want %#x", shown(w.ocrCancel.hwnd), windowText(w.status), focused(), w.ocrCancel.hwnd)
		}
		click(w, w.hwnd, w.ocrCancel)
		pump(t, w)
		if !errors.Is(job1.ctx.Err(), context.Canceled) || shown(w.ocrCancel.hwnd) || len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCancelled || focused() != body {
			t.Fatalf("button cancel: err=%v cancelShown=%t outcomes=%+v focus=%#x", job1.ctx.Err(), shown(w.ocrCancel.hwnd), outcomes, focused())
		}
		if start, end := editSelection(body); start != 2 || end != 6 {
			t.Fatalf("selection after cancel = (%d, %d), want (2, 6)", start, end)
		}
		job1.result = ocr.Result{Text: "stale result"}
		close(job1.release)
		pump(t, w)
		mustErrIf(t, len(outcomes) != 1, "late cancelled result reached continuation: %+v", outcomes)
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job2 := <-started
		mustErrIf(t, !w.translate(&message{Window: w.ocrCancel.hwnd, Message: wmKeyDown, WParam: 0x1b}), "Escape was not handled during OCR")
		pump(t, w)
		close(job2.release)
		pump(t, w)
		if !errors.Is(job2.ctx.Err(), context.Canceled) || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled || focused() != body {
			t.Fatalf("Escape cancel: err=%v outcomes=%+v focus=%#x", job2.ctx.Err(), outcomes, focused())
		}
		if start, end := editSelection(body); start != 2 || end != 6 {
			t.Fatalf("selection after Escape = (%d, %d), want (2, 6)", start, end)
		}
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job3 := <-started
		job3.result = ocr.Result{Text: "SAMPLE TEXT"}
		close(job3.release)
		pump(t, w)
		if len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectCompleted || outcomes[2].OCR == nil || outcomes[2].OCR.Text != "SAMPLE TEXT" ||
			windowText(w.status) != "SAMPLE TEXT" || focused() != body || shown(w.ocrCancel.hwnd) {
			t.Fatalf("completion: outcomes=%+v status=%q focus=%#x", outcomes, windowText(w.status), focused())
		}
		if start, end := editSelection(body); start != 2 || end != 6 {
			t.Fatalf("selection after completion = (%d, %d), want (2, 6)", start, end)
		}
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job4 := <-started
		job4.err = ocr.ErrUnavailable
		close(job4.release)
		pump(t, w)
		if len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectUnsupported || outcomes[3].OCR != nil || focused() != body {
			t.Fatalf("unavailable settlement: outcomes=%+v focus=%#x", outcomes, focused())
		}
		state, _ := w.controller.State(0)
		mustErrIf(t, state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft || windowText(body) != draft, "editor state changed: %+v", state)
		asks := 0
		w.ask = func(prompt nativeframe.LeavePrompt) string {
			asks++
			return ""
		}
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job5 := <-started
		w.requestClose()
		pump(t, w)
		close(job5.release)
		pump(t, w)
		if !errors.Is(job5.ctx.Err(), context.Canceled) || asks != 1 || w.closing || len(outcomes) != 5 || outcomes[4].Status != nativeui.EffectCancelled || focused() != body {
			t.Fatalf("close during OCR: err=%v asks=%d closing=%t outcomes=%+v", job5.ctx.Err(), asks, w.closing, outcomes)
		}
		w.controller.Action(0, "sheet")
		pump(t, w)
		mustErrIf(t, w.sheet == nil, "sheet did not open")
		sheet := w.sheet
		idx := slices.IndexFunc(sheet.sheetButtons, func(b *button) bool { return b.action == ocr.Recognize })
		mustErrIf(t, idx < 0, "Recognize text button missing from sheet")
		click(sheet, sheet.hwnd, sheet.sheetButtons[idx])
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job6 := <-started
		if !shown(sheet.ocrCancel.hwnd) || windowText(sheet.status) != "Recognizing text…" || focused() != sheet.ocrCancel.hwnd {
			t.Fatalf("sheet OCR UI: cancel=%t status=%q focus=%#x", shown(sheet.ocrCancel.hwnd), windowText(sheet.status), focused())
		}
		send(sheet.hwnd, wmClose, 0, 0)
		pump(t, w)
		close(job6.release)
		pump(t, w)
		if !errors.Is(job6.ctx.Err(), context.Canceled) || w.sheet != nil || !isWindowEnabled(w.hwnd) || len(outcomes) != 6 || outcomes[5].Status != nativeui.EffectCancelled {
			t.Fatalf("sheet close during OCR: err=%v sheet=%v enabled=%t outcomes=%+v", job6.ctx.Err(), w.sheet, isWindowEnabled(w.hwnd), outcomes)
		}
		click(w, w.hwnd, p.primary)
		pumpOCRUntil(t, w, func() bool { return w.controller.RecognizingText() })
		job7 := <-started
		mustErr(t, w.controller.Shutdown())
		job7.result = ocr.Result{Text: "after shutdown"}
		close(job7.release)
		w.ocrWorkers.Wait()
		w.drain()
		if !errors.Is(job7.ctx.Err(), context.Canceled) || w.controller.Busy() || len(outcomes) != 6 {
			t.Fatalf("shutdown during OCR: err=%v busy=%t outcomes=%+v", job7.ctx.Err(), w.controller.Busy(), outcomes)
		}
		mu.Lock()
		gotCalls := calls
		mu.Unlock()
		mustErrIf(t, gotCalls != 7, "worker call count = %d, want 7", gotCalls)
	})
}

func TestWindowOCRLive(t *testing.T) {
	if !winhost.OCRAvailable() {
		t.Skip("Windows OCR or an installed profile language is unavailable")
	}
	usePrivateTestDesktop(t)
	app := App{
		Name:    "Gallery",
		ID:      "dev.example.gallery",
		Start:   gallerynative.Start,
		Stop:    gallerynative.Stop,
		Root:    gallerynative.Root,
		Command: gallerynative.Command,
	}
	w := newStreamWindow(t, app)
	mustErrIf(t, w.services.RecognizeText == nil, "Win32 window did not install live OCR service when winhost.OCRAvailable() is true")
	dir := t.TempDir()
	w.bindController(dir)
	w.update()
	w.controller.Start(dir)
	pump(t, w)
	deviceTab := slices.IndexFunc(w.frame.Tabs, func(tab nativeframe.TabView) bool { return tab.ID == "device" })
	if deviceTab < 0 {
		t.Fatalf("Device tab missing from Gallery: %+v", w.frame.Tabs)
	}
	w.controller.OpenTab(deviceTab)
	pump(t, w)
	ocrRow := slices.IndexFunc(w.frame.Panes[0].List.Rows, func(row nativeframe.RowView) bool { return row.Title == "Text recognition" })
	if ocrRow < 0 {
		t.Fatalf("Text recognition row missing from Device tab: %+v", w.frame.Panes[0].List.Rows)
	}
	w.controller.OpenRow(0, ocrRow)
	pump(t, w)
	detail := w.panes[len(w.frame.Panes)-1]
	if !shown(detail.primary.hwnd) || detail.primary.action != ocr.Recognize {
		t.Fatalf("Recognize text action missing on Win32 Gallery OCR screen: heading=%q primary=%+v", detail.view.Heading, detail.view.Primary)
	}
	click(w, w.hwnd, detail.primary)
	pump(t, w)
	got := strings.TrimSpace(windowText(w.status))
	t.Logf("Win32 live OCR status: %q", got)
	mustErrIf(t, !strings.EqualFold(got, "SAMPLE TEXT"), "Win32 live OCR status = %q, want SAMPLE TEXT", got)
}

const pdfControl = "screen/preview/pdf"

func TestWindowPDFPagesKeepDraftFocusAndSelection(t *testing.T) {
	if !winhost.PDFAvailable() {
		t.Skip("Windows PDF runtime is unavailable")
	}
	usePrivateTestDesktop(t)
	w, fixture := openMediaFixtureWithPDF(t, false, winhost.DecodePDF)
	editor, card := pdfFixtureEditor(t, w)
	body := control(t, editor, "body")
	const unsaved = "Draft with an open PDF"
	setText(body, unsaved)
	send(body, 0x00b1, 3, 9)
	before, _ := w.controller.State(editor.view.Level)
	sheet := openPDFSheet(t, w, card)
	p := sheet.panes[0]
	press := func(suffix string) {
		t.Helper()
		button := mediaItemNamed(t, p, pdfControl+suffix)
		setFocus.Call(button.hwnd)
		mediaKeyDown(t, sheet, button.hwnd, 0x0d, 0)
		waitFor(t, w, func() bool { return !w.pdf.working })
	}
	checkPage := func(label string, ink color.RGBA, previous, next bool) {
		t.Helper()
		item := mediaItemNamed(t, p, pdfControl+"/page")
		if item.spec.title != label {
			t.Fatalf("displayed %q, want %q", item.spec.title, label)
		}
		assertMediaPixelColor(t, sheet, p, item, ink)
		prevButton := mediaItemNamed(t, p, pdfControl+"/previous")
		nextButton := mediaItemNamed(t, p, pdfControl+"/next")
		mustErrIf(t, isWindowEnabled(prevButton.hwnd) != previous || isWindowEnabled(nextButton.hwnd) != next, "wrong page button state for %s", label)
	}
	red, blue := color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}
	press("/open")
	checkPage("Page 1 of 2", red, false, true)
	if next := mediaItemNamed(t, p, pdfControl+"/next"); focused() != next.hwnd {
		t.Fatal("the first page did not move focus to Next page")
	}
	press("/next")
	checkPage("Page 2 of 2", blue, true, false)
	if prev := mediaItemNamed(t, p, pdfControl+"/previous"); focused() != prev.hwnd {
		t.Fatal("the last page did not move focus to Previous page")
	}
	press("/previous")
	checkPage("Page 1 of 2", red, false, true)
	page := mediaItemNamed(t, p, pdfControl+"/page")
	mediaKeyDown(t, sheet, focused(), 0x1b, 0)
	pump(t, w)
	after, _ := w.controller.State(editor.view.Level)
	draft, stored, err := fixture.drafts.Load(t.Context(), "note")
	var first, last uint32
	sendPtr(body, 0x00b0, uintptr(unsafe.Pointer(&first)), unsafe.Pointer(&last))
	mustErrIf(t, w.sheet != nil || w.pdf.current != nil || page.bitmap != 0 || !isWindowEnabled(w.hwnd) || focused() != card.hwnd ||
		after.Instance != before.Instance || !after.Dirty || after.Values["body"] != unsaved ||
		control(t, editor, "body") != body || windowText(body) != unsaved || first != 3 || last != 9 || err != nil || !stored || draft.Current["body"] != unsaved,
		"closing PDF lost the editor, draft, card focus or selection: %+v, selection %d:%d, stored %v, %v", after, first, last, stored, err)
}

func TestWindowPDFCancelsWhenSheetOrWindowCloses(t *testing.T) {
	usePrivateTestDesktop(t)
	started := make(chan context.Context, 1)
	resume := make(chan struct{}, 1)
	t.Cleanup(func() { close(resume) })
	w, _ := openMediaFixtureWithPDF(t, false, func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
		started <- ctx
		<-resume
		return image.NewRGBA(image.Rect(0, 0, 50, 50)), 1, nil
	})
	_, card := pdfFixtureEditor(t, w)
	start := func(sheet *window) context.Context {
		t.Helper()
		button := mediaItemNamed(t, sheet.panes[0], pdfControl+"/open")
		send(button.hwnd, bmClick, 0, 0)
		select {
		case ctx := <-started:
			return ctx
		case <-time.After(5 * time.Second):
			t.Fatal("PDF worker did not start")
			return nil
		}
	}
	sheet := openPDFSheet(t, w, card)
	ctx := start(sheet)
	send(sheet.hwnd, wmClose, 0, 0)
	pump(t, w)
	mustErrIf(t, !errors.Is(ctx.Err(), context.Canceled) || w.sheet != nil || w.pdf.current != nil || !w.pdf.working, "closing the sheet did not cancel and release its page")
	sheet = openPDFSheet(t, w, card)
	button := mediaItemNamed(t, sheet.panes[0], pdfControl+"/open")
	mustErrIf(t, isWindowEnabled(button.hwnd), "the reopened sheet admitted work before the first decode returned")
	resume <- struct{}{}
	waitFor(t, w, func() bool { return !w.pdf.working })
	mustErrIf(t, w.sheet != sheet || w.pdf.current != nil || !isWindowEnabled(button.hwnd), "the late page reached the new sheet or kept its button disabled")
	ctx = start(sheet)
	w.close()
	mustErrIf(t, !errors.Is(ctx.Err(), context.Canceled) || w.pdf.current != nil || w.sheet != nil, "destroying the owner did not cancel the page")
}

func pdfFixtureEditor(t *testing.T, w *window) (*pane, *mediaControl) {
	t.Helper()
	w.controller.OpenRow(0, 0)
	pump(t, w)
	editor := w.panes[len(w.frame.Panes)-1]
	return editor, mediaItemNamed(t, editor, "component/files/file/map")
}

func openPDFSheet(t *testing.T, w *window, card *mediaControl) *window {
	t.Helper()
	send(card.hwnd, bmClick, 0, 0)
	pump(t, w)
	sheet := w.sheet
	mustErrIf(t, sheet == nil || sheet.owner != w || isWindowEnabled(w.hwnd), "the PDF card did not open an owned modal sheet")
	return sheet
}

func TestWindowNotesPDFPrint(t *testing.T) {
	for _, supported := range []bool{false, true} {
		name := "no provider"
		if supported {
			name = "controlled provider"
		}
		t.Run(name, func(t *testing.T) { testNotesPrint(t, supported) })
	}
}

func testNotesPrint(t *testing.T, supported bool) {
	usePrivateTestDesktop(t)
	const filename = "two-pages.pdf"
	data := fixtures.TwoPagePDF(500, 250)
	path := filepath.Join(t.TempDir(), filename)
	mustErr(t, os.WriteFile(path, data, 0o600))
	app := App{ID: "dev.example.notes", Name: "Notes", Root: notesnative.Root, Stop: notesnative.Stop, Command: notesnative.Command,
		Start: func(dir string) error {
			if err := notesnative.Start(dir); err != nil {
				return err
			}
			_, err := notesnative.Save("", "Print fixture", "Saved body")
			return err
		},
	}
	w := newStreamWindow(t, app)
	if installed := w.services.PrintPDF != nil; installed != winhost.PrintAvailable() {
		t.Fatalf("print provider installed = %t, want the Windows API probe result", installed)
	}
	if supported && w.services.PrintPDF == nil {
		t.Skip("Windows PDF or print API unavailable")
	}
	var owner *window
	var focus uintptr
	var outcome nativeui.EffectStatus
	var submits atomic.Int32
	choices := 0
	w.services.PrintPDF = nil
	if supported {
		w.services.PrintPDF = w.pdfPrinter(t.Context(), func(hwnd uintptr, pages uint32) (winhost.SubmitPDF, nativeui.EffectStatus) {
			choices++
			if owner == nil || hwnd != owner.hwnd || pages != 2 || focused() != focus {
				t.Fatalf("print chooser got owner %#x, %d pages and focus %#x", hwnd, pages, focused())
			}
			setFocus.Call(hwnd)
			if outcome == nativeui.EffectCancelled {
				return nil, outcome
			}
			return func(_ context.Context, file *files.Document) error {
				submits.Add(1)
				if file.Name != filename || !bytes.Equal(file.Data, data) {
					t.Error("print submission received a different PDF")
					return errors.New("unexpected print document")
				}
				if outcome == nativeui.EffectFailed {
					return errors.New("controlled submission failure")
				}
				return nil
			}, nativeui.EffectCompleted
		})
	}
	w.chooseFile = func(_ uintptr, request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		mustErrIf(t, request.Pick == nil || request.Pick.MaxBytes != files.MaxBytes, "unexpected attachment picker request: %+v", request)
		return path, nativeui.EffectCompleted
	}
	dir := t.TempDir()
	w.bindController(dir)
	w.update()
	w.controller.Start(dir)
	pump(t, w)
	w.controller.OpenRow(0, 0)
	pump(t, w)
	w.controller.Action(1, "attach")
	pump(t, w)
	detail := w.panes[len(w.frame.Panes)-1]
	mustErrIf(t, detail.view.Heading != "Attachment" || detail.media == nil, "Notes did not open the PDF attachment detail")
	offered := slices.ContainsFunc(detail.view.More, func(a nativeframe.ActionView) bool { return a.ID == "print" && a.Label == "Print PDF" })
	mustErrIf(t, offered != supported || choices != 0 || submits.Load() != 0, "Print PDF offered = %t, want %t, with zero chooser or submission calls on open", offered, supported)
	if !supported {
		return
	}
	owner, focus, outcome = w, detail.more.hwnd, nativeui.EffectCancelled
	setFocus.Call(focus)
	request := func() { w.acting().Action(detail.view.Level, "print") }
	request()
	pump(t, w)
	mustErrIf(t, choices != 1 || submits.Load() != 0 || windowText(w.status) != "Printing cancelled." || focused() != focus,
		"window-owned cancellation did not settle without submission or preserve focus")
	w.controller.Back()
	pump(t, w)
	editor := w.panes[len(w.frame.Panes)-1]
	body := control(t, editor, "body")
	const draft = "Unsaved note body"
	setText(body, draft)
	send(body, 0x00b1, 2, 6)
	card := mediaItemNamed(t, editor, editor.view.Media[0].Files[0].Key)
	click(w, w.hwnd, card.button)
	pump(t, w)
	mustErrIf(t, w.sheet == nil || choices != 1 || submits.Load() != 0, "opening the PDF sheet must leave the chooser and submission idle")
	sheet := w.sheet
	index := slices.IndexFunc(sheet.sheetButtons, func(b *button) bool { return b.action == "print" })
	mustErrIf(t, index < 0, "Print PDF is missing from the sheet")
	button := sheet.sheetButtons[index]
	owner, focus = sheet, button.hwnd
	setFocus.Call(focus)
	before, _ := w.controller.State(editor.view.Level)
	wantSubmits := int32(0)
	for i, trial := range []struct {
		status  nativeui.EffectStatus
		message string
	}{
		{nativeui.EffectCancelled, "Printing cancelled."},
		{nativeui.EffectFailed, "Could not confirm print submission."},
		{nativeui.EffectCompleted, "Print job submitted."},
	} {
		outcome = trial.status
		if outcome != nativeui.EffectCancelled {
			wantSubmits++
		}
		click(sheet, sheet.hwnd, button)
		click(sheet, sheet.hwnd, button)
		pump(t, w)
		state, _ := w.controller.State(editor.view.Level)
		if choices != i+2 || submits.Load() != wantSubmits || w.sheet != sheet || isWindowEnabled(w.hwnd) ||
			focused() != focus || !isVisible(sheet.status) || windowText(sheet.status) != trial.message ||
			state.Instance != before.Instance || !state.Dirty || state.Values["body"] != draft {
			t.Fatalf("print outcome %s lost its modal owner, focus, status or draft", trial.status)
		}
	}
	w.controller.CloseSheet()
	pump(t, w)
	var start, end uint32
	send(body, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end)))
	mustErrIf(t, w.sheet != nil || focused() != card.hwnd || control(t, editor, "body") != body || windowText(body) != draft || start != 2 || end != 6,
		"closing the printed attachment lost the editor, selection or originating card focus")
}

func pumpSpeechUntil(t *testing.T, w *window, ready func() bool) {
	t.Helper()
	pumpWait(t, w, 10*time.Second, "timed out waiting for window condition", ready)
}

func TestWindowSpeechDiscoveryDispatchAndCloseCancellation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var outcomes []nativeui.ServiceResult
	appDef, err := nativeui.New("/", nativeui.Route{
		Path: "/",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{
				Title:   "Editor",
				Actions: []nativeui.Action{{ID: "speak", Label: "Speak text", Primary: true}},
				Form:    &nativeui.Form{Fields: []nativeui.Field{{Key: "body", Kind: "multiline", Label: "Text", Value: "saved text"}}, Draft: &nativeui.Draft{Key: "editor"}},
			}, nil
		},
		Actions: map[string]nativeui.Handle{
			"speak": func(_ context.Context, req nativeui.Request) (nativeui.Result, error) {
				return nativeui.Result{Service: &nativeui.ServiceRequest{
					ID:     "speak",
					Speech: &speech.Request{Operation: speech.Speak, Text: req.Values["body"], Language: "en-US"},
				}}, nil
			},
		},
		Services: map[string]nativeui.ServiceRespond{
			"speak": func(_ context.Context, _ nativeui.Request, outcome nativeui.ServiceResult) (nativeui.Result, error) {
				outcomes = append(outcomes, outcome)
				return nativeui.Result{}, nil
			},
		},
	}, nativeui.Route{
		Path: "/secondary",
		Screen: func(context.Context, nativeui.Request) (nativeui.Screen, error) {
			return nativeui.Screen{Title: "Secondary", Text: "Second window"}, nil
		},
	})
	mustErr(t, err)
	var rt *nativeui.Runtime
	var hello *nativeui.Hello
	app := App{
		Name: "Editor",
		ID:   "dev.example.speech",
		Root: appDef.Root,
		Stop: func() error { return nil },
		Start: func(dir string) error {
			drafts, err := behavior.NewFileDraftStore(filepath.Join(dir, "drafts"))
			if err != nil {
				return err
			}
			rt, err = nativeui.NewRuntime(appDef, nativeui.RuntimeOptions{Drafts: drafts})
			return err
		},
		Command: func(payload string) (string, error) {
			var cmd nativeui.Command
			mustErr(t, json.Unmarshal([]byte(payload), &cmd))
			if cmd.Kind == "hello" {
				hello = cmd.Hello
			}
			return rt.CommandJSON(context.Background(), payload)
		},
	}
	w, err := newWindow(app)
	mustErr(t, err)
	defer w.destroy()
	if installed := w.DesktopServices().SpeakText != nil; installed != winhost.SpeechAvailable() {
		t.Fatalf("Win32 SpeakText installed = %t, want SpeechAvailable() = %t", installed, winhost.SpeechAvailable())
	}
	// Replace with controlled fake speaker for deterministic end-to-end Win32 dispatch & cancellation.
	var activeCtx context.Context
	var gotReq speech.Request
	var done func(nativeui.ServiceResult)
	calls := 0
	w.services = nativeframe.DesktopServices{
		SpeakText: func(ctx context.Context, req speech.Request, answer func(nativeui.ServiceResult)) {
			calls++
			activeCtx, gotReq, done = ctx, req, answer
		},
	}
	w.start(t.TempDir())
	pump(t, w)
	defer func() {
		if err := w.controller.Shutdown(); err != nil {
			t.Error(err)
		}
	}()
	mustErrIf(t, hello == nil || hello.Capabilities[nativeui.CapabilityTextToSpeech] != nativeui.SupportAvailable ||
		!slices.Equal(hello.Operations[nativeui.CapabilityTextToSpeech], []string{string(speech.Speak)}) ||
		hello.Capabilities[nativeui.CapabilitySpeechRecognition] == nativeui.SupportAvailable,
		"unexpected Win32 speech hello: %+v", hello)
	initial, _ := w.controller.State(0)
	p := w.panes[0]
	body := control(t, p, "body")
	const draft = "Draft café line"
	setText(body, draft)
	send(body, 0x00b1, 2, 7)
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	if calls != 1 || !w.controller.SpeakingText() || gotReq.Text != draft || gotReq.Language != "en-US" {
		t.Fatalf("Win32 speech dispatch failed: calls=%d speaking=%t req=%+v", calls, w.controller.SpeakingText(), gotReq)
	}
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return true })
	mustErrIf(t, calls != 1, "second click dispatched concurrent speech: calls=%d", calls)
	done(nativeui.ServiceResult{Status: nativeui.EffectCompleted, Message: "Speech finished."})
	pump(t, w)
	var start, end uint32
	send(body, 0x00b0, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end)))
	state, _ := w.controller.State(0)
	if len(outcomes) != 1 || outcomes[0].Status != nativeui.EffectCompleted || windowText(w.status) != "Speech finished." ||
		state.Instance != initial.Instance || !state.Dirty || state.Values["body"] != draft || control(t, p, "body") != body || windowText(body) != draft || start != 2 || end != 7 {
		t.Fatalf("Win32 speech completion disturbed state: outcomes=%+v status=%q state=%+v sel=(%d,%d)", outcomes, windowText(w.status), state, start, end)
	}
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	escCtx := activeCtx
	mustErrIf(t, !w.translate(&message{Window: body, Message: wmKeyDown, WParam: 0x1b}), "Escape did not handle active speech cancellation")
	pump(t, w)
	if escCtx.Err() != context.Canceled || w.controller.SpeakingText() || len(outcomes) != 2 || outcomes[1].Status != nativeui.EffectCancelled {
		t.Fatalf("Escape did not cancel speech: err=%v speaking=%t outcomes=%+v", escCtx.Err(), w.controller.SpeakingText(), outcomes)
	}
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	minCtx := activeCtx
	send(w.hwnd, wmSize, sizeMinimized, 0)
	pump(t, w)
	if minCtx.Err() != context.Canceled || w.controller.SpeakingText() || len(outcomes) != 3 || outcomes[2].Status != nativeui.EffectCancelled {
		t.Fatalf("WM_SIZE SIZE_MINIMIZED did not cancel speech: err=%v speaking=%t outcomes=%+v", minCtx.Err(), w.controller.SpeakingText(), outcomes)
	}
	send(w.hwnd, wmSize, sizeRestored, 0)
	pump(t, w)
	w.ask = func(nativeframe.LeavePrompt) string { return "stay" }
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	closeCtx := activeCtx
	proceeded, cancelled := 0, 0
	w.checkClose(func() { proceeded++ }, func() { cancelled++ })
	pump(t, w)
	if closeCtx.Err() != context.Canceled || w.controller.SpeakingText() || len(outcomes) != 4 || outcomes[3].Status != nativeui.EffectCancelled {
		t.Fatalf("close did not cancel speech: err=%v speaking=%t outcomes=%+v", closeCtx.Err(), w.controller.SpeakingText(), outcomes)
	}
	mustErrIf(t, proceeded != 0 || cancelled != 1, "close after speech cancel expected stay decision: proceeded=%d cancelled=%d", proceeded, cancelled)
	w.appWindows.openSecondary("/secondary", func(err error) { mustErrLogIf(t, err != nil, "open secondary window: %v", err) })
	second := w.appWindows.secondary
	mustErrIf(t, second == nil, "secondary window did not open")
	defer second.close()
	pumpAppWindows(t, w)
	mustErrIf(t, !second.controller.Started(), "secondary window did not connect")
	w.ask = func(nativeframe.LeavePrompt) string { return "discard" }
	click(w, w.hwnd, p.primary)
	pumpSpeechUntil(t, w, func() bool { return w.controller.SpeakingText() })
	primaryCtx := activeCtx
	send(w.hwnd, wmClose, 0, 0)
	mustErrIf(t, !w.appWindows.quitting, "primary close was blocked while speaking with a secondary window open")
	pumpAppWindows(t, w)
	if primaryCtx.Err() != context.Canceled || len(outcomes) != 5 || outcomes[4].Status != nativeui.EffectCancelled || !w.closing || !second.closing {
		t.Fatalf("primary close did not cancel speech and close both windows: err=%v outcomes=%+v primary=%t secondary=%t", primaryCtx.Err(), outcomes, w.closing, second.closing)
	}
}
