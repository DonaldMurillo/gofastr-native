package nativeui

import (
	"errors"
	"fmt"
	"math"

	"github.com/DonaldMurillo/gofastr-native/behavior"
)

func validateViewAnimation(a ViewAnimation) error {
	if len(a.Sequence) > 0 || a.Kind == "sequence" {
		return validateAnimationSequence(a)
	}
	if a.OnComplete != nil || a.OnCompleteAction != "" || len(a.OnCompleteValues) > 0 || a.TriggerKey != "" {
		return errors.New("nativeui: onComplete, onCompleteAction and triggerKey need an animation sequence")
	}
	switch a.Kind {
	case "spring", "ease-out", "fade-out", "pulse", "spin", "flip-y":
	default:
		return fmt.Errorf("nativeui: unsupported animation kind %q", a.Kind)
	}
	if a.DurationMs < 0 || a.DurationMs > 30000 {
		return errors.New("nativeui: animation durationMs must be 0..30000")
	}
	if a.DelayMs < 0 || a.DelayMs > 30000 {
		return errors.New("nativeui: animation delayMs must be 0..30000")
	}
	if a.Damping != 0 && !validRange(a.Damping, 0.1, 1.0) {
		return errors.New("nativeui: animation damping must be 0.1..1.0")
	}
	if a.RepeatCount < -1 || a.RepeatCount > 1000 {
		return errors.New("nativeui: invalid animation repeatCount")
	}
	return nil
}

func validateFill(f Fill) error {
	if f.SolidHex != "" && f.Gradient != nil {
		return errors.New("nativeui: fill cannot specify both solidHex and gradient")
	}
	if f.SolidHex == "" && f.Gradient == nil {
		return errors.New("nativeui: fill requires solidHex or gradient")
	}
	if f.SolidHex != "" && !validHexColor(f.SolidHex) {
		return fmt.Errorf("nativeui: invalid fill solidHex %q", f.SolidHex)
	}
	if f.Gradient != nil {
		return validateGradient(*f.Gradient)
	}
	return nil
}

func validateGradient(g Gradient) error {
	if g.Kind != "linear" && g.Kind != "radial" {
		return fmt.Errorf("nativeui: unsupported gradient kind %q", g.Kind)
	}
	if !validRange(g.AngleDeg, -360, 360) {
		return errors.New("nativeui: gradient angleDeg out of range")
	}
	if len(g.Stops) < 2 || len(g.Stops) > maxGradientStops {
		return errors.New("nativeui: gradient requires 2 to 8 color stops")
	}
	for _, stop := range g.Stops {
		if !validHexColor(stop.ColorHex) || !validUnit(stop.Location) {
			return errors.New("nativeui: invalid gradient color stop")
		}
	}
	return nil
}

func validateActionValues(values map[string]string) error {
	if len(values) > maxActionValueKeys {
		return errors.New("nativeui: too many view action values")
	}
	for k, v := range values {
		if !behavior.SafeToken(k) || len(v) > 512 {
			return fmt.Errorf("nativeui: invalid view action value key %q", k)
		}
	}
	return nil
}

func validateHapticToken(h string) error {
	switch h {
	case "", "light", "medium", "heavy", "rigid", "soft", "selection", "success", "warning", "error":
		return nil
	default:
		return fmt.Errorf("nativeui: unsupported haptic style %q", h)
	}
}

func validHexColor(s string) bool {
	if len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func validNonNeg(v, maxVal float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= maxVal
}

func validUnit(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1
}

func validRange(v, minVal, maxVal float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= minVal && v <= maxVal
}

func validHexColorRGB(s string) bool {
	return len(s) == 7 && validHexColor(s)
}
