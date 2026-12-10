package fixtures

import (
	"bytes"
	"fmt"
)

// TwoPagePDF builds a PDF with two solid-color pages and byte-accurate xrefs.
func TwoPagePDF(width, height int) []byte {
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
