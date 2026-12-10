package nativeui

import "github.com/DonaldMurillo/gofastr-native/device/files"

// PrintPDFOperation opens the system print dialog for a bounded local PDF.
const PrintPDFOperation = "pdf"

// PrintRequest contains an app-owned PDF snapshot. Resolve and authorize any
// attachment handle in the action before constructing the request.
type PrintRequest struct {
	PDF files.Document `json:"pdf"`
}

// Validate checks the transfer without opening the print dialog.
func (request PrintRequest) Validate() error { return request.PDF.ValidatePDF() }
