package service

import (
	"reflect"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestTokenizePromptTemplate(t *testing.T) {
	cases := []struct {
		name   string
		prompt string
		want   []promptToken
	}{
		{"empty", "", nil},
		{"plain text", "plain text", []promptToken{{Value: "plain text"}}},
		{"single braces are text", "a {b} c", []promptToken{{Value: "a {b} c"}}},
		{"placeholder only", "{{title}}", []promptToken{{Placeholder: true, Value: "title"}}},
		{"spaces trimmed", "{{ title }} and {{\tdisplay_id\n}}", []promptToken{
			{Placeholder: true, Value: "title"}, {Value: " and "}, {Placeholder: true, Value: "display_id"},
		}},
		{"text around", "Work on {{display_id}}: {{title}}.", []promptToken{
			{Value: "Work on "}, {Placeholder: true, Value: "display_id"}, {Value: ": "}, {Placeholder: true, Value: "title"}, {Value: "."},
		}},
		{"escaped braces", `style=\{{color: red\}}`, []promptToken{{Value: "style={{color: red}}"}}},
		{"escape beside a placeholder", `\{{ {{title}} \}}`, []promptToken{
			{Value: "{{ "}, {Placeholder: true, Value: "title"}, {Value: " }}"},
		}},
		{"escaped closer then a brace", `\}}}`, []promptToken{{Value: "}}}"}}},
		{"lone backslash is text", `a\b \{ \}`, []promptToken{{Value: `a\b \{ \}`}}},
		{"brace after a placeholder", "{{title}}}", []promptToken{{Placeholder: true, Value: "title"}, {Value: "}"}}},
		{"unknown names still tokenize", "{{nope}}", []promptToken{{Placeholder: true, Value: "nope"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tokenizePromptTemplate(tc.prompt)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("tokens = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestTokenizePromptTemplate_Malformed(t *testing.T) {
	for _, prompt := range []string{
		"stray }} here",
		"open {{title",
		"{{a{b}}",
		"{{ti}tle}}",
		"{{{title}}}",
		"{{title}} }}",
		"{}}",
		`\{{title}}`,
	} {
		t.Run(prompt, func(t *testing.T) {
			_, err := tokenizePromptTemplate(prompt)
			wantKey(t, err, model.ErrValidation, "transition_action_malformed_placeholder")
		})
	}
}

func TestValidatePromptTemplate(t *testing.T) {
	for _, ok := range []string{"plain", `JSX style=\{{color: 'red'\}} for {{title}}`, "{{ url }}"} {
		if err := validatePromptTemplate(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	wantKey(t, validatePromptTemplate("{{Title}}"), model.ErrValidation, "transition_action_unknown_placeholder")
	wantKey(t, validatePromptTemplate("{{ }}"), model.ErrValidation, "transition_action_unknown_placeholder")
	wantKey(t, validatePromptTemplate(`\{{title}}`), model.ErrValidation, "transition_action_malformed_placeholder")
	// Only ASCII whitespace is trimmed from a name, as the admin form does.
	wantKey(t, validatePromptTemplate("{{title\u0085}}"), model.ErrValidation, "transition_action_unknown_placeholder")
	wantKey(t, validatePromptTemplate("{{\ufefftitle}}"), model.ErrValidation, "transition_action_unknown_placeholder")
	if err := validatePromptTemplate("{{ \t\n\r\f\vtitle\v }}"); err != nil {
		t.Errorf("ASCII whitespace around a name is trimmed: %v", err)
	}
	// The first }} closes a placeholder, so this one is named `title\`.
	wantKey(t, validatePromptTemplate(`{{title\}}`), model.ErrValidation, "transition_action_unknown_placeholder")
}

func TestRenderPromptTokens(t *testing.T) {
	tokens, err := tokenizePromptTemplate(`Fix {{ title }} in \{{x\}} for {{display_id}}{{title}}`)
	if err != nil {
		t.Fatal(err)
	}
	got := renderPromptTokens(tokens, func(name string) string { return "<" + name + ">" })
	want := "Fix <title> in {{x}} for <display_id><title>"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestPromptPlaceholdersUsed(t *testing.T) {
	tokens, err := tokenizePromptTemplate(`{{title}} {{ comments }} {{title}} \{{url\}}`)
	if err != nil {
		t.Fatal(err)
	}
	got := promptPlaceholdersUsed(tokens)
	if !reflect.DeepEqual(got, map[string]bool{"title": true, "comments": true}) {
		t.Fatalf("got %v", got)
	}
}
