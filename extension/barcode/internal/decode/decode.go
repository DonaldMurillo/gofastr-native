// Package decode reads one scanner/v1 symbology from a bounded image.
package decode

import (
	"errors"
	"image"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/device/scanner"
	"github.com/fabiomarini/zxinggo"
	"github.com/fabiomarini/zxinggo/binarizer"
	"github.com/fabiomarini/zxinggo/pdf417"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/aztec"
	"github.com/makiuchi-d/gozxing/datamatrix"
	"github.com/makiuchi-d/gozxing/oned"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// MaxDimension bounds each side of the decoded image in pixels.
const MaxDimension = 2048

// ErrNotFound means the image held no code in a requested, supported symbology.
var ErrNotFound = errors.New("barcode: no supported code found")

// readers lists the symbologies gozxing can decode, two-dimensional codes
// first. The PDF417 reader runs separately.
var readers = []struct {
	symbologies []scanner.Symbology
	reader      func(hints map[gozxing.DecodeHintType]interface{}) gozxing.Reader
}{
	{[]scanner.Symbology{scanner.QR}, func(map[gozxing.DecodeHintType]interface{}) gozxing.Reader { return qrcode.NewQRCodeReader() }},
	{[]scanner.Symbology{scanner.DataMatrix}, func(map[gozxing.DecodeHintType]interface{}) gozxing.Reader { return datamatrix.NewDataMatrixReader() }},
	{[]scanner.Symbology{scanner.Aztec}, func(map[gozxing.DecodeHintType]interface{}) gozxing.Reader { return aztec.NewAztecReader() }},
	// UPC-A is left out of the possible formats, so it reads as EAN-13 with a
	// leading zero, the value iOS reports for the same code.
	{[]scanner.Symbology{scanner.EAN13, scanner.EAN8, scanner.UPCE}, oned.NewMultiFormatUPCEANReader},
	{[]scanner.Symbology{scanner.Code128}, func(map[gozxing.DecodeHintType]interface{}) gozxing.Reader { return oned.NewCode128Reader() }},
	{[]scanner.Symbology{scanner.Code93}, func(map[gozxing.DecodeHintType]interface{}) gozxing.Reader { return oned.NewCode93Reader() }},
	{[]scanner.Symbology{scanner.Code39}, func(map[gozxing.DecodeHintType]interface{}) gozxing.Reader { return oned.NewCode39Reader() }},
	{[]scanner.Symbology{scanner.ITF14}, func(map[gozxing.DecodeHintType]interface{}) gozxing.Reader { return oned.NewITFReader() }},
}

var formats = map[gozxing.BarcodeFormat]scanner.Symbology{
	gozxing.BarcodeFormat_QR_CODE: scanner.QR, gozxing.BarcodeFormat_DATA_MATRIX: scanner.DataMatrix,
	gozxing.BarcodeFormat_AZTEC:  scanner.Aztec,
	gozxing.BarcodeFormat_EAN_13: scanner.EAN13, gozxing.BarcodeFormat_EAN_8: scanner.EAN8, gozxing.BarcodeFormat_UPC_E: scanner.UPCE,
	gozxing.BarcodeFormat_CODE_128: scanner.Code128, gozxing.BarcodeFormat_CODE_93: scanner.Code93,
	gozxing.BarcodeFormat_CODE_39: scanner.Code39, gozxing.BarcodeFormat_ITF: scanner.ITF14,
}

var upcean = map[scanner.Symbology]gozxing.BarcodeFormat{
	scanner.EAN13: gozxing.BarcodeFormat_EAN_13, scanner.EAN8: gozxing.BarcodeFormat_EAN_8, scanner.UPCE: gozxing.BarcodeFormat_UPC_E,
}

// Supported is the subset of requested symbologies this decoder reads. An
// empty request means every supported symbology.
func Supported(request scanner.Request) []scanner.Symbology {
	var result []scanner.Symbology
	for _, entry := range readers {
		for _, symbology := range entry.symbologies {
			if len(request.Symbologies) == 0 || contains(request.Symbologies, symbology) {
				result = append(result, symbology)
			}
		}
	}
	if len(request.Symbologies) == 0 || contains(request.Symbologies, scanner.PDF417) {
		result = append(result, scanner.PDF417)
	}
	return result
}

type rotatableLuminanceSource struct {
	gozxing.LuminanceSource
	pixels    []byte
	dataWidth int
	left      int
	top       int
}

func newRotatableLuminanceSource(pixels []byte, width, height int) (gozxing.LuminanceSource, error) {
	base, err := gozxing.NewPlanarYUVLuminanceSource(pixels, width, height, 0, 0, width, height, false)
	if err != nil {
		return nil, err
	}
	return &rotatableLuminanceSource{
		LuminanceSource: base,
		pixels:          pixels,
		dataWidth:       width,
	}, nil
}

func (s *rotatableLuminanceSource) IsRotateSupported() bool {
	return true
}

func (s *rotatableLuminanceSource) Invert() gozxing.LuminanceSource {
	return gozxing.LuminanceSourceInvert(s)
}

func (s *rotatableLuminanceSource) Crop(left, top, width, height int) (gozxing.LuminanceSource, error) {
	cropped, err := s.LuminanceSource.Crop(left, top, width, height)
	if err != nil {
		return nil, err
	}
	return &rotatableLuminanceSource{
		LuminanceSource: cropped,
		pixels:          s.pixels,
		dataWidth:       s.dataWidth,
		left:            s.left + left,
		top:             s.top + top,
	}, nil
}

func (s *rotatableLuminanceSource) RotateCounterClockwise() (gozxing.LuminanceSource, error) {
	width := s.GetWidth()
	height := s.GetHeight()
	rotated := make([]byte, width*height)
	for j := 0; j < width; j++ {
		x := s.left + width - 1 - j
		rowOff := j * height
		for i := 0; i < height; i++ {
			rotated[rowOff+i] = s.pixels[(s.top+i)*s.dataWidth+x]
		}
	}
	return newRotatableLuminanceSource(rotated, height, width)
}

// Luminance decodes one row-major luminance byte per pixel.
func Luminance(request scanner.Request, pixels []byte, width, height int) (scanner.Result, error) {
	if err := request.Validate(); err != nil {
		return scanner.Result{}, err
	}
	if !validDimensions(width, height) || len(pixels) != width*height {
		return scanner.Result{}, errors.New("barcode: invalid luminance dimensions")
	}
	source, err := newRotatableLuminanceSource(pixels, width, height)
	if err != nil {
		return scanner.Result{}, err
	}
	return decodeSource(request, source)
}

// Image searches a bounded image for one code the request accepts. It does
// not execute or open anything encoded in the image.
func Image(request scanner.Request, img image.Image) (scanner.Result, error) {
	if err := request.Validate(); err != nil {
		return scanner.Result{}, err
	}
	if img == nil || !validDimensions(img.Bounds().Dx(), img.Bounds().Dy()) {
		return scanner.Result{}, errors.New("barcode: invalid image dimensions")
	}
	var source gozxing.LuminanceSource
	if gray, ok := img.(*image.Gray); ok && gray.Stride == gray.Rect.Dx() && len(gray.Pix) == gray.Rect.Dx()*gray.Rect.Dy() {
		var err error
		source, err = newRotatableLuminanceSource(gray.Pix, gray.Rect.Dx(), gray.Rect.Dy())
		if err != nil {
			return scanner.Result{}, err
		}
	} else {
		source = gozxing.NewLuminanceSourceFromImage(img)
	}
	return decodeSource(request, source)
}

func decodeHints(wanted []scanner.Symbology) map[gozxing.DecodeHintType]interface{} {
	var possible []gozxing.BarcodeFormat
	for _, symbology := range wanted {
		if format, ok := upcean[symbology]; ok {
			possible = append(possible, format)
		}
	}
	return map[gozxing.DecodeHintType]interface{}{
		gozxing.DecodeHintType_TRY_HARDER:       true,
		gozxing.DecodeHintType_POSSIBLE_FORMATS: possible,
		gozxing.DecodeHintType_ALLOWED_LENGTHS:  []int{14},
	}
}

func decodeWithReader(
	request scanner.Request,
	wanted []scanner.Symbology,
	bitmap *gozxing.BinaryBitmap,
	reader gozxing.Reader,
	hints map[gozxing.DecodeHintType]interface{},
) (scanner.Result, bool, error) {
	decoded, err := reader.Decode(bitmap, hints)
	if err != nil {
		return scanner.Result{}, false, nil
	}
	symbology, ok := formats[decoded.GetBarcodeFormat()]
	if !ok || !contains(wanted, symbology) {
		return scanner.Result{}, false, nil
	}
	text := decoded.GetText()
	// The ITF reader accepts any length above the longest allowed one,
	// so a longer generic ITF code is not ITF-14.
	if symbology == scanner.ITF14 && len(text) != 14 {
		return scanner.Result{}, false, nil
	}
	if symbology == scanner.Code128 {
		if text, err = gs1(reader, bitmap, decoded); err != nil {
			return scanner.Result{}, false, err
		}
	}
	result := scanner.Result{Value: text, Symbology: symbology}
	if request.Accept(result) != nil {
		return scanner.Result{}, false, nil
	}
	return result, true, nil
}

func decodePDF417(request scanner.Request, source gozxing.LuminanceSource) (scanner.Result, bool) {
	width, height := source.GetWidth(), source.GetHeight()
	gray := &image.Gray{Pix: source.GetMatrix(), Stride: width, Rect: image.Rect(0, 0, width, height)}
	pdfBitmap := zxinggo.NewBinaryBitmap(binarizer.NewHybrid(zxinggo.NewGrayImageLuminanceSource(gray)))
	decoded, err := pdf417.NewPDF417Reader().Decode(pdfBitmap, &zxinggo.DecodeOptions{TryHarder: true})
	if err != nil {
		return scanner.Result{}, false
	}
	result := scanner.Result{Value: decoded.Text, Symbology: scanner.PDF417}
	return result, request.Accept(result) == nil
}

func decodeSource(request scanner.Request, source gozxing.LuminanceSource) (scanner.Result, error) {
	wanted := Supported(request)
	if len(wanted) == 0 {
		return scanner.Result{}, ErrNotFound
	}
	bitmap, err := gozxing.NewBinaryBitmap(gozxing.NewHybridBinarizer(source))
	if err != nil {
		return scanner.Result{}, err
	}
	hints := decodeHints(wanted)
	for _, entry := range readers {
		if !overlaps(entry.symbologies, wanted) {
			continue
		}
		result, ok, err := decodeWithReader(request, wanted, bitmap, entry.reader(hints), hints)
		if err != nil {
			return scanner.Result{}, err
		}
		if ok {
			return result, nil
		}
	}
	if contains(wanted, scanner.PDF417) {
		if result, ok := decodePDF417(request, source); ok {
			return result, nil
		}
	}
	return scanner.Result{}, ErrNotFound
}

// gs1 keeps GS1-128 structure: a leading FNC1 becomes the "]C1" symbology
// identifier and later FNC1 codewords become GS (0x1d) field separators.
func gs1(reader gozxing.Reader, bitmap *gozxing.BinaryBitmap, decoded *gozxing.Result) (string, error) {
	const fnc1 = 102
	// Codewords include start, data, checksum, and stop.
	raw := decoded.GetRawBytes()
	if len(raw) < 5 || raw[1] != fnc1 {
		return decoded.GetText(), nil
	}
	again, err := reader.Decode(bitmap, map[gozxing.DecodeHintType]interface{}{
		gozxing.DecodeHintType_TRY_HARDER: true,
		gozxing.DecodeHintType_ASSUME_GS1: true,
	})
	if err != nil {
		return "", err
	}
	text := again.GetText()
	if raw[len(raw)-2] == fnc1 {
		// gozxing decodes a checksum codeword equal to FNC1 as a separator.
		text = strings.TrimSuffix(text, "\x1d")
	}
	return text, nil
}

func validDimensions(width, height int) bool {
	return width > 0 && height > 0 && width <= MaxDimension && height <= MaxDimension
}

func contains(values []scanner.Symbology, value scanner.Symbology) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

func overlaps(first, second []scanner.Symbology) bool {
	for _, value := range first {
		if contains(second, value) {
			return true
		}
	}
	return false
}
