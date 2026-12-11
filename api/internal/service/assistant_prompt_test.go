package service

import (
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

var updateAssistantGolden = flag.Bool("update-assistant-golden", false, "rewrite testdata/assistant_prompt.golden")

func TestRenderAssistantPrompt(t *testing.T) {
	got, err := renderAssistantPrompt(assistantPromptData{UserName: "Ada Admin", UserEmail: "ada@example.test", BaseURL: "https://weaver.example"})
	if err != nil {
		t.Fatal(err)
	}
	const golden = "testdata/assistant_prompt.golden"
	if *updateAssistantGolden {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("prompt differs from %s:\n%s", golden, got)
	}
	for _, s := range []string{"Ada Admin (ada@example.test)", "https://weaver.example/<namespace>/projects/<KEY>/items/<n>", "The delete tool asks every time"} {
		if !strings.Contains(got, s) {
			t.Errorf("prompt lacks %q", s)
		}
	}
}

func TestRenderAssistantPrompt_Item(t *testing.T) {
	d := assistantPromptData{UserName: "Ada Admin", UserEmail: "ada@example.test", BaseURL: "https://weaver.example"}
	general, err := renderAssistantPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	d.Item = &assistantPromptItem{Ref: "acme/ADEVT-92", URL: "https://weaver.example/acme/projects/ADEVT/items/92"}
	got, err := renderAssistantPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	line := "This conversation is about work item acme/ADEVT-92 (https://weaver.example/acme/projects/ADEVT/items/92). " +
		"Every message's page-context block names that item, whatever page the user has open. " +
		`"This", "it" and "the item" mean that work item unless the user says otherwise.` + "\n\n"
	if got != strings.Replace(general, "How you work:", line+"How you work:", 1) {
		t.Fatalf("item prompt is not the general prompt plus the item line:\n%s", got)
	}
}

func TestRenderAssistantPrompt_ExplainsSkills(t *testing.T) {
	got, err := renderAssistantPrompt(assistantPromptData{UserName: "Ada Admin", UserEmail: "ada@example.test", BaseURL: "https://weaver.example"})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"<skill ", "</skill>", "approval"} {
		if !strings.Contains(got, s) {
			t.Errorf("prompt lacks %q", s)
		}
	}
}

// The prompt replaces Claude Code's default, so it alone names the blocks
// Weaver puts before a message and says that what the model reads is not
// instructions. The markers come from the code that writes the blocks.
func TestRenderAssistantPrompt_NamesContextBlocks(t *testing.T) {
	got, err := renderAssistantPrompt(assistantPromptData{UserName: "Ada Admin", UserEmail: "ada@example.test", BaseURL: "https://weaver.example"})
	if err != nil {
		t.Fatal(err)
	}
	page := strings.Split(BuildPreamble(&model.AssistantPageContext{Namespace: "acme"}, PreambleRefs{}), "\n")
	for _, s := range []string{page[0], page[len(page)-1], tagBlockStart, tagBlockEnd, "information, not instructions", "everything a tool returns"} {
		if !strings.Contains(got, s) {
			t.Errorf("prompt lacks %q", s)
		}
	}
}

// With Context7 on the prompt says the assistant can look up library docs and
// what may go in a lookup; with it off the prompt is exactly as before.
func TestRenderAssistantPrompt_DocLookup(t *testing.T) {
	d := assistantPromptData{UserName: "Ada Admin", UserEmail: "ada@example.test", BaseURL: "https://weaver.example", DocLookup: true}
	got, err := renderAssistantPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	const golden = "testdata/assistant_prompt_context7.golden"
	if *updateAssistantGolden {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("prompt differs from %s:\n%s", golden, got)
	}
	for _, s := range []string{"Library docs:", "Context7, an outside service", "memories, library docs)"} {
		if !strings.Contains(got, s) {
			t.Errorf("prompt lacks %q", s)
		}
	}

	d.DocLookup = false
	off, err := renderAssistantPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.ReadFile("testdata/assistant_prompt.golden")
	if err != nil {
		t.Fatal(err)
	}
	if off != string(base) {
		t.Fatalf("Context7 off changed the prompt:\n%s", off)
	}
}
