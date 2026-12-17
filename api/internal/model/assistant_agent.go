package model

import (
	"time"

	"github.com/google/uuid"
)

// AssistantAgent is one stored assistant agent (assistant_agents): a named
// profile the assistant runner runs. A built-in agent's row carries what an
// admin can change; its key, tool set and unattended rule come from code
// (assistant.BuiltinAgents), so read the agent that runs through the
// service's resolver, never these fields alone.
type AssistantAgent struct {
	ID                           uuid.UUID
	Key, Name, Description, Icon string
	Instructions                 *string // nil on a built-in that runs the default
	ToolSet, UnattendedRule      string  // a built-in's come from code: read them through the service
	Model, Effort                *string
	Place                        string  // "chat" or "session": where the agent runs
	Account, PermissionMode      *string // a session agent's loom account and permission mode; nil on a chat agent
	Builtin                      bool
	CreatedAt, UpdatedAt         time.Time
	DeletedAt                    *time.Time
}

// AssistantAgentRef is an agent as other things show it.
type AssistantAgentRef struct {
	ID   uuid.UUID `json:"-"`
	Key  string    `json:"key"`
	Name string    `json:"name"`
	Icon string    `json:"icon,omitempty"`
}
