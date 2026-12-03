package model

import "testing"

func TestAssistantItemRef_DisplayID(t *testing.T) {
	r := AssistantItemRef{ProjectKey: "ADEVT", Number: 92}
	if got := r.DisplayID(); got != "ADEVT-92" {
		t.Errorf("DisplayID() = %q, want ADEVT-92", got)
	}
}
