package assistant

import "slices"

// The places an agent runs: in the Assistant's chat, or as a loom session that
// Weaver starts.
const (
	PlaceChat    = "chat"
	PlaceSession = "session"
)

// Places are the valid place names.
var Places = []string{PlaceChat, PlaceSession}

// ValidPlace reports whether name is one of Places.
func ValidPlace(name string) bool {
	return slices.Contains(Places, name)
}

// ToolSetAgent is the tool set of a loom agent session: a set of
// mcp/toolset.go that the chat runner does not start, so it is in
// SessionToolSets and not in ToolSets.
const ToolSetAgent = "agent"

// SessionToolSets are the tool set names a session agent can have.
var SessionToolSets = []string{ToolSetAgent}

// ValidSessionToolSet reports whether name is one of SessionToolSets.
func ValidSessionToolSet(name string) bool {
	return slices.Contains(SessionToolSets, name)
}

// PermissionModes are the permission modes of a loom session, in the order of
// the loom daemon's list.
var PermissionModes = []string{
	"default", "manual", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions",
}

// ValidPermissionMode reports whether name is one of PermissionModes.
func ValidPermissionMode(name string) bool {
	return slices.Contains(PermissionModes, name)
}

// MaxSessionAgentInstructionsBytes caps a session agent's instructions.
const MaxSessionAgentInstructionsBytes = 16384
