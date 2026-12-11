package files

import "errors"

const (
	// MaxScanPages bounds the number of camera captures in one scan.
	MaxScanPages = 8
	// MaxScanBytes bounds the size of the resulting PDF snapshot.
	MaxScanBytes = 16 << 20
)

// DocumentScan asks the renderer to capture up to MaxPages pages with the
// camera and return a single PDF. MaxBytes is the application's PDF byte limit.
type DocumentScan struct {
	MaxPages int   `json:"maxPages"`
	MaxBytes int64 `json:"maxBytes"`
}

func (scan DocumentScan) Validate() error {
	if scan.MaxPages < 1 || scan.MaxPages > MaxScanPages || scan.MaxBytes < 1 || scan.MaxBytes > MaxScanBytes {
		return errors.New("files: invalid document scan limits")
	}
	return nil
}

// Accept checks the fixed metadata of a scan before the bridge opens a snapshot.
func (scan DocumentScan) Accept(name, mediaType string) error {
	if name != "scan.pdf" || mediaType != "application/pdf" {
		return errors.New("files: invalid scanned document metadata")
	}
	return nil
}
