// Package camera provides Android and UIKit camera previews with bounded
// zoom, torch, focus, and exposure. Only declared navigation actions reach Go.
// UIKit stills are temporary and local to the preview.
package camera

import (
	"embed"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"unicode"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/extension"
)

// Name is the compiled component capability.
const Name = "gofastr.camera/v1"

// Operation names advertised by camera component adapters under Name.
const (
	OperationZoom     = "zoom"
	OperationTorch    = "torch"
	OperationFocus    = "focus"
	OperationExposure = "exposure"
)

// Control and layout bounds enforced by Go validation.
const (
	MinZoom         = 1.0
	MaxZoom         = 10.0
	MinExposureEV   = -4.0
	MaxExposureEV   = 4.0
	MinHeightDP     = 160
	MaxHeightDP     = 640
	DefaultHeightDP = 320
	MaxLabelBytes   = 128
	MaxActions      = 4
)

// Lens selects which device camera facing to open.
type Lens string

const (
	LensBack  Lens = "back"
	LensFront Lens = "front"
)

// TorchMode controls the camera flash/torch illumination mode.
type TorchMode string

const (
	TorchOff  TorchMode = "off"
	TorchOn   TorchMode = "on"
	TorchAuto TorchMode = "auto"
)

// FocusMode selects autofocus behavior.
type FocusMode string

const (
	FocusContinuousAuto FocusMode = "continuous-auto"
	FocusPoint          FocusMode = "point"
	FocusLocked         FocusMode = "locked"
)

// ExposureMode selects auto-exposure behavior.
type ExposureMode string

const (
	ExposureAuto   ExposureMode = "auto"
	ExposureLocked ExposureMode = "locked"
)

// Focus configures autofocus mode and optional normalized tap-to-focus point.
// PointX and PointY are required and bounded to [0.0, 1.0] if and only if
// Mode is FocusPoint.
type Focus struct {
	Mode   FocusMode `json:"mode"`
	PointX *float64  `json:"pointX,omitempty"`
	PointY *float64  `json:"pointY,omitempty"`
}

// PointFocus constructs a point-focus configuration with normalized [0.0, 1.0]
// preview coordinates.
func PointFocus(x, y float64) Focus {
	px, py := x, y
	return Focus{Mode: FocusPoint, PointX: &px, PointY: &py}
}

// Exposure configures auto-exposure mode and bounded EV compensation.
type Exposure struct {
	Mode           ExposureMode `json:"mode"`
	CompensationEV float64      `json:"compensationEV"`
}

// Action declares an optional keyed navigation button rendered with the camera
// component. The adapter emits opaque event keys ("action." + ID) rather than
// raw route URLs.
type Action struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Destination string `json:"destination"`
}

// Config is an immutable camera controls presentation snapshot.
type Config struct {
	Lens          Lens      `json:"lens"`
	Zoom          float64   `json:"zoom"`
	Torch         TorchMode `json:"torch"`
	Focus         Focus     `json:"focus"`
	Exposure      Exposure  `json:"exposure"`
	AllowZoom     bool      `json:"allowZoom"`
	AllowTorch    bool      `json:"allowTorch"`
	AllowFocus    bool      `json:"allowFocus"`
	AllowExposure bool      `json:"allowExposure"`
	HeightDP      int       `json:"heightDp"`
	Label         string    `json:"label,omitempty"`
	Actions       []Action  `json:"actions,omitempty"`
}

// DefaultConfig returns a valid back-camera configuration with neutral settings
// and all interactive controls enabled.
func DefaultConfig() Config {
	return Config{
		Lens:          LensBack,
		Zoom:          MinZoom,
		Torch:         TorchOff,
		Focus:         Focus{Mode: FocusContinuousAuto},
		Exposure:      Exposure{Mode: ExposureAuto, CompensationEV: 0},
		AllowZoom:     true,
		AllowTorch:    true,
		AllowFocus:    true,
		AllowExposure: true,
		HeightDP:      DefaultHeightDP,
	}
}

//go:embed gofastr-native.extension.json GofastrCamera.java CameraControlState.java
//go:embed GofastrCamera.swift GofastrCameraState.swift GofastrCameraSession.swift
var assets embed.FS

// Definition returns the compiled camera adapter and authoritative Go validator.
func Definition() extension.Definition {
	data, err := assets.ReadFile(extension.ManifestName)
	if err != nil {
		panic(err)
	}
	manifest, err := extension.ParseManifest(data)
	if err != nil {
		panic(err)
	}
	return extension.Definition{
		Manifest:          manifest,
		Assets:            assets,
		ValidateComponent: validate,
	}
}

// Block validates, normalizes zero-value defaults, and freezes cfg into a
// keyed component snapshot.
func Block(id string, cfg Config) (extension.Component, error) {
	if !behavior.SafeToken(id) {
		return extension.Component{}, errors.New("camera: invalid identity")
	}
	normalized := normalize(cfg)
	if err := validateConfig(normalized); err != nil {
		return extension.Component{}, err
	}
	data, err := json.Marshal(normalized)
	if err != nil {
		return extension.Component{}, err
	}
	if len(data) > extension.MaxComponentPayload {
		return extension.Component{}, errors.New("camera: payload exceeds component limit")
	}
	return extension.Component{
		ID:           id,
		Name:         Name,
		Payload:      string(data),
		Destinations: destinations(normalized.Actions),
	}, nil
}

func normalize(cfg Config) Config {
	if cfg.Lens == "" {
		cfg.Lens = LensBack
	}
	if cfg.Zoom == 0 && !math.Signbit(cfg.Zoom) {
		cfg.Zoom = MinZoom
	}
	if cfg.Torch == "" {
		cfg.Torch = TorchOff
	}
	if cfg.Focus.Mode == "" {
		cfg.Focus.Mode = FocusContinuousAuto
	}
	if cfg.Focus.PointX != nil {
		x := *cfg.Focus.PointX
		cfg.Focus.PointX = &x
	}
	if cfg.Focus.PointY != nil {
		y := *cfg.Focus.PointY
		cfg.Focus.PointY = &y
	}
	if cfg.Exposure.Mode == "" {
		cfg.Exposure.Mode = ExposureAuto
	}
	if cfg.HeightDP == 0 {
		cfg.HeightDP = DefaultHeightDP
	}
	if len(cfg.Actions) > 0 {
		cfg.Actions = append([]Action(nil), cfg.Actions...)
	}
	return cfg
}

// wireConfig requires explicit normalized fields on the wire so omitted or
// zero zoom/height/mode values cannot silently pass ValidateComponent.
type wireConfig struct {
	Lens          Lens          `json:"lens"`
	Zoom          *float64      `json:"zoom"`
	Torch         TorchMode     `json:"torch"`
	Focus         *Focus        `json:"focus"`
	Exposure      *wireExposure `json:"exposure"`
	AllowZoom     bool          `json:"allowZoom"`
	AllowTorch    bool          `json:"allowTorch"`
	AllowFocus    bool          `json:"allowFocus"`
	AllowExposure bool          `json:"allowExposure"`
	HeightDP      int           `json:"heightDp"`
	Label         string        `json:"label,omitempty"`
	Actions       []Action      `json:"actions,omitempty"`
}

type wireExposure struct {
	Mode           ExposureMode `json:"mode"`
	CompensationEV *float64     `json:"compensationEV"`
}

func validate(component extension.Component) error {
	if component.Name != Name || !behavior.SafeToken(component.ID) {
		return errors.New("camera: invalid identity")
	}
	var wire wireConfig
	if err := extension.DecodeComponent(component.Payload, &wire); err != nil {
		return err
	}
	if wire.Zoom == nil || wire.Focus == nil || wire.Exposure == nil || wire.Exposure.CompensationEV == nil {
		return errors.New("camera: payload must include zoom, focus, and exposure")
	}
	cfg := Config{
		Lens:          wire.Lens,
		Zoom:          *wire.Zoom,
		Torch:         wire.Torch,
		Focus:         *wire.Focus,
		Exposure:      Exposure{Mode: wire.Exposure.Mode, CompensationEV: *wire.Exposure.CompensationEV},
		AllowZoom:     wire.AllowZoom,
		AllowTorch:    wire.AllowTorch,
		AllowFocus:    wire.AllowFocus,
		AllowExposure: wire.AllowExposure,
		HeightDP:      wire.HeightDP,
		Label:         wire.Label,
		Actions:       wire.Actions,
	}
	if err := validateConfig(cfg); err != nil {
		return err
	}
	if !maps.Equal(component.Destinations, destinations(cfg.Actions)) {
		return errors.New("camera: navigation events do not match actions")
	}
	return nil
}

func validateConfig(cfg Config) error {
	switch cfg.Lens {
	case LensBack, LensFront:
	default:
		return errors.New("camera: invalid lens")
	}
	if !bounded(cfg.Zoom, MinZoom, MaxZoom) {
		return errors.New("camera: zoom out of range")
	}
	switch cfg.Torch {
	case TorchOff, TorchOn, TorchAuto:
	default:
		return errors.New("camera: invalid torch mode")
	}
	switch cfg.Focus.Mode {
	case FocusContinuousAuto, FocusLocked:
		if cfg.Focus.PointX != nil || cfg.Focus.PointY != nil {
			return errors.New("camera: focus point is only valid with point focus mode")
		}
	case FocusPoint:
		if cfg.Focus.PointX == nil || cfg.Focus.PointY == nil ||
			!bounded(*cfg.Focus.PointX, 0, 1) || !bounded(*cfg.Focus.PointY, 0, 1) {
			return errors.New("camera: point focus requires normalized pointX and pointY in [0, 1]")
		}
	default:
		return errors.New("camera: invalid focus mode")
	}
	switch cfg.Exposure.Mode {
	case ExposureAuto, ExposureLocked:
	default:
		return errors.New("camera: invalid exposure mode")
	}
	if !bounded(cfg.Exposure.CompensationEV, MinExposureEV, MaxExposureEV) {
		return errors.New("camera: exposure compensation out of range")
	}
	if cfg.HeightDP < MinHeightDP || cfg.HeightDP > MaxHeightDP {
		return errors.New("camera: preview height out of range")
	}
	if !validText(cfg.Label, MaxLabelBytes) {
		return errors.New("camera: invalid accessible label")
	}
	if len(cfg.Actions) > MaxActions {
		return errors.New("camera: too many actions")
	}
	seen := make(map[string]bool, len(cfg.Actions))
	for _, action := range cfg.Actions {
		if !behavior.SafeToken(action.ID) || len(action.ID) > 64 || seen[action.ID] ||
			action.Label == "" || !validText(action.Label, 64) ||
			action.Destination == "" || len(action.Destination) > 4096 {
			return errors.New("camera: invalid action")
		}
		seen[action.ID] = true
	}
	return nil
}

func bounded(value, min, max float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= min && value <= max
}

func validText(value string, limit int) bool {
	if !utf8.ValidString(value) || len(value) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func destinations(actions []Action) map[string]string {
	if len(actions) == 0 {
		return nil
	}
	result := make(map[string]string, len(actions))
	for _, action := range actions {
		result["action."+action.ID] = action.Destination
	}
	return result
}
