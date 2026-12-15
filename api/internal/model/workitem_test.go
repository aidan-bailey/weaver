package model

import (
	"slices"
	"testing"
)

func TestIsValidComplexity(t *testing.T) {
	for _, level := range Complexities() {
		if !IsValidComplexity(level) {
			t.Errorf("IsValidComplexity(%q) = false, want true", level)
		}
	}
	for _, s := range []string{"", "none", "High", " low", "extreme"} {
		if IsValidComplexity(s) {
			t.Errorf("IsValidComplexity(%q) = true, want false", s)
		}
	}
}

// A caller that changes the slice it got changes nothing for the next caller.
func TestComplexities_ReturnsACopyInAscendingOrder(t *testing.T) {
	want := []string{ComplexityLow, ComplexityMedium, ComplexityHigh, ComplexityXHigh}
	got := Complexities()
	if !slices.Equal(got, want) {
		t.Fatalf("Complexities() = %v, want %v", got, want)
	}
	got[0] = "changed"
	if again := Complexities(); !slices.Equal(again, want) {
		t.Errorf("Complexities() after a caller wrote to its copy = %v, want %v", again, want)
	}
}
