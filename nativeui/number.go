package nativeui

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// NumberRange defines inclusive, finite float64 bounds for a number field.
// Min and Max may be equal, including a range containing only zero.
type NumberRange struct {
	Min float64 `json:"min"`
	Max float64 `json:"max"`
}

var decimalNumber = regexp.MustCompile(`^-?[0-9]+(\.[0-9]+)?$`)

func (r NumberRange) validate() error {
	if math.IsNaN(r.Min) || math.IsNaN(r.Max) || math.IsInf(r.Min, 0) || math.IsInf(r.Max, 0) || r.Min > r.Max {
		return errors.New("number fields require finite bounds with min at or below max")
	}
	return nil
}

// Parse reads an optional base-10 value. An empty string has present=false.
// A nonempty value has at most 512 bytes and uses ASCII digits, an optional
// leading minus, and an optional decimal point followed by digits. It is
// rounded to float64 before comparing with the bounds. Nonzero input that
// rounds to zero is rejected. Parse leaves the source text unchanged.
func (r NumberRange) Parse(value string) (number float64, present bool, err error) {
	if err := r.validate(); err != nil {
		return 0, false, err
	}
	if value == "" {
		return 0, false, nil
	}
	if len(value) > 512 || !decimalNumber.MatchString(value) {
		return 0, false, errors.New("Enter a decimal number such as -1.5.")
	}
	number, err = strconv.ParseFloat(value, 64)
	if err != nil || number == 0 && strings.ContainsAny(value, "123456789") {
		return 0, false, errors.New("This number is too large or too small.")
	}
	if number < r.Min || number > r.Max {
		return 0, false, fmt.Errorf("Enter a number from %g to %g.", r.Min, r.Max)
	}
	return number, true, nil
}
