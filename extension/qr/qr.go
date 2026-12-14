// Package qr provides a compiled QR code component.
//
// Go encodes the QR symbol: Block runs the encoder and puts the finished
// module matrix in the component payload. The iOS (Core Graphics), Android
// (Canvas) and WebView (SVG) adapters only paint that matrix, so every
// platform shows the same modules for the same Data, with no platform QR
// library in the path.
//
// Validation recomputes the matrix from Data and Correction and rejects a
// payload whose matrix differs, so a renderer never paints modules Go did not
// produce.
package qr

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode/decoder"
	"github.com/makiuchi-d/gozxing/qrcode/encoder"
)

// Name is the compiled component capability.
const Name = "gofastr.qr/v1"

// Bounds and defaults for Payload.
const (
	MaxDataBytes    = 2048
	MaxCaptionBytes = 256
	// Size is the side of the square, quiet zone included, in points (iOS),
	// dp (Android) or CSS pixels (WebView). A narrower container shrinks it.
	MinSize     = 64
	MaxSize     = 1024
	DefaultSize = 256
	// QuietZone is the light margin around the symbol, in modules.
	MaxQuietZone     = 8
	DefaultQuietZone = 4
	// NoQuietZone asks Block for a zero-module margin; zero means DefaultQuietZone.
	NoQuietZone = -1
	// MinContrast is the smallest WCAG contrast ratio between LightHex and
	// DarkHex that Block accepts. Scanners need a dark symbol on a light field.
	MinContrast = 3.0
)

// Default colors.
const (
	DefaultDarkHex  = "#000000"
	DefaultLightHex = "#FFFFFF"
)

// Correction is the QR error correction level.
type Correction string

// Error correction levels, from about 7% to about 30% recoverable damage.
const (
	CorrectionL Correction = "L"
	CorrectionM Correction = "M"
	CorrectionQ Correction = "Q"
	CorrectionH Correction = "H"
)

// Payload is one QR code snapshot.
//
// Set Data and, optionally, the presentation fields. Block fills defaults and
// computes MatrixSize and Matrix; values the caller puts there are replaced.
type Payload struct {
	// Data is the encoded text: 1 to MaxDataBytes bytes of UTF-8 without NUL.
	// ASCII is encoded as is; other text is encoded as UTF-8 with an ECI
	// marker. A long Data may not fit at the higher correction levels.
	Data string `json:"data"`
	// Caption is optional plain text shown under the code and used as its
	// accessibility label.
	Caption string `json:"caption,omitempty"`
	// DarkHex and LightHex are #RRGGBB colors. Empty means black and white.
	DarkHex  string `json:"darkHex"`
	LightHex string `json:"lightHex"`
	// Size is MinSize to MaxSize. Zero means DefaultSize.
	Size int `json:"size"`
	// QuietZone is 0 to MaxQuietZone modules. Zero means DefaultQuietZone;
	// pass NoQuietZone for no margin.
	QuietZone int `json:"quietZone"`
	// Correction is L, M, Q or H. Empty means M.
	Correction Correction `json:"correction"`
	// MatrixSize is the number of modules per side (21 to 177).
	MatrixSize int `json:"matrixSize"`
	// Matrix holds MatrixSize*MatrixSize characters in row-major order from
	// the top-left module: '1' is dark, '0' is light. Quiet zone not included.
	Matrix string `json:"matrix"`
}

var hexColor = regexp.MustCompile(`^#[0-9A-F]{6}$`)

//go:embed gofastr-native.extension.json GofastrQR.swift GofastrQR.java qr.js
var assets embed.FS

func init() { webassets.Register(Definition()) }

// Definition returns the renderer adapters and authoritative Go validation.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{Manifest: manifest, Assets: assets, ValidateComponent: validate}
}

// Block fills defaults, validates p, encodes the QR matrix and freezes the
// component. The component emits no events.
func Block(id string, p Payload) (extension.Component, error) {
	if !behavior.SafeToken(id) {
		return extension.Component{}, errors.New("qr: invalid identity")
	}
	p = normalize(p)
	if err := validateFields(p); err != nil {
		return extension.Component{}, err
	}
	size, matrix, err := Encode(p.Data, p.Correction)
	if err != nil {
		return extension.Component{}, err
	}
	p.MatrixSize, p.Matrix = size, matrix
	data, err := json.Marshal(p)
	if err != nil {
		return extension.Component{}, err
	}
	if len(data) > extension.MaxComponentPayload {
		return extension.Component{}, errors.New("qr: payload exceeds component limit")
	}
	return extension.Component{ID: id, Name: Name, Payload: string(data)}, nil
}

// Encode returns the module matrix for data at the given correction level:
// the modules per side and a row-major string of '1' (dark) and '0' (light).
// The result is deterministic for the same inputs.
func Encode(data string, correction Correction) (int, string, error) {
	if !validData(data) {
		return 0, "", errors.New("qr: data must be 1 to 2048 bytes of UTF-8 without NUL")
	}
	level, ok := levels[correction]
	if !ok {
		return 0, "", errors.New("qr: correction must be L, M, Q or H")
	}
	var hints map[gozxing.EncodeHintType]interface{}
	if !ascii(data) {
		hints = map[gozxing.EncodeHintType]interface{}{gozxing.EncodeHintType_CHARACTER_SET: "UTF-8"}
	}
	code, err := encoder.Encoder_encode(data, level, hints)
	if err != nil {
		return 0, "", fmt.Errorf("qr: data does not fit a QR code at correction level %s", correction)
	}
	matrix := code.GetMatrix()
	side := matrix.GetWidth()
	if side < 21 || side > 177 || matrix.GetHeight() != side {
		return 0, "", errors.New("qr: encoder returned an invalid matrix")
	}
	var out strings.Builder
	out.Grow(side * side)
	for _, row := range matrix.GetArray() {
		for _, module := range row {
			if module == 1 {
				out.WriteByte('1')
			} else {
				out.WriteByte('0')
			}
		}
	}
	return side, out.String(), nil
}

var levels = map[Correction]decoder.ErrorCorrectionLevel{
	CorrectionL: decoder.ErrorCorrectionLevel_L,
	CorrectionM: decoder.ErrorCorrectionLevel_M,
	CorrectionQ: decoder.ErrorCorrectionLevel_Q,
	CorrectionH: decoder.ErrorCorrectionLevel_H,
}

func normalize(p Payload) Payload {
	if p.Size == 0 {
		p.Size = DefaultSize
	}
	switch p.QuietZone {
	case 0:
		p.QuietZone = DefaultQuietZone
	case NoQuietZone:
		p.QuietZone = 0
	}
	if p.Correction == "" {
		p.Correction = CorrectionM
	}
	if p.DarkHex == "" {
		p.DarkHex = DefaultDarkHex
	}
	if p.LightHex == "" {
		p.LightHex = DefaultLightHex
	}
	p.DarkHex, p.LightHex = strings.ToUpper(p.DarkHex), strings.ToUpper(p.LightHex)
	p.MatrixSize, p.Matrix = 0, ""
	return p
}

// validateFields checks a normalized payload, apart from the matrix.
func validateFields(p Payload) error {
	if !validData(p.Data) {
		return errors.New("qr: data must be 1 to 2048 bytes of UTF-8 without NUL")
	}
	if !uitext.Plain(p.Caption, MaxCaptionBytes) {
		return errors.New("qr: caption must be plain text of at most 256 bytes")
	}
	if p.Size < MinSize || p.Size > MaxSize {
		return errors.New("qr: size must be between 64 and 1024")
	}
	if p.QuietZone < 0 || p.QuietZone > MaxQuietZone {
		return errors.New("qr: quiet zone must be between 0 and 8 modules")
	}
	if _, ok := levels[p.Correction]; !ok {
		return errors.New("qr: correction must be L, M, Q or H")
	}
	if !hexColor.MatchString(p.DarkHex) || !hexColor.MatchString(p.LightHex) {
		return errors.New("qr: colors must be #RRGGBB")
	}
	dark, light := luminance(p.DarkHex), luminance(p.LightHex)
	if dark >= light || (light+0.05)/(dark+0.05) < MinContrast {
		return errors.New("qr: the dark color must be darker than the light color with a contrast of at least 3:1")
	}
	return nil
}

func validate(component extension.Component) error {
	if component.Name != Name || !behavior.SafeToken(component.ID) {
		return errors.New("qr: invalid identity")
	}
	if len(component.Destinations) != 0 {
		return errors.New("qr: the component emits no events")
	}
	var p Payload
	if err := extension.DecodeComponent(component.Payload, &p); err != nil {
		return err
	}
	if err := validateFields(p); err != nil {
		return err
	}
	size, matrix, err := Encode(p.Data, p.Correction)
	if err != nil {
		return err
	}
	if p.MatrixSize != size || p.Matrix != matrix {
		return errors.New("qr: matrix does not match the data")
	}
	return nil
}

func validData(data string) bool {
	return data != "" && uitext.NoNUL(data, MaxDataBytes)
}

func ascii(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// luminance is the WCAG relative luminance of a validated #RRGGBB color.
func luminance(hex string) float64 {
	channel := func(offset int) float64 {
		value, _ := strconv.ParseUint(hex[offset:offset+2], 16, 8)
		c := float64(value) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(1) + 0.7152*channel(3) + 0.0722*channel(5)
}
