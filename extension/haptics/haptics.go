// Package haptics provides a compiled haptic feedback service extension.
//
// Register Definition with nativeui.NewWithExtensions and play feedback
// through Service and nativeui.ServiceRequest.Extension. A completed outcome
// is decoded with DecodeResult; Result.Played reports whether the device
// could play it, which is false on hardware without a haptic actuator, in a
// browser without the Vibration API, or when the app is not in the
// foreground.
//
// The iOS adapter uses UIImpactFeedbackGenerator,
// UISelectionFeedbackGenerator and UINotificationFeedbackGenerator. The
// Android adapter uses View haptic feedback constants and, for an explicit
// intensity, VibrationEffect. The WebView adapter uses navigator.vibrate.
package haptics

import (
	"embed"
	"encoding/json"
	"errors"
	"math"

	"github.com/DonaldMurillo/gofastr-native/extension"
	"github.com/DonaldMurillo/gofastr-native/extension/webassets"
)

// Name is the versioned compiled service capability identity.
const Name = "gofastr.haptics/v1"

// Style names one platform feedback pattern.
type Style string

const (
	// Light, Medium, Heavy, Rigid and Soft are impact styles. Only these
	// accept an Intensity.
	Light  Style = "light"
	Medium Style = "medium"
	Heavy  Style = "heavy"
	Rigid  Style = "rigid"
	Soft   Style = "soft"
	// Selection marks a change of selection, such as a picker tick.
	Selection Style = "selection"
	// Success, Warning and Error report the outcome of a task.
	Success Style = "success"
	Warning Style = "warning"
	Error   Style = "error"
)

// Styles lists every accepted style in a stable order.
var Styles = []Style{Light, Medium, Heavy, Rigid, Soft, Selection, Success, Warning, Error}

//go:embed gofastr-native.extension.json GofastrHaptics.swift GofastrHaptics.java haptics.js
var assets embed.FS

func init() { webassets.Register(Definition()) }

// Request asks for one haptic feedback event.
type Request struct {
	Style Style `json:"style"`
	// Intensity scales an impact style from 0 (exclusive) to 1. Zero means
	// the platform default. Selection and notification styles have no
	// intensity on any platform, so a non-zero value is rejected for them.
	Intensity float64 `json:"intensity,omitempty"`
}

// Result is the validated outcome of a completed request.
type Result struct {
	Played bool `json:"played"`
}

// Definition returns the compiled extension manifest, the embedded Swift,
// Java and JavaScript adapters, and the authoritative Go validators.
func Definition() extension.Definition {
	content, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(content)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest:        manifest,
		Assets:          assets,
		ValidateService: validateService,
		AcceptService:   acceptService,
	}
}

// Service validates req and builds the typed operation for
// nativeui.ServiceRequest.Extension.
func Service(req Request) (*extension.ServiceOperation, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return &extension.ServiceOperation{Name: Name, Payload: string(payload)}, nil
}

// DecodeResult strictly decodes a completed result. It rejects unknown
// fields, trailing JSON and a missing "played" field.
func DecodeResult(raw string) (Result, error) {
	if len(raw) > extension.MaxServiceResult {
		return Result{}, errors.New("haptics: result exceeds the service result limit")
	}
	var wire struct {
		Played *bool `json:"played"`
	}
	if err := extension.Decode(raw, &wire); err != nil {
		return Result{}, errors.New("haptics: invalid result payload")
	}
	if wire.Played == nil {
		return Result{}, errors.New("haptics: result requires played")
	}
	return Result{Played: *wire.Played}, nil
}

// Validate checks the style and the intensity bounds.
func (req Request) Validate() error {
	if !req.Style.valid() {
		return errors.New("haptics: unknown style")
	}
	if math.IsNaN(req.Intensity) || math.IsInf(req.Intensity, 0) || req.Intensity < 0 || req.Intensity > 1 {
		return errors.New("haptics: intensity must be between 0 and 1")
	}
	if req.Intensity != 0 && !req.Style.Impact() {
		return errors.New("haptics: intensity applies only to impact styles")
	}
	return nil
}

// Impact reports whether the style is an impact style that takes an intensity.
func (style Style) Impact() bool {
	switch style {
	case Light, Medium, Heavy, Rigid, Soft:
		return true
	}
	return false
}

func (style Style) valid() bool {
	for _, known := range Styles {
		if style == known {
			return true
		}
	}
	return false
}

func decodeRequest(op extension.ServiceOperation) (Request, error) {
	if op.Name != Name {
		return Request{}, errors.New("haptics: unexpected extension identity")
	}
	var req Request
	if err := extension.Decode(op.Payload, &req); err != nil {
		return Request{}, errors.New("haptics: invalid request payload")
	}
	return req, req.Validate()
}

func validateService(op extension.ServiceOperation) error {
	_, err := decodeRequest(op)
	return err
}

func acceptService(op extension.ServiceOperation, raw string) error {
	if _, err := decodeRequest(op); err != nil {
		return err
	}
	_, err := DecodeResult(raw)
	return err
}
