package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/examples/notes/notesnative"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

// pdfFixture builds a PDF with two solid-color pages and byte-accurate xrefs.
func pdfFixture(width, height int) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	page := func(stream int) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d %d] /Resources << >> /Contents %d 0 R >>", width, height, stream)
	}
	stream := func(ink string) string {
		program := fmt.Sprintf("%s rg\n0 0 %d %d re f\n", ink, width, height)
		return fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(program), program)
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>",
		page(4), stream("1 0 0"), page(6), stream("0 0 1"),
	}
	var offsets []int
	for i, object := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return b.Bytes()
}

func TestScreensNotesPDFPreview(t *testing.T) {
	const unsaved = "Text that stays in the editor"
	dir := t.TempDir()
	const pickerDirectory = "private-picker-directory-for-pdf-test"
	pickerDir := filepath.Join(t.TempDir(), pickerDirectory)
	if err := os.Mkdir(pickerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	pdfPath := filepath.Join(pickerDir, "two-pages.pdf")
	data := pdfFixture(500, 250)
	var checkpointed, sentPDF bool
	if err := os.WriteFile(pdfPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	app := nativeframe.App{Name: "Notes PDF test", ID: "dev.example.pdf", Root: notesnative.Root, Stop: notesnative.Stop,
		Start: func(dir string) error {
			if err := notesnative.Start(dir); err != nil {
				return err
			}
			_, err := notesnative.Save("", "Preview fixture", "Saved body")
			return err
		},
		Command: func(payload string) (string, error) {
			out, err := notesnative.Command(payload)
			if strings.Contains(payload, pickerDirectory) || strings.Contains(out, pickerDirectory) {
				t.Error("picker directory appeared on the app wire")
			}
			if strings.Contains(payload, `"kind":"checkpoint"`) {
				var reply nativeui.Reply
				checkpointed = json.Unmarshal([]byte(out), &reply) == nil && reply.Editor != nil && reply.Editor.DraftStored
			}
			if strings.Contains(out, `\"pdf\":`) {
				sentPDF = true
			}
			return out, err
		},
	}
	inline := func(work func() func()) { work()() }
	chooseFile := func(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		if request.Pick == nil || request.Pick.MaxBytes != files.MaxBytes {
			t.Fatalf("unexpected Notes picker request: %+v", request)
		}
		return pdfPath, nativeui.EffectCompleted
	}
	t.Run("no decoder", func(t *testing.T) {
		w := newScreens(app, t.TempDir(), inline, nil, chooseFile, nil)
		t.Cleanup(func() { _ = w.controller.Shutdown() })
		w.view()
		w.controller.OpenRow(0, 0)
		w.controller.Action(1, "attach")
		pane := pdfOwner(w.controller.Frame(true))
		if sentPDF || len(pane.Media) != 1 || pane.Media[0].Preview == nil || pane.Media[0].Preview.PDF != nil {
			t.Fatalf("expected metadata without PDF bytes: %+v", pane.Media)
		}
		if slices.ContainsFunc(pane.More, func(action nativeframe.ActionView) bool { return action.ID == "print" }) {
			t.Fatal("Notes offered Print PDF without a print provider")
		}
	})
	decode := func(_ context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
		return image.NewRGBA(image.Rect(0, 0, 2, 2)), 2, nil
	}
	w := newScreens(app, dir, inline, nil, chooseFile, decode)
	var printAnswer func(nativeui.EffectStatus)
	printCalls := 0
	w.services.PrintPDF = func(request nativeui.PrintRequest, answer func(nativeui.EffectStatus)) {
		printCalls++
		if request.PDF.Name != "two-pages.pdf" || !bytes.Equal(request.PDF.Data, data) {
			t.Fatal("print did not receive the authorized PDF bytes")
		}
		printAnswer = answer
	}
	t.Cleanup(func() { _ = w.controller.Shutdown() })
	window, err := newGPUWindow(t.Context(), w.view)
	if err != nil {
		t.Fatal(err)
	}
	window.scene.layout(image.Pt(1100, 680))
	w.controller.OpenRow(0, 0)
	w.controller.Action(1, "attach")
	if pane := pdfOwner(w.controller.Frame(true)); pane.Level != 2 || len(pane.Media) != 1 || pane.Media[0].Preview == nil {
		t.Fatalf("Add file did not open the attachment: %+v", pane)
	}
	w.controller.Back()
	w.controller.Edit(1, "body", unsaved)
	window.refresh()
	before, _ := w.controller.State(1)
	pane := pdfOwner(w.controller.Frame(true))
	file := pane.Media[0].Files[0]
	key := paneKey(pane) + "-media/" + file.Key
	openSheet := func() string {
		t.Helper()
		window.scene.request(key)
		window.handleKeys(keyEvents{enter: true})
		sheet := w.controller.Frame(true).Sheet
		if sheet == nil || len(sheet.Pane.Media) != 1 {
			t.Fatal("the file card did not open an owned preview")
		}
		preview := sheet.Pane.Media[0].Preview
		if !sentPDF || preview == nil || preview.PDF == nil || !bytes.Equal(preview.PDF.Data, data) || w.pdf != nil {
			t.Fatal("opening the attachment did not show the authorized PDF before decoding")
		}
		return paneKey(sheet.Pane) + "-media/" + preview.File.Key + "/pdf"
	}
	closeSheet := func() {
		t.Helper()
		window.handleKeys(keyEvents{escape: true})
		after, _ := w.controller.State(1)
		if w.pdf != nil || w.controller.Frame(true).Sheet != nil || window.scene.focus != key || after.Instance != before.Instance || after.Values["body"] != unsaved || !after.Dirty || !checkpointed {
			t.Fatalf("close lost the draft, focus or editor, or retained the preview: focus=%q editor=%+v", window.scene.focus, after)
		}
	}
	invoke := func(key string) {
		t.Helper()
		window.accDefaultActions().Invoke(key)
		window.refresh()
	}
	enabled := func(key string) bool {
		t.Helper()
		return accFind(t, window.scene.accSnapshot(), key, -1).Enabled
	}

	t.Run("page navigation", func(t *testing.T) {
		pdf := openSheet()
		sheet := w.controller.Frame(true).Sheet.Pane
		doc := sheet.Media[0].Preview.PDF
		copyOfDoc := *doc
		w.openPDF(pane.Key, doc, 0)
		w.openPDF(sheet.Key, &copyOfDoc, 0)
		if w.pdf != nil || w.pdfWorking {
			t.Fatal("a different pane or document initiated decoding")
		}
		invoke(pdf + "-open")
		if w.pdf == nil || w.pdf.page == nil {
			t.Fatalf("page failed to render: %+v", w.pdf)
		}
		if page := accFind(t, window.scene.accSnapshot(), pdf+"-page", -1); page.Name != "Page 1 of 2" || page.Role != accImageRole {
			t.Fatalf("first page: %+v", page)
		}
		if enabled(pdf+"-previous") || !enabled(pdf+"-next") {
			t.Fatal("incorrect buttons on the first page")
		}
		invoke(pdf + "-next")
		if w.pdf.page.index != 1 || w.pdf.err != nil {
			t.Fatalf("next page: %+v", w.pdf)
		}
		if !enabled(pdf+"-previous") || enabled(pdf+"-next") {
			t.Fatal("incorrect buttons on the last page")
		}
		invoke(pdf + "-previous")
		if w.pdf.page.index != 0 || w.pdf.err != nil {
			t.Fatalf("previous page: %+v", w.pdf)
		}
		closeSheet()
	})

	t.Run("print the open attachment", func(t *testing.T) {
		pdf := openSheet()
		invoke(pdf + "-open")
		preview := w.pdf
		if preview == nil || preview.page == nil || printCalls != 0 {
			t.Fatal("opening and previewing the attachment must only open the PDF viewer")
		}
		sheet := w.controller.Frame(true).Sheet.Pane
		more := paneKey(sheet) + "-more"
		for _, example := range []struct {
			status  nativeui.EffectStatus
			message string
		}{
			{nativeui.EffectCancelled, "Printing cancelled."},
			{nativeui.EffectUnsupported, "PDF printing is unavailable in this window."},
			{nativeui.EffectFailed, "Could not confirm print submission."},
			{nativeui.EffectCompleted, "Print job submitted."},
		} {
			window.scene.request(more)
			window.handleKeys(keyEvents{enter: true})
			item, ok := window.scene.find(more)
			if !ok || window.openMenu != more {
				t.Fatal("could not open the attachment menu")
			}
			index := slices.IndexFunc(item.node.value.(Menu).Items, func(item MenuItem) bool { return item.Label == "Print PDF" })
			if index < 0 {
				t.Fatal("the attachment menu did not offer Print PDF")
			}
			for steps := 0; item.state.menu != index && steps < len(item.node.value.(Menu).Items); steps++ {
				window.handleKeys(keyEvents{down: true})
			}
			if item.state.menu != index {
				t.Fatal("could not focus Print PDF")
			}
			prior := printCalls
			window.handleKeys(keyEvents{enter: true})
			w.controller.Action(sheet.Level, "print")
			if printCalls != prior+1 || !w.controller.Busy() || printAnswer == nil {
				t.Fatal("Print PDF must own one foreground task")
			}
			printAnswer(example.status)
			printAnswer(nativeui.EffectFailed)
			window.refresh()
			if frame := w.controller.Frame(true); frame.Busy || frame.Status != example.message || frame.Sheet == nil || frame.Sheet.Pane.Key != sheet.Key || window.scene.focus != more || w.pdf != preview {
				t.Fatalf("print changed the attachment preview or focus: status %q, focus %q", frame.Status, window.scene.focus)
			}
		}
		closeSheet()
	})

	for _, problem := range []struct {
		err  error
		text string
	}{
		{errPDFUnavailable, "PDF preview is unavailable on this Windows installation."},
		{errors.New("invalid document"), "Could not preview this PDF page."},
	} {
		t.Run(problem.text, func(t *testing.T) {
			w.decodePDF = func(context.Context, *files.Document, uint32) (image.Image, uint32, error) {
				return nil, 0, problem.err
			}
			pdf := openSheet()
			invoke(pdf + "-open")
			found := false
			for _, el := range window.scene.accSnapshot().Elements {
				found = found || el.Name == problem.text
			}
			if !found {
				t.Fatal("PDF failure did not show its fallback")
			}
			closeSheet()
		})
	}

	t.Run("decoder returns a bitmap after cancellation", func(t *testing.T) {
		var work func() func()
		w.run = func(run func() func()) { work = run }
		w.decodePDF = decode
		pdf := openSheet()
		invoke(pdf + "-open")
		w.pdf.cancel()
		work()()
		if w.pdf.page != nil || !errors.Is(w.pdf.err, context.Canceled) {
			t.Fatalf("cancelled work published a page: %+v", w.pdf)
		}
		closeSheet()
	})

	t.Run("owner gone before the next window view", func(t *testing.T) {
		var work func() func()
		w.run = func(run func() func()) { work = run }
		w.decodePDF = decode
		pdf := openSheet()
		invoke(pdf + "-open")
		preview := w.pdf
		w.controller.CloseSheet()
		if frame := w.controller.Frame(true); frame.Sheet != nil || w.pdf != preview {
			t.Fatal("expected the sheet to close before the window rebuilt its view")
		}
		work()()
		if preview.page != nil || preview.cancel == nil {
			t.Fatal("completed work was applied after its owner disappeared")
		}
		window.refresh()
		if w.pdf != nil {
			t.Fatal("the next view retained an obsolete preview")
		}
	})

	t.Run("late page after closing", func(t *testing.T) {
		started := make(chan context.Context, 1)
		resume := make(chan struct{}, 1)
		finished := make(chan func(), 1)
		defer func() { resume <- struct{}{} }()
		queued := 0
		w.run = func(work func() func()) {
			queued++
			go func() { finished <- work() }()
		}
		w.decodePDF = func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
			started <- ctx
			<-resume
			return image.NewRGBA(image.Rect(0, 0, 2, 2)), 1, nil
		}
		pdf := openSheet()
		invoke(pdf + "-open")
		if !w.pdfWorking {
			t.Fatal("PDF work did not start")
		}
		ctx := <-started
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 10*time.Second {
			t.Fatal("PDF work was started without its 10-second limit")
		}
		pane := w.controller.Frame(true).Sheet.Pane
		w.openPDF(pane.Key, pane.Media[0].Preview.PDF, 0)
		if queued != 1 {
			t.Fatal("a second decode started while the first was running")
		}
		obsolete := w.pdf
		closeSheet()
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal("closing the sheet did not cancel the PDF worker")
		}
		pdf = openSheet()
		resume <- struct{}{}
		(<-finished)()
		window.refresh()
		if w.pdf != nil || w.pdfWorking || obsolete.cancel == nil || obsolete.err != nil {
			t.Fatal("late page reached a different preview instance")
		}
		if _, ok := window.scene.find(pdf + "-open"); !ok {
			t.Fatal("reopened preview did not offer a new request")
		}
		closeSheet()
	})
}

func TestWindowExitCancelsPDF(t *testing.T) {
	w := newScreens(nativeframe.App{}, t.TempDir(), nil, nil, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.pdf = &pdfPreview{cancel: cancel}
	if err := w.runWindow(t.Context(), func(context.Context, func() View, <-chan struct{}) error {
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if w.pdf != nil || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("window exit did not release the pending PDF")
	}
}
