package repository

import "testing"

func TestAgentEnvOwnerColumn(t *testing.T) {
	for scope, want := range map[string]string{
		"namespace":  "namespace_id",
		"project":    "project_id",
		"repository": "repository_id",
	} {
		got, err := agentEnvOwnerColumn(scope)
		if err != nil || got != want {
			t.Errorf("agentEnvOwnerColumn(%q) = %q, %v; want %q", scope, got, err, want)
		}
	}
	for _, scope := range []string{"", "global", "project_id; DROP TABLE agent_env_vars"} {
		if got, err := agentEnvOwnerColumn(scope); err == nil {
			t.Errorf("agentEnvOwnerColumn(%q) = %q, want an error", scope, got)
		}
	}
}
