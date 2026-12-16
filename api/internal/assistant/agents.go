package assistant

import (
	_ "embed"
	"slices"
	"strings"
)

// The unattended rules: what a run with no user present may do (see
// unattended.go). A new agent starts at off.
const (
	UnattendedOff      = "off"
	UnattendedReadOnly = "read_only"
	UnattendedStandard = "standard"
	// UnattendedOwnItem lets a run comment on and attach files to its own
	// item only, and show screens.
	UnattendedOwnItem = "own_item"
)

// UnattendedRules are the valid rule names.
var UnattendedRules = []string{UnattendedOff, UnattendedReadOnly, UnattendedStandard, UnattendedOwnItem}

// ValidUnattendedRule reports whether name is one of UnattendedRules.
func ValidUnattendedRule(name string) bool {
	return slices.Contains(UnattendedRules, name)
}

// AgentKeyAssistant is the key of the built-in Assistant.
const AgentKeyAssistant = "assistant"

// AgentKeyDesigner is the key of the built-in Designer.
const AgentKeyDesigner = "designer"

// AgentKeyPlanner is the key of the built-in Planner.
const AgentKeyPlanner = "planner"

// MaxAgentInstructionsBytes caps an agent's instructions.
const MaxAgentInstructionsBytes = 65536

// AgentIcons are the icons an agent can have: lucide names, which the web
// maps to its icons. "bot" is left out: it marks loom agent sessions.
var AgentIcons = []string{
	"sparkles", "pen-tool", "scale", "search", "book-open", "lightbulb",
	"wrench", "clipboard-list", "message-circle", "compass", "shield-check", "graduation-cap",
}

// BuiltinAgent is an agent that ships with Weaver. Its key, tool set and
// unattended rule come from code; the migration that ships it inserts its row
// with the same name, description and icon; its instructions are stored only
// when an admin edits them, and Instructions is what applies until then.
type BuiltinAgent struct {
	Key, Name, Description, Icon string
	ToolSet, UnattendedRule      string
	Instructions                 string
	// Place is where the agent runs; "" reads as PlaceChat (PlaceOrChat).
	// PermissionMode is a session agent's loom permission mode.
	Place, PermissionMode string
}

// PlaceOrChat returns the agent's place, PlaceChat when it has none.
func (b BuiltinAgent) PlaceOrChat() string {
	if b.Place == "" {
		return PlaceChat
	}
	return b.Place
}

//go:embed assistant_instructions.txt
var assistantInstructions string

//go:embed designer_instructions.txt
var designerInstructions string

//go:embed planner_instructions.txt
var plannerInstructions string

// BuiltinAgents are the agents that ship with Weaver.
var BuiltinAgents = []BuiltinAgent{
	{
		Key:            AgentKeyAssistant,
		Name:           "Assistant",
		Description:    "The general assistant",
		Icon:           "sparkles",
		ToolSet:        ToolSetAssistant,
		UnattendedRule: UnattendedStandard,
		Instructions:   strings.TrimSpace(assistantInstructions),
	},
	{
		Key:            AgentKeyDesigner,
		Name:           "Designer",
		Description:    "Turns a work item into an approved spec",
		Icon:           "pen-tool",
		ToolSet:        ToolSetAuthor,
		UnattendedRule: UnattendedOwnItem,
		Instructions:   strings.TrimSpace(designerInstructions),
	},
	{
		Key:            AgentKeyPlanner,
		Name:           "Planner",
		Description:    "Turns an approved spec into an implementation plan",
		Icon:           "clipboard-list",
		ToolSet:        ToolSetAuthor,
		UnattendedRule: UnattendedOwnItem,
		Instructions:   strings.TrimSpace(plannerInstructions),
	},
}

// BuiltinAgentByKey returns the built-in agent with the key.
func BuiltinAgentByKey(key string) (BuiltinAgent, bool) {
	for _, b := range BuiltinAgents {
		if b.Key == key {
			return b, true
		}
	}
	return BuiltinAgent{}, false
}
