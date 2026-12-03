package service

import (
	"bytes"
	_ "embed"
	"fmt"
	"text/template"
)

//go:embed agent_wrapup.tmpl
var agentWrapUpSource string

// agentWrapUpTemplate is parsed once and only read afterwards.
var agentWrapUpTemplate = template.Must(template.New("agent_wrapup").Parse(agentWrapUpSource))

// agentWrapUpData is what agent_wrapup.tmpl renders: the item the session
// works on, its project, and the milestone the agent files deferred minors in.
type agentWrapUpData struct {
	DisplayID     string
	ProjectKey    string
	MilestoneName string
	MilestoneID   string
}

// renderAgentWrapUp renders the message Weaver sends a session when it is
// closed. It holds only short identifiers, so it never nears loom's prompt limit.
func renderAgentWrapUp(d agentWrapUpData) (string, error) {
	var buf bytes.Buffer
	if err := agentWrapUpTemplate.Execute(&buf, d); err != nil {
		return "", fmt.Errorf("rendering agent wrap-up: %w", err)
	}
	return buf.String(), nil
}
