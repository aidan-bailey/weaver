package model

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestSavedSearchFilters_KeepsComplexity(t *testing.T) {
	var f SavedSearchFilters
	if err := json.Unmarshal([]byte(`{"complexity":["low","none"]}`), &f); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !slices.Equal(f.Complexity, []string{"low", "none"}) {
		t.Fatalf("Complexity = %v, want [low none]", f.Complexity)
	}
	out, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back SavedSearchFilters
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatalf("unmarshal again: %v", err)
	}
	if !slices.Equal(back.Complexity, []string{"low", "none"}) {
		t.Errorf("round trip = %v, want [low none] (json %s)", back.Complexity, out)
	}
}
