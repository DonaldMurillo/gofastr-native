package nativeui

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// SliderRange defines the selectable values of a slider. Min and Max are
// distinct whole numbers in [-32768, 32767]. Step is positive and divides
// Max-Min evenly. Both endpoints are selectable.
type SliderRange struct {
	NumberRange
	Step int `json:"step"`
}

func (r SliderRange) validate() error {
	if r.NumberRange.validate() != nil || r.Min >= r.Max ||
		r.Min < math.MinInt16 || r.Max > math.MaxInt16 || math.Trunc(r.Min) != r.Min || math.Trunc(r.Max) != r.Max {
		return errors.New("slider bounds must be distinct whole numbers from -32768 to 32767")
	}
	if r.Step < 1 || int(r.Max-r.Min)%r.Step != 0 {
		return errors.New("slider step must be positive and divide the span evenly")
	}
	return nil
}

// Parse returns the selected integer from a field or action value. The value
// must use strconv.Itoa's spelling and be a whole number of steps from Min.
func (r SliderRange) Parse(value string) (int, error) {
	if err := r.validate(); err != nil {
		return 0, err
	}
	if len(value) <= 6 {
		number, present, err := r.NumberRange.Parse(value)
		n := int(number)
		if err == nil && present && strconv.Itoa(n) == value && (n-int(r.Min))%r.Step == 0 {
			return n, nil
		}
	}
	return 0, fmt.Errorf("Choose a value from %d to %d in steps of %d.", int(r.Min), int(r.Max), r.Step)
}
