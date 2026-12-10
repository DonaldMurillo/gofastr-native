//go:build !windows

package desktop

func platformPDFDecoder() pdfDecoder { return nil }
