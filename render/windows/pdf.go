package windows

import (
	"context"
	"errors"
	"image"

	"github.com/DonaldMurillo/gofastr-native/device/files"
	"github.com/DonaldMurillo/gofastr-native/render/internal/winhost"
	"github.com/DonaldMurillo/gofastr-native/render/nativeframe"
)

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

// pdfViewer belongs to the main window. A cancelled request still occupies
// its worker slot until it returns, even if another sheet opens.
type pdfViewer struct {
	current *pdfPreview
	working bool
	decode  winhost.PDFDecode
}

func (v *pdfViewer) clear() {
	if v.current != nil && v.current.cancel != nil {
		v.current.cancel()
	}
	v.current = nil
}

func (v *pdfViewer) reconcile(frame nativeframe.Frame) {
	if p := v.current; p != nil && !winhost.OwnsPDF(frame, p.pane, p.document) {
		v.clear()
	}
}

func (v *pdfViewer) preview(pane string, document *files.Document) *pdfPreview {
	if p := v.current; p != nil && p.pane == pane && p.document == document {
		return p
	}
	return nil
}

func (v *pdfViewer) open(frame func() nativeframe.Frame, pane string, document *files.Document, index uint32, run nativeframe.Runner, changed func()) {
	if v.working || v.decode == nil {
		return
	}
	if f := frame(); f.Busy || !winhost.OwnsPDF(f, pane, document) {
		return
	}
	preview := v.preview(pane, document)
	if preview == nil {
		preview = &pdfPreview{pane: pane, document: document}
	}
	if page := preview.page; (page == nil && index != 0) || (page != nil && (index == page.index || index >= page.total)) {
		return
	}
	cancel, decode := winhost.StartPDFPage(v.decode, document, index)
	preview.cancel, preview.err = cancel, nil
	v.current, v.working = preview, true
	changed()
	run(func() func() {
		bitmap, total, err := decode()
		if err == nil && (bitmap == nil || index >= total) {
			err = errors.New("invalid PDF page result")
		}
		return func() {
			v.working = false
			v.reconcile(frame())
			if v.current == preview {
				preview.cancel, preview.err = nil, err
				if err == nil {
					preview.page = &pdfPage{bitmap: bitmap, index: index, total: total}
				}
			}
			changed()
		}
	})
}
