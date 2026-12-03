package service

import (
	"strings"
	"testing"
)

func TestRenderAgentWrapUp(t *testing.T) {
	const id = "0190f3a2-7c1e-7b6a-9d41-2f5e8a3c4b10"
	out, err := renderAgentWrapUp(agentWrapUpData{
		DisplayID:     "ADEVT-93",
		ProjectKey:    "ADEVT",
		MilestoneName: "Minors",
		MilestoneID:   id,
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	for _, want := range []string{
		"Rulings I made",
		"Deferred minors",
		"add_comment",
		"create_work_item",
		"update_work_item",
		"milestone_id `" + id + "`",
		`"Minors" milestone`,
		"create_relation",
		"relates_to",
		"ADEVT-93",
		"project ADEVT",
		"ADEVT-93 itself still only gets a comment",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("wrap-up message lacks %q:\n%s", want, out)
		}
	}
	if len(out) >= loomMaxPromptBytes {
		t.Errorf("wrap-up message is %d bytes, loom accepts under %d", len(out), loomMaxPromptBytes)
	}
}
