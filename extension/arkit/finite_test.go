package arkit

import (
	"math"
	"testing"
)

func TestFinite(t *testing.T) {
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 50.0001, -51} {
		if finite(value, 50) {
			t.Errorf("finite(%v, 50) = true", value)
		}
	}
	for _, value := range []float64{0, 50, -50} {
		if !finite(value, 50) {
			t.Errorf("finite(%v, 50) = false", value)
		}
	}
}
