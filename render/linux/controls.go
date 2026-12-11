package linux

import (
	"math"
	"strconv"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
)

// GTK 4 input-purpose and input-hint constants (gtk/gtkenums.h), kept in
// portable code so unit tests on every OS verify the mapping directly.
const (
	inputPurposeDigits   int32 = 2 // GTK_INPUT_PURPOSE_DIGITS
	inputPurposeNumber   int32 = 3 // GTK_INPUT_PURPOSE_NUMBER
	inputPurposePassword int32 = 8 // GTK_INPUT_PURPOSE_PASSWORD

	inputHintNoSpellcheck uint32 = 1 << 1  // GTK_INPUT_HINT_NO_SPELLCHECK
	inputHintNoEmoji      uint32 = 1 << 10 // GTK_INPUT_HINT_NO_EMOJI
	inputHintPrivate      uint32 = 1 << 11 // GTK_INPUT_HINT_PRIVATE

	iconViewReveal  = "view-reveal-symbolic"
	iconViewConceal = "view-conceal-symbolic"
)

// numberInputPurpose picks the GTK input purpose for a numeric form field.
// Non-negative whole-number ranges use GTK_INPUT_PURPOSE_DIGITS; signed or
// fractional ranges (or fields without explicit bounds) use
// GTK_INPUT_PURPOSE_NUMBER so minus and decimal separators remain reachable.
func numberInputPurpose(r *nativeui.NumberRange) int32 {
	if r == nil || math.IsNaN(r.Min) || math.IsNaN(r.Max) || math.IsInf(r.Min, 0) || math.IsInf(r.Max, 0) || r.Min > r.Max {
		return inputPurposeNumber
	}
	if r.Min >= 0 && isWhole(r.Min) && isWhole(r.Max) {
		return inputPurposeDigits
	}
	return inputPurposeNumber
}

func isWhole(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && math.Trunc(v) == v
}

// sliderSpec is a slider's bounds and step increment for GtkScale.
type sliderSpec struct {
	Min  float64
	Max  float64
	Step float64
}

func sliderSpecFromRange(r nativeui.SliderRange) sliderSpec {
	return sliderSpec{Min: r.Min, Max: r.Max, Step: float64(r.Step)}
}

// digits returns the number of fractional digits needed to represent values
// on s's step grid.
func (s sliderSpec) digits() int32 {
	if s.Step <= 0 || (isWhole(s.Min) && isWhole(s.Max) && isWhole(s.Step)) {
		return 0
	}
	return int32(max(decimalPlaces(s.Min), decimalPlaces(s.Max), decimalPlaces(s.Step)))
}

func decimalPlaces(v float64) int {
	if isWhole(v) {
		return 0
	}
	formatted := strconv.FormatFloat(v, 'f', -1, 64)
	if _, frac, ok := strings.Cut(formatted, "."); ok {
		return len(frac)
	}
	return 0
}

// snap clamps raw to [Min, Max], rounds to the nearest step from Min with
// exact ties going toward Max, and returns both the float64 position and the
// canonical wire string.
func (s sliderSpec) snap(raw float64) (float64, string) {
	if math.IsNaN(s.Min) || math.IsNaN(s.Max) || math.IsInf(s.Min, 0) || math.IsInf(s.Max, 0) {
		return 0, "0"
	}
	if s.Max <= s.Min || math.IsNaN(raw) {
		val := s.Min
		if val == 0 {
			val = 0
		}
		return val, formatFixed(val, int(s.digits()))
	}
	clamped := math.Max(s.Min, math.Min(s.Max, raw))
	if s.Step <= 0 || math.IsNaN(s.Step) || math.IsInf(s.Step, 0) {
		if clamped == 0 {
			clamped = 0
		}
		return clamped, formatFixed(clamped, int(s.digits()))
	}
	if isWhole(s.Min) && isWhole(s.Max) && isWhole(s.Step) {
		low, high, step := int64(s.Min), int64(s.Max), int64(s.Step)
		k := int64(math.Floor((clamped-s.Min)/s.Step + 0.5))
		snapped := low + k*step
		if snapped < low {
			snapped = low
		} else if snapped > high {
			snapped = low + ((high-low)/step)*step
		}
		return float64(snapped), strconv.FormatInt(snapped, 10)
	}
	prec := int(s.digits())
	scale := math.Pow10(prec)
	lowTicks := math.Round(s.Min * scale)
	highTicks := math.Round(s.Max * scale)
	stepTicks := math.Round(s.Step * scale)
	if stepTicks <= 0 {
		if clamped == 0 {
			clamped = 0
		}
		return clamped, formatFixed(clamped, prec)
	}
	k := math.Floor((clamped*scale-lowTicks)/stepTicks + 0.5)
	snappedTicks := lowTicks + k*stepTicks
	if snappedTicks < lowTicks {
		snappedTicks = lowTicks
	} else if snappedTicks > highTicks {
		snappedTicks = lowTicks + math.Floor((highTicks-lowTicks)/stepTicks)*stepTicks
	}
	val := snappedTicks / scale
	if val == 0 {
		val = 0
	}
	return val, formatFixed(val, prec)
}

func formatFixed(v float64, prec int) string {
	if v == 0 {
		v = 0
	}
	s := strconv.FormatFloat(v, 'f', prec, 64)
	if strings.HasPrefix(s, "-") {
		trimmed := strings.TrimLeft(strings.TrimPrefix(s, "-"), "0.")
		if trimmed == "" {
			return strings.TrimPrefix(s, "-")
		}
	}
	return s
}

// parseOrSnap parses a wire value string and snaps it onto s's step grid.
// Unparseable or empty strings fall back to Min.
func (s sliderSpec) parseOrSnap(value string) (float64, string) {
	v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return s.snap(s.Min)
	}
	return s.snap(v)
}

// readoutWidthChars returns a stable character width for the slider's value
// readout label so moving the thumb does not shift the layout.
func (s sliderSpec) readoutWidthChars() int32 {
	_, minText := s.snap(s.Min)
	_, maxText := s.snap(s.Max)
	return int32(max(len(minText), len(maxText), 2))
}

// sliderCanEdit reports whether a slider may emit an edit given its disabled
// state, whether the controller is busy, and whether a modal dialog or sheet
// covers the slider's pane.
func sliderCanEdit(disabled, busy, modal bool) bool {
	return !disabled && !busy && !modal
}

// secureFieldState tracks only the masking toggle state of a secure-text
// field. It never stores the secret value itself.
type secureFieldState struct {
	label    string
	disabled bool
	readOnly bool
	revealed bool
}

func newSecureFieldState(spec field) secureFieldState {
	return secureFieldState{
		label:    spec.Label,
		disabled: spec.Disabled,
		readOnly: spec.ReadOnly,
		revealed: false,
	}
}

func (s secureFieldState) canToggle() bool {
	return !s.disabled && !s.readOnly
}

func (s secureFieldState) visible() bool {
	return s.revealed && s.canToggle()
}

func (s *secureFieldState) toggle() bool {
	if !s.canToggle() {
		s.revealed = false
		return false
	}
	s.revealed = !s.revealed
	return s.revealed
}

func (s *secureFieldState) remask() bool {
	if !s.revealed {
		return false
	}
	s.revealed = false
	return true
}

func (s *secureFieldState) onNavigate() bool       { return s.remask() }
func (s *secureFieldState) onWindowHide() bool     { return s.remask() }
func (s *secureFieldState) onAcceptedAction() bool { return s.remask() }
func (s *secureFieldState) onReset() bool          { return s.remask() }

func (s secureFieldState) toggleLabel() string {
	target := strings.TrimSpace(s.label)
	if target == "" {
		target = "value"
	}
	if s.visible() {
		return "Hide " + target
	}
	return "Show " + target
}

func (s secureFieldState) toggleIcon() string {
	if s.visible() {
		return iconViewConceal
	}
	return iconViewReveal
}

// progressView is the screen's progress bar mapped for GTK 4.
type progressView struct {
	Label         string
	Fraction      float64
	Indeterminate bool
}

// mapProgress maps nativeui.Progress to a progressView. Nil hides the
// indicator; Max <= 0 maps to indeterminate mode; determinate fractions are
// clamped to [0.0, 1.0].
func mapProgress(p *nativeui.Progress) *progressView {
	if p == nil {
		return nil
	}
	if p.Max <= 0 {
		return &progressView{Label: p.Label, Indeterminate: true}
	}
	fraction := float64(p.Value) / float64(p.Max)
	if fraction < 0 {
		fraction = 0
	} else if fraction > 1 {
		fraction = 1
	}
	return &progressView{Label: p.Label, Fraction: fraction}
}
