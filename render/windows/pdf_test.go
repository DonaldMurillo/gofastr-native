package windows

import (
	"context"
	"errors"
	"image"
	"testing"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func TestPDFViewerNavigation(t *testing.T) {
	doc := &files.Document{Name: "map.pdf"}
	owner := testPDFFrame("attachment", doc)
	frame := func() nativeframe.Frame { return owner }
	ignored := func() {}
	var work func() func()
	run := func(request func() func()) { work = request }
	page := image.NewRGBA(image.Rect(0, 0, 10, 10))
	broken := errors.New("page render failed")
	viewer := pdfViewer{decode: func(_ context.Context, got *files.Document, index uint32) (image.Image, uint32, error) {
		if got != doc {
			t.Fatal("decode got a different document")
		}
		if index == 1 {
			return nil, 0, broken
		}
		return page, 2, nil
	}}
	if rendererWithPDF(nil).Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable ||
		rendererWithPDF(viewer.decode).Capabilities[nativeui.CapabilityPDFPreview] != nativeui.SupportAvailable ||
		renderer.Capabilities[nativeui.CapabilityPDFPreview] == nativeui.SupportAvailable {
		t.Fatal("the PDF capability did not follow decoder availability")
	}
	owner.Busy = true
	viewer.open(frame, "attachment", doc, 0, run, ignored)
	owner.Busy = false
	copied := *doc
	viewer.open(frame, "attachment", &copied, 0, run, ignored)
	viewer.open(frame, "editor", doc, 0, run, ignored)
	viewer.open(frame, "attachment", doc, 1, run, ignored)
	if work != nil {
		t.Fatal("invalid page requests reached the worker")
	}
	viewer.open(frame, "attachment", doc, 0, run, ignored)
	work()()
	work = nil
	preview := viewer.current
	if p := preview.page; p == nil || p.index != 0 || p.total != 2 || p.bitmap != page {
		t.Fatalf("unexpected first page %+v", p)
	}
	viewer.open(frame, "attachment", doc, 2, run, ignored)
	if work != nil {
		t.Fatal("an out-of-range page reached the worker")
	}
	viewer.open(frame, "attachment", doc, 1, run, ignored)
	work()()
	if p := preview.page; p.index != 0 || p.bitmap != page || !errors.Is(preview.err, broken) {
		t.Fatal("a failed page change replaced the last good bitmap")
	}
}

func TestPDFViewerDiscardsCompletedWorkAfterOwnerChanges(t *testing.T) {
	doc := &files.Document{Name: "map.pdf"}
	active := testPDFFrame("attachment", doc)
	frame := func() nativeframe.Frame { return active }
	viewer := pdfViewer{decode: func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 10*time.Second {
			t.Fatal("decode did not inherit the preview deadline")
		}
		return image.NewRGBA(image.Rect(0, 0, 10, 10)), 1, nil
	}}
	var work func() func()
	run := func(request func() func()) { work = request }
	viewer.open(frame, "attachment", doc, 0, run, func() {})
	stale := work()
	old := viewer.current

	// The same route and pane can carry a fresh document snapshot.
	replacement := *doc
	active = testPDFFrame("attachment", &replacement)
	viewer.open(frame, "attachment", &replacement, 0, func(func() func()) {
		t.Fatal("more than one PDF worker was admitted")
	}, func() {})
	stale()
	if viewer.working || viewer.current != nil || old.page != nil {
		t.Fatal("the completed page was installed after owner loss")
	}
	viewer.open(frame, "attachment", &replacement, 0, run, func() {})
	work()()
	if viewer.current == nil || viewer.current.document != &replacement || viewer.current.page == nil {
		t.Fatal("the new owner could not render after the old request returned")
	}
}

func TestPDFViewerCancelsInFlightPageWhenPreviewCloses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(*pdfViewer, *nativeframe.Frame)
	}{
		{"owner lost", func(v *pdfViewer, active *nativeframe.Frame) {
			*active = nativeframe.Frame{}
			v.reconcile(*active)
		}},
		{"window closed", func(v *pdfViewer, _ *nativeframe.Frame) { v.clear() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &files.Document{Name: "map.pdf"}
			active := testPDFFrame("attachment", doc)
			frame := func() nativeframe.Frame { return active }
			started := make(chan context.Context, 1)
			release := make(chan struct{})
			viewer := pdfViewer{decode: func(ctx context.Context, _ *files.Document, _ uint32) (image.Image, uint32, error) {
				started <- ctx
				<-release
				return image.NewRGBA(image.Rect(0, 0, 10, 10)), 1, nil
			}}
			var work func() func()
			viewer.open(frame, "attachment", doc, 0, func(request func() func()) { work = request }, func() {})
			if work == nil {
				t.Fatal("the first page did not reach the worker")
			}
			done := make(chan func(), 1)
			go func() { done <- work() }()
			ctx := <-started
			if ctx.Err() != nil {
				t.Fatalf("the page context ended before the preview closed: %v", ctx.Err())
			}
			tc.close(&viewer, &active)
			err := ctx.Err()
			close(release)
			(<-done)()
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("closing the preview left the page context %v, want %v", err, context.Canceled)
			}
			if viewer.working || viewer.current != nil {
				t.Fatal("the cancelled page was installed after the preview closed")
			}
		})
	}
}

func testPDFFrame(key string, doc *files.Document) nativeframe.Frame {
	return nativeframe.Frame{Sheet: &nativeframe.SheetView{Pane: nativeframe.PaneView{
		Key: key, Media: []nativeframe.MediaView{{Preview: &nativeframe.MediaPreviewView{PDF: doc}}},
	}}}
}
