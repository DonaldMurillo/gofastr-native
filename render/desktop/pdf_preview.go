package desktop

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

var errPDFUnavailable = errors.New("desktop: Windows PDF support is unavailable")

type pdfDecoder func(context.Context, *files.Document, uint32) (image.Image, uint32, error)

type pdfPage struct {
	bitmap       image.Image
	index, total uint32
}

type pdfPreview struct {
	pane     string
	document *files.Document
	cancel   context.CancelFunc
	page     *pdfPage
	err      error
}

func pdfOwner(frame nativeframe.Frame) nativeframe.PaneView {
	if frame.Sheet != nil {
		return frame.Sheet.Pane
	}
	if len(frame.Panes) > 0 {
		return frame.Panes[len(frame.Panes)-1]
	}
	return nativeframe.PaneView{}
}

func ownsPDF(frame nativeframe.Frame, pane string, document *files.Document) bool {
	owner := pdfOwner(frame)
	if pane == owner.Key {
		for _, group := range owner.Media {
			if group.Preview != nil && group.Preview.PDF == document {
				return true
			}
		}
	}
	return false
}

func (w *screens) clearPDF() {
	if w.pdf != nil && w.pdf.cancel != nil {
		w.pdf.cancel()
	}
	w.pdf = nil
}

func (w *screens) openPDF(pane string, document *files.Document, index uint32) {
	frame := w.controller.Frame(w.wide)
	if w.pdfWorking || frame.Busy || w.decodePDF == nil || !ownsPDF(frame, pane, document) {
		return
	}
	if w.pdf == nil || w.pdf.document != document || w.pdf.pane != pane {
		w.pdf = &pdfPreview{pane: pane, document: document}
	}
	preview, decode := w.pdf, w.decodePDF
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	preview.cancel, preview.err, w.pdfWorking = cancel, nil, true
	w.run(func() func() {
		defer cancel()
		bitmap, total, err := decode(ctx, document, index)
		if err == nil {
			err = ctx.Err()
		}
		return func() {
			w.pdfWorking = false
			if w.pdf != preview || !ownsPDF(w.controller.Frame(w.wide), pane, document) {
				return
			}
			preview.cancel = nil
			preview.err = err
			if err == nil {
				preview.page = &pdfPage{bitmap: bitmap, index: index, total: total}
			}
		}
	})
	w.signal()
}

func (w *screens) pdfNodes(p nativeframe.PaneView, file *nativeframe.MediaPreviewView) []Node {
	preview := w.pdf
	key := paneKey(p) + "-media/" + file.File.Key + "/pdf"
	open := func(index uint32) func() { return func() { w.openPDF(p.Key, file.PDF, index) } }
	if preview == nil || preview.pane != p.Key || preview.document != file.PDF {
		return []Node{PushButton(key+"-open", Button{Label: "Preview PDF", Disabled: w.pdfWorking, Press: open(0)})}
	}
	var nodes []Node
	page := preview.page
	if page != nil && page.total > 1 {
		nodes = append(nodes, HStack(8,
			PushButton(key+"-previous", Button{Label: "Previous page", Disabled: w.pdfWorking || page.index == 0, Press: open(page.index - 1)}),
			PushButton(key+"-next", Button{Label: "Next page", Disabled: w.pdfWorking || page.index >= page.total-1, Press: open(page.index + 1)}),
		).Height(36))
	}
	switch {
	case preview.cancel != nil:
		nodes = append(nodes, Text("Loading PDF page…"))
	case errors.Is(preview.err, errPDFUnavailable):
		nodes = append(nodes, Paragraph("PDF preview is unavailable on this Windows installation.").Height(44))
	case preview.err != nil:
		nodes = append(nodes, Paragraph("Could not preview this PDF page.").Height(44))
	}
	if page != nil {
		label := fmt.Sprintf("Page %d of %d", page.index+1, page.total)
		card := mediaCard{title: label, image: mediaImage{page: page}}
		nodes = append(nodes, Node{kind: mediaNode, key: key + "-page", card: &card}.Height(380))
	}
	return nodes
}
