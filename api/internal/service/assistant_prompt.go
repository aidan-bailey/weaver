package service

import (
	"bytes"
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"text/template"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

//go:embed assistant_prompt.tmpl
var assistantPromptSource string

// assistantPromptTemplate is parsed once and only read afterwards.
var assistantPromptTemplate = template.Must(template.New("assistant_prompt").Parse(assistantPromptSource))

// assistantPromptData is what assistant_prompt.tmpl renders: the frame around
// an agent's instructions. setAgent fills the agent's fields.
type assistantPromptData struct {
	UserName  string
	UserEmail string
	BaseURL   string
	// AgentName is the agent's name. Instructions is its instructions, trimmed
	// of surrounding whitespace and inserted as data: the template never
	// parses them.
	AgentName    string
	Instructions string
	// Asks is whether the agent's tool set has a tool that asks the user
	// first, and HasDelete whether one of those asks every time.
	Asks      bool
	HasDelete bool
	Item      *assistantPromptItem // set for an item conversation
	// DocLookup adds the Library docs rules: the process has Context7's
	// lookup tools (the assistant_context7 setting).
	DocLookup bool
}

// promptAgent is what the frame takes from an agent.
type promptAgent struct {
	Name         string
	Instructions string // inserted as data, never parsed
	Set          assistant.ToolSet
}

// builtinPromptAgent is a built-in agent as code defines it, with its default
// instructions.
func builtinPromptAgent(key string) (promptAgent, error) {
	b, ok := assistant.BuiltinAgentByKey(key)
	if !ok {
		return promptAgent{}, fmt.Errorf("unknown built-in agent %q", key)
	}
	set, ok := assistant.ToolSetByName(b.ToolSet)
	if !ok {
		return promptAgent{}, fmt.Errorf("built-in agent %q has unknown tool set %q", key, b.ToolSet)
	}
	return promptAgent{Name: b.Name, Instructions: b.Instructions, Set: set}, nil
}

// setAgent fills the fields of d that come from the agent.
func (d *assistantPromptData) setAgent(a promptAgent) {
	d.AgentName = a.Name
	d.Instructions = strings.TrimSpace(a.Instructions)
	d.Asks = a.Set.Asks()
	d.HasDelete = len(a.Set.AlwaysAsk()) > 0
}

// assistantPromptItem is the work item an item conversation is about.
type assistantPromptItem struct {
	Ref string // namespace/KEY-N, from qualifiedItem
	URL string
}

// qualifiedProject names a project the way the assistant passes it to a
// Weaver tool: "namespace/KEY". The assistant's MCP server has no home
// namespace to break a tie, so a bare key that two namespaces share would fail.
// An empty slug is the default namespace, as in weburl.Segment.
func qualifiedProject(namespaceSlug, key string) string {
	if namespaceSlug == "" {
		namespaceSlug = model.DefaultNamespaceSlug
	}
	return namespaceSlug + "/" + key
}

// qualifiedItem names a work item the way the assistant passes it to a Weaver
// tool: "namespace/KEY-N".
func qualifiedItem(namespaceSlug, key string, number int) string {
	return qualifiedProject(namespaceSlug, key) + "-" + strconv.Itoa(number)
}

// renderAssistantPrompt renders an agent's whole system prompt. The
// runner passes it with --system-prompt, in place of Claude Code's default,
// so nothing but this text tells the model how to treat what it reads.
func renderAssistantPrompt(d assistantPromptData) (string, error) {
	var b bytes.Buffer
	if err := assistantPromptTemplate.Execute(&b, d); err != nil {
		return "", fmt.Errorf("rendering assistant prompt: %w", err)
	}
	return b.String(), nil
}
