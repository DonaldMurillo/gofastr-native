package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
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

func TestWindowsPDFDecoder(t *testing.T) {
	doc := &files.Document{Name: "sample.pdf", MediaType: "application/pdf", Data: pdfFixture(1536, 768)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for index, want := range []color.RGBA{{R: 255, A: 255}, {B: 255, A: 255}} {
		bitmap, count, err := decodeWindowsPDF(ctx, doc, uint32(index))
		if errors.Is(err, errPDFUnavailable) {
			t.Skip(err)
		}
		if err != nil || count != 2 {
			t.Fatalf("page %d of %d: %v", index, count, err)
		}
		if size := bitmap.Bounds().Size(); size.X < 1 || size.X > pdfPageEdge || size.X != 2*size.Y {
			t.Fatalf("page %d dimensions = %v", index, size)
		}
		size := bitmap.Bounds().Size()
		t.Logf("page %d decoded at %v", index+1, size)
		if got := color.RGBAModel.Convert(bitmap.At(size.X/2, size.Y/2)); got != want {
			t.Fatalf("page %d center = %v, want %v", index, got, want)
		}
	}
	if _, _, err := decodeWindowsPDF(ctx, doc, 2); err == nil {
		t.Error("accepted a nonexistent page")
	}
	for name, data := range map[string][]byte{
		"not PDF":   []byte("not a PDF"),
		"corrupt":   []byte("%PDF-1.4\ninvalid objects\n%%EOF\n"),
		"oversize":  append([]byte("%PDF-"), make([]byte, files.MaxBytes)...),
		"huge page": pdfFixture(20000, 100),
	} {
		doc.Data = data
		if _, _, err := decodeWindowsPDF(ctx, doc, 0); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	doc.Data = pdfFixture(300, 300)
	cancel()
	if _, _, err := decodeWindowsPDF(ctx, doc, 0); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled decode = %v", err)
	}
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
	var checkpointed bool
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
			return out, err
		},
	}
	w := newScreens(app, dir, func(work func() func()) { work()() }, nil, func(request nativeui.FileRequest) (string, nativeui.EffectStatus) {
		if request.Pick == nil || request.Pick.MaxBytes != files.MaxBytes {
			t.Fatalf("unexpected Notes picker request: %+v", request)
		}
		return pdfPath, nativeui.EffectCompleted
	})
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
		if preview == nil || preview.PDF == nil || !bytes.Equal(preview.PDF.Data, data) || w.pdf != nil {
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

	t.Run("page navigation", func(t *testing.T) {
		pdf := openSheet()
		invoke(pdf + "-open")
		if w.pdf != nil && errors.Is(w.pdf.err, errPDFUnavailable) {
			closeSheet()
			t.Skip("Windows PDF runtime is unavailable")
		}
		if w.pdf == nil || w.pdf.page == nil {
			t.Fatalf("page failed to render: %+v", w.pdf)
		}
		if page := accFind(t, window.scene.accSnapshot(), pdf+"-page", -1); page.Name != "Page 1 of 2" || page.Role != accImageRole {
			t.Fatalf("first page: %+v", page)
		}
		invoke(pdf + "-next")
		if w.pdf.page.index != 1 || w.pdf.err != nil {
			t.Fatalf("next page: %+v", w.pdf)
		}
		invoke(pdf + "-previous")
		if w.pdf.page.index != 0 || w.pdf.err != nil {
			t.Fatalf("previous page: %+v", w.pdf)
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

	t.Run("late page after closing", func(t *testing.T) {
		started := make(chan context.Context, 1)
		resume := make(chan struct{}, 1)
		finished := make(chan func(), 1)
		defer func() { resume <- struct{}{} }()
		w.run = func(work func() func()) { go func() { finished <- work() }() }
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
		closeSheet()
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal("closing the sheet did not cancel the PDF worker")
		}
		pdf = openSheet()
		resume <- struct{}{}
		(<-finished)()
		window.refresh()
		if w.pdf != nil || w.pdfWorking {
			t.Fatal("late page reached a different preview instance")
		}
		if _, ok := window.scene.find(pdf + "-open"); !ok {
			t.Fatal("reopened preview did not offer a new request")
		}
		closeSheet()
	})
}
