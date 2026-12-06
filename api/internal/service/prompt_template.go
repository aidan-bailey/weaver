package service

import (
	"fmt"
	"slices"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// promptToken is one piece of a transition action's prompt template: literal
// text, with its escapes resolved, or a placeholder.
type promptToken struct {
	Placeholder bool   // a {{ name }}; else literal text
	Value       string // the text, escapes resolved, or the placeholder's trimmed name
}

// Escapes for a literal {{ or }} in a prompt template.
const (
	promptEscapedOpen  = `\{{`
	promptEscapedClose = `\}}`
)

// promptNameSpace is the whitespace trimmed from a placeholder's name: ASCII
// only, which the admin form's copy trims too (strings.TrimSpace and JS
// trim() disagree on U+0085 and U+FEFF).
const promptNameSpace = " \t\n\r\f\v"

// tokenizePromptTemplate splits a prompt template into text and placeholder
// tokens. {{ name }} is a placeholder (ASCII whitespace is trimmed; its name
// may not hold a brace), \{{ and \}} are a literal {{ and }}, and any other brace
// or backslash is text. An unpaired {{ or }} is an error. It does not check
// the names: validation and rendering both use it, so they agree on what a
// placeholder is. web/src/utils/transitionActions.ts keeps a copy.
func tokenizePromptTemplate(prompt string) ([]promptToken, error) {
	var tokens []promptToken
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			tokens = append(tokens, promptToken{Value: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(prompt); {
		rest := prompt[i:]
		switch {
		case strings.HasPrefix(rest, promptEscapedOpen):
			text.WriteString("{{")
			i += len(promptEscapedOpen)
		case strings.HasPrefix(rest, promptEscapedClose):
			text.WriteString("}}")
			i += len(promptEscapedClose)
		case strings.HasPrefix(rest, "{{"):
			inner := rest[2:]
			end := strings.Index(inner, "}}")
			if end < 0 || strings.ContainsAny(inner[:end], "{}") {
				return nil, malformedPlaceholder()
			}
			flush()
			tokens = append(tokens, promptToken{Placeholder: true, Value: strings.Trim(inner[:end], promptNameSpace)})
			i += 2 + end + 2
		case strings.HasPrefix(rest, "}}"):
			return nil, malformedPlaceholder()
		default:
			text.WriteByte(prompt[i])
			i++
		}
	}
	flush()
	return tokens, nil
}

// validatePromptTemplate checks a prompt template parses.
func validatePromptTemplate(prompt string) error {
	_, err := parsePromptTemplate(prompt)
	return err
}

// parsePromptTemplate tokenizes a prompt template and checks every
// placeholder names one of model.TransitionActionPlaceholders. Saving an
// action (validatePromptTemplate) and rendering its prompt
// (RenderTransitionPrompt) both parse through it, so a prompt that saves
// renders.
func parsePromptTemplate(prompt string) ([]promptToken, error) {
	tokens, err := tokenizePromptTemplate(prompt)
	if err != nil {
		return nil, err
	}
	for _, tok := range tokens {
		if tok.Placeholder && !slices.Contains(model.TransitionActionPlaceholders, tok.Value) {
			return nil, model.NewKeyedError(model.ErrValidation, "transition_action_unknown_placeholder",
				fmt.Sprintf("unknown placeholder {{%s}}", tok.Value), map[string]string{"placeholder": tok.Value})
		}
	}
	return tokens, nil
}

func malformedPlaceholder() error {
	return model.NewKeyedError(model.ErrValidation, "transition_action_malformed_placeholder",
		"the prompt has an unpaired {{ or }}", nil)
}

// renderPromptTokens joins the tokens, putting value(name) in each
// placeholder's place.
func renderPromptTokens(tokens []promptToken, value func(name string) string) string {
	var b strings.Builder
	for _, tok := range tokens {
		if tok.Placeholder {
			b.WriteString(value(tok.Value))
		} else {
			b.WriteString(tok.Value)
		}
	}
	return b.String()
}

// promptPlaceholdersUsed is the set of placeholder names the tokens use.
func promptPlaceholdersUsed(tokens []promptToken) map[string]bool {
	used := make(map[string]bool)
	for _, tok := range tokens {
		if tok.Placeholder {
			used[tok.Value] = true
		}
	}
	return used
}
