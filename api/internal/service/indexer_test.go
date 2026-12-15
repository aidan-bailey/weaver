package service

import (
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestExtractTeamText(t *testing.T) {
	t.Run("with description", func(t *testing.T) {
		desc := "Handles backend services"
		team := &model.Team{Name: "Backend", Description: &desc}
		got := extractTeamText(team)
		want := "Team: Backend\n\nHandles backend services"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("without description", func(t *testing.T) {
		team := &model.Team{Name: "Frontend"}
		got := extractTeamText(team)
		want := "Team: Frontend"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("empty description", func(t *testing.T) {
		desc := ""
		team := &model.Team{Name: "QA", Description: &desc}
		got := extractTeamText(team)
		want := "Team: QA"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestExtractWorkItemText_QualifiedLabels(t *testing.T) {
	item := &model.WorkItem{Type: "task", Title: "Fix", Priority: "high", Labels: []string{"bug", "weaver/api"}}
	if got := extractWorkItemText(item); !strings.Contains(got, "\n\nLabels: bug, weaver/api\n") {
		t.Errorf("got %q, want the line %q", got, "Labels: bug, weaver/api")
	}
}

func TestExtractWorkItemText_Complexity(t *testing.T) {
	level := "high"
	item := &model.WorkItem{Type: "task", Title: "Fix", Priority: "high", Complexity: &level}
	if got := extractWorkItemText(item); !strings.Contains(got, "\nComplexity: high") {
		t.Errorf("got %q, want the line %q", got, "Complexity: high")
	}
	item.Complexity = nil
	if got := extractWorkItemText(item); strings.Contains(got, "Complexity:") {
		t.Errorf("an unset complexity appears in %q", got)
	}
}
