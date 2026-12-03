package service

import (
	"bytes"
	_ "embed"
	"fmt"
	"text/template"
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
}

// assistantPromptItem is the work item an item conversation is about.
type assistantPromptItem struct {
	DisplayID string
	URL       string
}

// renderAssistantPrompt renders the system prompt appended to Claude Code's own.
func renderAssistantPrompt(d assistantPromptData) (string, error) {
	var b bytes.Buffer
	if err := assistantPromptTemplate.Execute(&b, d); err != nil {
		return "", fmt.Errorf("rendering assistant prompt: %w", err)
	}
	return b.String(), nil
}
