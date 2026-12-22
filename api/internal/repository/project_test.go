package repository

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

var agentWallColumns = []string{"agent_wall_merge", "agent_wall_push", "agent_wall_done", "agent_wall_delete"}

func TestProjectQueries_CarryTheAgentWalls(t *testing.T) {
	for i, col := range agentWallColumns {
		if !strings.Contains(projectColumns, "p."+col+",") {
			t.Errorf("projectColumns lacks p.%s", col)
		}
		if want := col + " = $" + string(rune('6'+i)); !strings.Contains(updateProjectQuery, want) {
			t.Errorf("updateProjectQuery lacks %q", want)
		}
	}
}

// A project whose switches were never read has them all false, which is off;
// saving it would open every wall. It is refused before any query, so no
// database is needed.
func TestProjectUpdate_RefusesUnreadAgentWalls(t *testing.T) {
	err := NewProjectRepository(nil).Update(context.Background(), &model.Project{ID: uuid.New(), Name: "P", Key: "P"})
	if err == nil || !strings.Contains(err.Error(), "agent walls were not loaded") {
		t.Fatalf("error = %v, want the refusal", err)
	}
}
