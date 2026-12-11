package service

import (
	"bytes"
	_ "embed"
	"fmt"
	"strconv"
	"text/template"

	"github.com/aidan-bailey/weaver/internal/model"
)

//go:embed assistant_prompt.tmpl
var assistantPromptSource string

// assistantPromptTemplate is parsed once and only read afterwards.
var assistantPromptTemplate = template.Must(template.New("assistant_prompt").Parse(assistantPromptSource))

// assistantPromptData is what assistant_prompt.tmpl renders.
type assistantPromptData struct {
	UserName  string
	UserEmail string
	BaseURL   string
	Item      *assistantPromptItem // set for an item conversation
	// DocLookup adds the Library docs rules: the process has Context7's
	// lookup tools (the assistant_context7 setting).
	DocLookup bool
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

// renderAssistantPrompt renders the assistant's whole system prompt. The
// runner passes it with --system-prompt, in place of Claude Code's default,
// so nothing but this text tells the model how to treat what it reads.
func renderAssistantPrompt(d assistantPromptData) (string, error) {
	var b bytes.Buffer
	if err := assistantPromptTemplate.Execute(&b, d); err != nil {
		return "", fmt.Errorf("rendering assistant prompt: %w", err)
	}
	return b.String(), nil
}
