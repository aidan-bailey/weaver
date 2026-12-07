package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestAssistantSkillWriteApply(t *testing.T) {
	cur := AssistantSkill{
		ID:          uuid.New(),
		Scope:       AssistantSkillScopeProject,
		Name:        "triage",
		Description: "Triage a bug",
		Body:        "Look at the stack trace.",
		Version:     3,
	}
	str := func(s string) *string { return &s }

	tests := []struct {
		name        string
		write       AssistantSkillWrite
		wantChanged bool
		want        AssistantSkill
	}{
		{"all nil", AssistantSkillWrite{}, false, cur},
		{"same name", AssistantSkillWrite{Name: str("triage")}, false, cur},
		{
			"new body keeps name and description",
			AssistantSkillWrite{Body: str("New body.")},
			true,
			AssistantSkill{ID: cur.ID, Scope: cur.Scope, Name: "triage", Description: "Triage a bug", Body: "New body.", Version: 3},
		},
		{
			"new name only",
			AssistantSkillWrite{Name: str("triage-bug")},
			true,
			AssistantSkill{ID: cur.ID, Scope: cur.Scope, Name: "triage-bug", Description: "Triage a bug", Body: cur.Body, Version: 3},
		},
		{
			"new description only",
			AssistantSkillWrite{Description: str("Triage")},
			true,
			AssistantSkill{ID: cur.ID, Scope: cur.Scope, Name: "triage", Description: "Triage", Body: cur.Body, Version: 3},
		},
		{
			"restore of the current text",
			AssistantSkillWrite{Name: str("triage"), Description: str("Triage a bug"), Body: str("Look at the stack trace."), RestoredFrom: new(int)},
			false,
			cur,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			next, changed := tc.write.Apply(cur)
			if changed != tc.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tc.wantChanged)
			}
			if next != tc.want {
				t.Errorf("next = %+v, want %+v", next, tc.want)
			}
		})
	}
}
