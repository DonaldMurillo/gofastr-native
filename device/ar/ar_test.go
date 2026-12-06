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
