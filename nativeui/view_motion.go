package nativeui

import (
	"errors"
	"fmt"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

const (
	maxMotionSnapPoints = 8
	maxMotionBindings   = 16
	maxMotionCoord      = 2048
)

// ViewMotion declares UI-thread gesture-to-property bindings and velocity-aware
// spring snapping driven natively without per-frame Go round-trips.
type ViewMotion struct {
	// Axis selects "x", "y", "both" (pan gesture driver), or "press" (touch down/up driver).
	Axis string `json:"axis"`
	// MinX, MaxX, MinY, MaxY bound translation in logical points.
	MinX float64 `json:"minX,omitempty"`
	MaxX float64 `json:"maxX,omitempty"`
	MinY float64 `json:"minY,omitempty"`
	MaxY float64 `json:"maxY,omitempty"`
	// RubberBand applies asymptotic resistance past the translation bounds.
	RubberBand bool `json:"rubberBand,omitempty"`
	// SnapPoints lists named settle coordinates for pan gestures.
	SnapPoints []MotionSnap `json:"snapPoints,omitempty"`
	// InitialSnapID optionally positions the node at a named snap point on first mount.
	InitialSnapID string `json:"initialSnapId,omitempty"`
	// OnSnap dispatches once when a pan gesture settles onto a snap point,
	// merging "snapId", "x", and "y" into Values.
	OnSnap *ViewAction `json:"onSnap,omitempty"`
	// Bindings map live gesture state to visual properties on self or keyed targets.
	Bindings []MotionBinding `json:"bindings,omitempty"`
	// SpringDamping controls settle damping (0 = default 0.78, or 0.1..1.0).
	SpringDamping float64 `json:"springDamping,omitempty"`
	// SpringDurationMs controls settle duration (0 = default 280, or 50..3000).
	SpringDurationMs int `json:"springDurationMs,omitempty"`
}

// MotionSnap names a settle coordinate for a ViewMotion pan driver.
type MotionSnap struct {
	ID string  `json:"id"`
	X  float64 `json:"x,omitempty"`
	Y  float64 `json:"y,omitempty"`
}

// MotionBinding linearly maps a gesture driver input over [InputMin, InputMax]
// to a target visual property over [OutputMin, OutputMax] on the UI thread.
type MotionBinding struct {
	// TargetID selects a keyed View node ID in the same view tree; empty targets self.
	TargetID string `json:"targetId,omitempty"`
	// Input selects "tx", "ty", "progress", or "press".
	Input string `json:"input"`
	// Property selects "opacity", "scale", "rotationDeg", "offsetX", or "offsetY".
	Property  string  `json:"property"`
	InputMin  float64 `json:"inputMin"`
	InputMax  float64 `json:"inputMax"`
	OutputMin float64 `json:"outputMin"`
	OutputMax float64 `json:"outputMax"`
	Clamp     bool    `json:"clamp,omitempty"`
}

// WithMotion returns a copy of v with a UI-thread ViewMotion driver attached.
func (v View) WithMotion(m ViewMotion) View {
	var g ViewGestures
	if v.Gestures != nil {
		g = *v.Gestures
	}
	cp := m
	g.Motion = &cp
	v.Gestures = &g
	return v
}

func validateViewMotion(m ViewMotion, actions map[string]Handle) error {
	switch m.Axis {
	case "x", "y", "both", "press":
	default:
		return fmt.Errorf("nativeui: unsupported motion axis %q", m.Axis)
	}
	if !validRange(m.MinX, -maxMotionCoord, maxMotionCoord) || !validRange(m.MaxX, -maxMotionCoord, maxMotionCoord) || m.MinX > m.MaxX {
		return errors.New("nativeui: invalid motion X bounds")
	}
	if !validRange(m.MinY, -maxMotionCoord, maxMotionCoord) || !validRange(m.MaxY, -maxMotionCoord, maxMotionCoord) || m.MinY > m.MaxY {
		return errors.New("nativeui: invalid motion Y bounds")
	}
	if len(m.SnapPoints) > maxMotionSnapPoints {
		return errors.New("nativeui: too many motion snapPoints")
	}
	if m.Axis == "press" && len(m.SnapPoints) > 0 {
		return errors.New("nativeui: press motion cannot declare snapPoints")
	}
	snapIDs := make(map[string]bool, len(m.SnapPoints))
	for _, snap := range m.SnapPoints {
		if !behavior.SafeToken(snap.ID) {
			return fmt.Errorf("nativeui: invalid motion snapPoint id %q", snap.ID)
		}
		if snapIDs[snap.ID] {
			return fmt.Errorf("nativeui: duplicate motion snapPoint id %q", snap.ID)
		}
		snapIDs[snap.ID] = true
		if !validRange(snap.X, -maxMotionCoord, maxMotionCoord) || !validRange(snap.Y, -maxMotionCoord, maxMotionCoord) {
			return errors.New("nativeui: motion snapPoint coordinates out of range")
		}
	}
	if m.InitialSnapID != "" && !snapIDs[m.InitialSnapID] {
		return fmt.Errorf("nativeui: unknown motion initialSnapId %q", m.InitialSnapID)
	}
	if m.OnSnap != nil {
		if len(m.SnapPoints) == 0 {
			return errors.New("nativeui: motion onSnap requires snapPoints")
		}
		if !behavior.SafeToken(m.OnSnap.Action) || actions[m.OnSnap.Action] == nil {
			return fmt.Errorf("nativeui: undeclared motion onSnap action %q", m.OnSnap.Action)
		}
		if err := validateActionValues(m.OnSnap.Values); err != nil {
			return err
		}
		if err := validateHapticToken(m.OnSnap.Haptic); err != nil {
			return err
		}
	}
	if len(m.Bindings) > maxMotionBindings {
		return errors.New("nativeui: too many motion bindings")
	}
	for _, b := range m.Bindings {
		if b.TargetID != "" && !behavior.SafeToken(b.TargetID) {
			return fmt.Errorf("nativeui: invalid motion binding targetId %q", b.TargetID)
		}
		switch b.Input {
		case "tx", "ty", "progress", "press":
		default:
			return fmt.Errorf("nativeui: unsupported motion binding input %q", b.Input)
		}
		if !validRange(b.InputMin, -maxMotionCoord, maxMotionCoord) || !validRange(b.InputMax, -maxMotionCoord, maxMotionCoord) || b.InputMin >= b.InputMax {
			return errors.New("nativeui: motion binding requires finite inputMin < inputMax")
		}
		switch b.Property {
		case "opacity":
			if !validUnit(b.OutputMin) || !validUnit(b.OutputMax) {
				return errors.New("nativeui: motion opacity binding outputs must be 0..1")
			}
		case "scale":
			if !validRange(b.OutputMin, 0.05, 4.0) || !validRange(b.OutputMax, 0.05, 4.0) {
				return errors.New("nativeui: motion scale binding outputs must be 0.05..4.0")
			}
		case "rotationDeg":
			if !validRange(b.OutputMin, -720, 720) || !validRange(b.OutputMax, -720, 720) {
				return errors.New("nativeui: motion rotationDeg binding outputs must be -720..720")
			}
		case "offsetX", "offsetY":
			if !validRange(b.OutputMin, -maxMotionCoord, maxMotionCoord) || !validRange(b.OutputMax, -maxMotionCoord, maxMotionCoord) {
				return errors.New("nativeui: motion offset binding outputs out of range")
			}
		default:
			return fmt.Errorf("nativeui: unsupported motion binding property %q", b.Property)
		}
	}
	if m.SpringDamping != 0 && !validRange(m.SpringDamping, 0.1, 1.0) {
		return errors.New("nativeui: motion springDamping must be 0.1..1.0")
	}
	if m.SpringDurationMs != 0 && (m.SpringDurationMs < 50 || m.SpringDurationMs > 3000) {
		return errors.New("nativeui: motion springDurationMs must be 50..3000")
	}
	return nil
}
