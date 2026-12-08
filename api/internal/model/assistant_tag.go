package model

// Kinds of entity the assistant chat can tag with @.
const (
	AssistantTagWorkItem   = "work_item"
	AssistantTagProject    = "project"
	AssistantTagNamespace  = "namespace"
	AssistantTagMilestone  = "milestone"
	AssistantTagRepository = "repository"
	AssistantTagMemories   = "memories"
)

// AssistantTagRef identifies one tagged entity (the send body's tags[]).
type AssistantTagRef struct {
	Kind         string `json:"kind"`
	Namespace    string `json:"namespace,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	Number       int    `json:"number,omitempty"`
	MilestoneID  string `json:"milestone_id,omitempty"`
	RepositoryID string `json:"repository_id,omitempty"`
}

// AssistantStoredTag is a resolved tag as the transcript stores it.
type AssistantStoredTag struct {
	Kind  string          `json:"kind"`
	Label string          `json:"label"`
	Path  string          `json:"path,omitempty"`
	Ref   AssistantTagRef `json:"ref"`
}

// AssistantTagResult is one row of the @ popup.
type AssistantTagResult struct {
	Kind     string          `json:"kind"`
	Label    string          `json:"label"`
	Title    string          `json:"title"`
	Subtitle string          `json:"subtitle,omitempty"`
	Path     string          `json:"path,omitempty"`
	Ref      AssistantTagRef `json:"ref"`
}

// AssistantTagContext is the chat's namespace and project; it ranks search
// results and picks a repository's link.
type AssistantTagContext struct {
	Namespace  string
	ProjectKey string
}
