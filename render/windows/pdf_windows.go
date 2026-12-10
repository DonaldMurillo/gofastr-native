package windows

import (
	"errors"
	"fmt"

	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

func (w *window) pdfViewer() *pdfViewer {
	if w.owner != nil {
		return &w.owner.pdf
	}
	return &w.pdf
}

func (w *window) openPDF(p *pane, item *mediaControl) {
	root := w
	if w.owner != nil {
		root = w.owner
	}
	if w.closing || root.closing || (w.owner != nil && root.sheet != w) {
		return
	}
	frame := func() nativeframe.Frame { return root.controller.Frame(root.wideNow) }
	root.pdf.open(frame, p.view.Key, item.spec.pdf, item.spec.index, root.runner, root.update)
}

func pdfSpecs(viewer *pdfViewer, pane string, file *nativeframe.MediaPreviewView) []mediaSpec {
	key := file.File.Key + "/pdf"
	button := func(suffix, title string, index uint32, disabled bool) mediaSpec {
		return mediaSpec{key: key + suffix, kind: mediaPDFButton, title: title, pdf: file.PDF, index: index, disabled: disabled}
	}
	var specs []mediaSpec
	preview := viewer.preview(pane, file.PDF)
	if preview == nil {
		return append(specs, button("/open", "Preview PDF", 0, viewer.working))
	}
	page := preview.page
	if page == nil {
		specs = append(specs, button("/open", "Preview PDF", 0, false))
	} else if page.total > 1 {
		// Keep the current controls in the tab order while a page loads.
		// The viewer admits one worker so repeat clicks have no effect.
		previous := uint32(0)
		if page.index > 0 {
			previous = page.index - 1
		}
		specs = append(specs, button("/previous", "Previous page", previous, page.index == 0),
			button("/next", "Next page", page.index+1, page.index >= page.total-1))
	}
	status := ""
	switch {
	case preview.cancel != nil:
		status = "Loading PDF page…"
	case errors.Is(preview.err, winhost.ErrPDFUnavailable):
		status = "PDF preview is unavailable on this Windows installation."
	case preview.err != nil:
		status = "Could not preview this PDF page."
	}
	if status != "" {
		specs = append(specs, mediaSpec{key: key + "/status", kind: mediaLabel, title: status})
	}
	if page != nil {
		specs = append(specs, mediaSpec{key: key + "/page", kind: mediaImage, large: true,
			title: fmt.Sprintf("Page %d of %d", page.index+1, page.total), page: page})
	}
	return specs
}
