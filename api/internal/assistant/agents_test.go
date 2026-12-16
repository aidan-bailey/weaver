package assistant

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

var agentKeyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

func TestBuiltinAgents_AreWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, b := range BuiltinAgents {
		if !agentKeyRe.MatchString(b.Key) {
			t.Errorf("key %q is not a valid agent key", b.Key)
		}
		if seen[b.Key] {
			t.Errorf("key %q is used twice", b.Key)
		}
		seen[b.Key] = true
		if _, ok := ToolSetByName(b.ToolSet); !ok {
			t.Errorf("%s: unknown tool set %q", b.Key, b.ToolSet)
		}
		if !ValidUnattendedRule(b.UnattendedRule) {
			t.Errorf("%s: invalid unattended rule %q", b.Key, b.UnattendedRule)
		}
		found := false
		for _, icon := range AgentIcons {
			found = found || icon == b.Icon
		}
		if !found {
			t.Errorf("%s: icon %q is not in AgentIcons", b.Key, b.Icon)
		}
		if n := utf8.RuneCountInString(b.Name); n < 1 || n > 40 {
			t.Errorf("%s: name is %d characters, want 1 to 40", b.Key, n)
		}
		if n := utf8.RuneCountInString(b.Description); n < 1 || n > 200 || strings.ContainsAny(b.Description, "\r\n") {
			t.Errorf("%s: description must be 1 to 200 characters on one line", b.Key)
		}
		if b.Instructions == "" || len(b.Instructions) > MaxAgentInstructionsBytes {
			t.Errorf("%s: instructions are %d bytes, want 1 to %d", b.Key, len(b.Instructions), MaxAgentInstructionsBytes)
		}
	}
	if len(BuiltinAgents) == 0 {
		t.Fatal("no built-in agents")
	}
}

func TestBuiltinAgents_TheAssistant(t *testing.T) {
	raw, err := os.ReadFile("assistant_instructions.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := BuiltinAgent{
		Key: "assistant", Name: "Assistant", Description: "The general assistant", Icon: "sparkles",
		ToolSet: "assistant", UnattendedRule: "standard", Instructions: strings.TrimSpace(string(raw)),
	}
	got, ok := BuiltinAgentByKey("assistant")
	if !ok {
		t.Fatal("no built-in assistant")
	}
	if got != want {
		t.Fatalf("assistant = %+v\nwant %+v", got, want)
	}
	if _, ok := BuiltinAgentByKey("nope"); ok {
		t.Error(`BuiltinAgentByKey("nope") found an agent`)
	}
}

func TestBuiltinAgents_TheDesigner(t *testing.T) {
	raw, err := os.ReadFile("designer_instructions.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := BuiltinAgent{
		Key: "designer", Name: "Designer", Description: "Turns a work item into an approved spec", Icon: "pen-tool",
		ToolSet: "author", UnattendedRule: "own_item", Instructions: strings.TrimSpace(string(raw)),
	}
	got, ok := BuiltinAgentByKey("designer")
	if !ok {
		t.Fatal("no built-in designer")
	}
	if got != want {
		t.Fatalf("designer = %+v\nwant %+v", got, want)
	}
}

func TestBuiltinAgents_ThePlanner(t *testing.T) {
	raw, err := os.ReadFile("planner_instructions.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := BuiltinAgent{
		Key: "planner", Name: "Planner", Description: "Turns an approved spec into an implementation plan", Icon: "clipboard-list",
		ToolSet: "author", UnattendedRule: "own_item", Instructions: strings.TrimSpace(string(raw)),
	}
	got, ok := BuiltinAgentByKey(AgentKeyPlanner)
	if !ok {
		t.Fatal("no built-in planner")
	}
	if got != want {
		t.Fatalf("planner = %+v\nwant %+v", got, want)
	}
}

// The plan's head is what Implement (ADEVT-752) reads, and loom's flow
// section and its dialog don't exist for a Weaver agent.
func TestBuiltinAgents_PlannerInstructions(t *testing.T) {
	b, _ := BuiltinAgentByKey(AgentKeyPlanner)
	for _, s := range []string{"**Item:**", "**Planned against:**", "**Spec:**", "**Execution:**",
		"plan.md", "spec.md", "Subagent-driven", "Native",
		"superpowers:subagent-driven-development", "superpowers:executing-plans", "Moved from"} {
		if !strings.Contains(b.Instructions, s) {
			t.Errorf("the planner's instructions lack %q", s)
		}
	}
	for _, s := range []string{"loom flow", "AskUserQuestion", "Supervised", "docs/superpowers/plans/", "human partner"} {
		if strings.Contains(b.Instructions, s) {
			t.Errorf("the planner's instructions still say %q", s)
		}
	}
	// The plan's head lines come in the order the spec fixes, right after
	// the "For agentic workers" line: Implement reads them in that order.
	const workers = "**For agentic workers:**"
	prev, at := workers, strings.Index(b.Instructions, workers)
	if at < 0 {
		t.Fatalf("the planner's instructions lack %q", workers)
	}
	for _, s := range []string{"**Item:**", "**Planned against:**", "**Spec:**", "**Execution:**"} {
		i := strings.Index(b.Instructions, s)
		if i < at {
			t.Errorf("%q is at %d, before %q at %d", s, i, prev, at)
		}
		prev, at = s, i
	}
}

// What the tools really do: get_items' include replaces its default
// sections, attachments come oldest first with no dates, read_code's ref
// takes a branch or a tag (never a commit), and an item may arrive with no
// linked repository or several. A revision answers the comments that sent
// the item back.
func TestBuiltinAgents_PlannerInstructionsFitTheTools(t *testing.T) {
	b, _ := BuiltinAgentByKey(AgentKeyPlanner)
	for _, s := range []string{
		`include ["comments", "attachments", "repositories"]`,
		"oldest first",
		"the last spec.md",
		"the last plan.md",
		"exactly one linked repository",
		"the comments after the latest plan hand-off",
		"your last read of that branch",
	} {
		if !strings.Contains(b.Instructions, s) {
			t.Errorf("the planner's instructions lack %q", s)
		}
	}
	for _, s := range []string{"at the newest", "the newest spec.md", "the newest plan.md", "with its attachments and comments"} {
		if strings.Contains(b.Instructions, s) {
			t.Errorf("the planner's instructions still say %q", s)
		}
	}
}

func TestAgentIcons_LeaveOutTheLoomAgentsBot(t *testing.T) {
	seen := map[string]bool{}
	for _, icon := range AgentIcons {
		if icon == "bot" {
			t.Error(`"bot" is the loom agents' icon and is not an agent icon`)
		}
		if seen[icon] {
			t.Errorf("icon %q is listed twice", icon)
		}
		seen[icon] = true
	}
}

func TestValidUnattendedRule(t *testing.T) {
	for _, ok := range []string{"off", "read_only", "standard", "own_item"} {
		if !ValidUnattendedRule(ok) {
			t.Errorf("%q is not valid", ok)
		}
	}
	for _, bad := range []string{"", "Standard", "designer"} {
		if ValidUnattendedRule(bad) {
			t.Errorf("%q is valid", bad)
		}
	}
}
