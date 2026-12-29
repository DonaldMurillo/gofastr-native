package ar

import (
	"math"
	"testing"
)

func TestCheckRejectsPosition(t *testing.T) {
	if err := (Request{Operation: Check}).Accept(Result{Availability: Ready, Position: []float64{1, 2, 3}}); err == nil {
		t.Fatal("accepted a position in an availability result")
	}
}

func TestCheckRejectsEmptyResult(t *testing.T) {
	if err := (Request{Operation: Check}).Accept(Result{}); err == nil {
		t.Fatal("accepted an empty availability result")
	}
}

func TestPlaceRejectsNaN(t *testing.T) {
	if err := (Request{Operation: Place}).Accept(Result{Position: []float64{1, math.NaN(), 3}}); err == nil {
		t.Fatal("accepted a NaN anchor coordinate")
	}
}

func TestOperationResults(t *testing.T) {
	for _, tc := range []struct {
		op     Operation
		result Result
		valid  bool
	}{
		{Check, Result{Availability: Ready}, true},
		{Check, Result{Availability: "other"}, false},
		{Place, Result{Position: []float64{1, -2, 0}}, true},
		{Place, Result{Position: []float64{1, 2}}, false},
		{Place, Result{Position: []float64{1, 2, math.Inf(-1)}}, false},
		{Place, Result{Availability: Ready, Position: []float64{1, 2, 3}}, false},
		{"other", Result{Availability: Ready}, false},
	} {
		req := Request{Operation: tc.op}
		if (req.Validate() == nil) != (tc.op != "other") || (req.Accept(tc.result) == nil) != tc.valid {
			t.Errorf("operation %q, result %+v: want valid=%v", tc.op, tc.result, tc.valid)
		}
	}
}
