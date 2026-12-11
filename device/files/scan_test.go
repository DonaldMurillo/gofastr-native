package files

import "testing"

func TestDocumentScanValidate(t *testing.T) {
	for _, tc := range []struct {
		name string
		scan DocumentScan
		ok   bool
	}{
		{"minimum bounds", DocumentScan{MaxPages: 1, MaxBytes: 1}, true},
		{"typical scan", DocumentScan{MaxPages: 4, MaxBytes: 4 << 20}, true},
		{"maximum bounds", DocumentScan{MaxPages: MaxScanPages, MaxBytes: MaxScanBytes}, true},
		{"zero pages", DocumentScan{MaxPages: 0, MaxBytes: 1}, false},
		{"negative pages", DocumentScan{MaxPages: -1, MaxBytes: 1}, false},
		{"too many pages", DocumentScan{MaxPages: MaxScanPages + 1, MaxBytes: 1}, false},
		{"zero bytes", DocumentScan{MaxPages: 1, MaxBytes: 0}, false},
		{"negative bytes", DocumentScan{MaxPages: 1, MaxBytes: -1}, false},
		{"too many bytes", DocumentScan{MaxPages: 1, MaxBytes: MaxScanBytes + 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.scan.Validate(); (err == nil) != tc.ok {
				t.Errorf("%+v: Validate() = %v, want ok=%t", tc.scan, err, tc.ok)
			}
		})
	}
}

func TestDocumentScanAccept(t *testing.T) {
	scan := DocumentScan{MaxPages: 2, MaxBytes: 1024}
	for _, tc := range []struct {
		name, mediaType string
		ok              bool
	}{
		{"scan.pdf", "application/pdf", true},
		{"SCAN.PDF", "application/pdf", false},
		{"other.pdf", "application/pdf", false},
		{"../scan.pdf", "application/pdf", false},
		{"dir/scan.pdf", "application/pdf", false},
		{"", "application/pdf", false},
		{"scan.pdf", "application/pdf; charset=utf-8", false},
		{"scan.pdf", "image/jpeg", false},
		{"scan.pdf", "application/octet-stream", false},
		{"scan.pdf", "", false},
	} {
		if err := scan.Accept(tc.name, tc.mediaType); (err == nil) != tc.ok {
			t.Errorf("Accept(%q, %q) = %v, want ok=%t", tc.name, tc.mediaType, err, tc.ok)
		}
	}
}
