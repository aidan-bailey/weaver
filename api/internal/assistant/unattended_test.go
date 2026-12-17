package assistant

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestDecideUnattended(t *testing.T) {
	tests := []struct {
		name       string
		tool       string
		input      string
		wantAllow  bool
		wantReason string
	}{
		{"update_items allowed fields", "update_items",
			`{"updates":[{"items":["A-1"],"title":"t","priority":"high","add_labels":["x"],"inbox":"add","inbox_position":0}]}`, true, ""},
		{"update_items complexity allowed", "update_items", `{"updates":[{"items":["A-1"],"complexity":"high"}]}`, true, ""},
		{"update_items forbidden status", "update_items", `{"updates":[{"items":["A-1"],"status":"done"}]}`, false, RunRefusedFields},
		{"update_items forbidden due_date", "update_items", `{"updates":[{"items":["A-1"],"due_date":"none"}]}`, false, RunRefusedFields},
		{"update_items unknown field", "update_items", `{"updates":[{"items":["A-1"],"colour":"red"}]}`, false, RunRefusedUnknownField},
		{"update_items without updates", "update_items", `{}`, false, RunRefusedMalformed},
		// A null list decodes to an empty one: the MCP server changes nothing for it.
		{"update_items null updates", "update_items", `{"updates":null}`, true, ""},
		{"create_items null items", "create_items", `{"items":null}`, true, ""},
		{"add_comments null edits", "add_comments", `{"comments":[{"item":"A-1","body":"x"}],"edits":null}`, true, ""},
		{"add_comments edits not an array", "add_comments", `{"comments":[],"edits":{"item":"A-1"}}`, false, RunRefusedMalformed},
		{"update_items second-cased updates key", "update_items",
			`{"updates":[{"items":["A-1"],"priority":"high"}],"Updates":[{"items":["A-1"],"status":"Done"}]}`, false, RunRefusedUnknownField},
		{"update_items unknown top-level key", "update_items", `{"updates":[{"items":["A-1"],"title":"t"}],"dry_run":true}`, false, RunRefusedUnknownField},
		{"update_items element not an object", "update_items", `{"updates":["A-1"]}`, false, RunRefusedMalformed},
		{"create_items allowed fields", "create_items",
			`{"items":[{"project":"A","title":"t","type":"bug","relations":[{"type":"blocks","target":"A-1"}],"ref":"r"}]}`, true, ""},
		{"create_items forbidden assignee", "create_items", `{"items":[{"project":"A","title":"t","assignee":"me"}]}`, false, RunRefusedFields},
		{"create_items unknown field", "create_items", `{"items":[{"project":"A","title":"t","estimate_minutes":5}]}`, false, RunRefusedUnknownField},
		{"create_items second-cased items key", "create_items",
			`{"items":[{"project":"A","title":"t"}],"ITEMS":[{"project":"A","title":"t","assignee":"me"}]}`, false, RunRefusedUnknownField},
		{"create_items unknown top-level key", "create_items", `{"items":[{"project":"A","title":"t"}],"dry_run":true}`, false, RunRefusedUnknownField},
		{"split_item allowed", "split_item", `{"anything":1}`, true, ""},
		{"add_attachments allowed", "add_attachments", `{"attachments":[{"item":"A-1","filename":"plan.md","content":"# Plan"}]}`, true, ""},
		{"split_item allowed without input", "split_item", ``, true, ""},
		{"relate_items allowed", "relate_items", `not json`, true, ""},
		{"add_comments allowed", "add_comments", `{"comments":[{"item":"A-1","body":"x"}]}`, true, ""},
		{"add_comments empty edits", "add_comments", `{"comments":[],"edits":[]}`, true, ""},
		{"add_comments edits", "add_comments", `{"edits":[{"item":"A-1","comment_id":"c","body":"x"}]}`, false, RunRefusedCommentEdit},
		{"add_comments unknown key", "add_comments", `{"comments":[],"delete":true}`, false, RunRefusedUnknownField},
		{"log_time refused", "log_time", `{}`, false, RunRefusedTool},
		{"delete refused", "delete", `{}`, false, RunRefusedTool},
		{"unknown tool refused", "query-docs", `{}`, false, RunRefusedTool},
		{"input not an object", "update_items", `[]`, false, RunRefusedMalformed},
		{"input null", "create_items", `null`, false, RunRefusedMalformed},
		{"input empty", "add_comments", ``, false, RunRefusedInput},
		{"input not JSON", "update_items", `{"updates":`, false, RunRefusedMalformed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var input json.RawMessage
			if tc.input != "" {
				input = json.RawMessage(tc.input)
			}
			got := DecideUnattended(UnattendedStandard, RunItem{}, tc.tool, input)
			if got.Allow != tc.wantAllow || got.Reason != tc.wantReason {
				t.Fatalf("DecideUnattended(%s, %s) = %+v, want allow=%v reason=%q", tc.tool, tc.input, got, tc.wantAllow, tc.wantReason)
			}
			if got.Allow && (got.Message() != "" || got.Params != nil) {
				t.Errorf("an allowed call has message %q and params %v, want none", got.Message(), got.Params)
			}
			if !got.Allow && !strings.HasSuffix(got.Message(), "Leave this change to a person and say so in your hand-off.") {
				t.Errorf("Message() = %q, want it to end with the hand-off sentence", got.Message())
			}
		})
	}
}

func TestDecideUnattended_MixedCallRefusedNamingFields(t *testing.T) {
	input := json.RawMessage(`{"updates":[{"items":["A-1"],"priority":"high"},{"items":["A-2"],"status":"done","assignee":"me"}]}`)
	got := DecideUnattended(UnattendedStandard, RunItem{}, "update_items", input)
	if got.Allow || got.Reason != RunRefusedFields {
		t.Fatalf("got %+v, want a %q refusal", got, RunRefusedFields)
	}
	want := map[string]string{"tool": "update_items", "fields": "assignee, status"}
	if !reflect.DeepEqual(got.Params, want) {
		t.Fatalf("Params = %v, want %v", got.Params, want)
	}
	for _, field := range []string{"status", "assignee"} {
		if !strings.Contains(got.Message(), field) {
			t.Errorf("Message() = %q, want it to name %s", got.Message(), field)
		}
	}
}

// A forbidden field outranks an unknown one, whichever element comes first.
func TestDecideUnattended_ForbiddenFieldOutranksUnknown(t *testing.T) {
	input := json.RawMessage(`{"updates":[{"items":["A-1"],"colour":"red"},{"items":["A-2"],"status":"done"}]}`)
	got := DecideUnattended(UnattendedStandard, RunItem{}, "update_items", input)
	if got.Reason != RunRefusedFields || got.Params["fields"] != "status" {
		t.Fatalf("got %+v, want a %q refusal naming status", got, RunRefusedFields)
	}
}

func TestDecideUnattended_UnknownFieldRefused(t *testing.T) {
	got := DecideUnattended(UnattendedStandard, RunItem{}, "update_items", json.RawMessage(`{"updates":[{"items":["A-1"],"colour":"red"}]}`))
	if got.Allow || got.Reason != RunRefusedUnknownField || got.Params["field"] != "colour" || got.Params["tool"] != "update_items" {
		t.Fatalf("got %+v, want an %q refusal naming colour", got, RunRefusedUnknownField)
	}
	if !strings.Contains(got.Message(), "colour") {
		t.Errorf("Message() = %q, want it to name colour", got.Message())
	}
}

func TestDecideUnattended_CommentEditsRefused(t *testing.T) {
	if got := DecideUnattended(UnattendedStandard, RunItem{}, "add_comments", json.RawMessage(`{"comments":[{"item":"A-1","body":"x"}]}`)); !got.Allow {
		t.Fatalf("adding a comment: got %+v, want allowed", got)
	}
	got := DecideUnattended(UnattendedStandard, RunItem{}, "add_comments", json.RawMessage(`{"edits":[{"item":"A-1","comment_id":"c","body":"x"}]}`))
	if got.Allow || got.Reason != RunRefusedCommentEdit || got.Params != nil {
		t.Fatalf("editing a comment: got %+v, want a %q refusal with no params", got, RunRefusedCommentEdit)
	}
}

func TestDecideUnattended_MissingInputRefused(t *testing.T) {
	got := DecideUnattended(UnattendedStandard, RunItem{}, "update_items", nil)
	if got.Allow || got.Reason != RunRefusedInput || got.Params["tool"] != "update_items" {
		t.Fatalf("got %+v, want an %q refusal", got, RunRefusedInput)
	}
}

// Each reason has its own text for the model, naming the tool where it has one.
func TestUnattendedDecision_MessagePerReason(t *testing.T) {
	reasons := map[string]string{
		RunRefusedFields:       "status",
		RunRefusedUnknownField: "colour",
		RunRefusedCommentEdit:  "edit existing",
		RunRefusedTool:         "update_items",
		RunRefusedInput:        "missing or too large",
		RunRefusedMalformed:    "not in a form",
		RunRefusedReadOnly:     "only read",
		RunRefusedOtherItem:    "A-1",
	}
	fallback := UnattendedDecision{Reason: "no such reason"}.Message()
	seen := map[string]string{}
	for reason, part := range reasons {
		d := refuseUnattended(reason, "tool", "update_items", "fields", "status", "field", "colour", "item", "A-1")
		msg := d.Message()
		if msg == fallback || !strings.Contains(msg, part) || !strings.HasSuffix(msg, handOffSentence) {
			t.Errorf("%s: Message() = %q, want its own text with %q and the hand-off sentence", reason, msg, part)
		}
		if other, ok := seen[msg]; ok {
			t.Errorf("%s and %s share the message %q", reason, other, msg)
		}
		seen[msg] = reason
	}
	if got := (UnattendedDecision{Reason: RunRefusedMalformed, Params: map[string]string{"tool": "add_comments"}}).Message(); !strings.Contains(got, "add_comments") {
		t.Errorf("malformed: Message() = %q, want it to name the tool", got)
	}
}

func TestDecideUnattended_OtherToolsRefused(t *testing.T) {
	for _, tool := range []string{"log_time", "update_project", "save_transition_actions", "save_labels", "delete", "query-docs"} {
		got := DecideUnattended(UnattendedStandard, RunItem{}, tool, json.RawMessage(`{}`))
		if got.Allow || got.Reason != RunRefusedTool || got.Params["tool"] != tool {
			t.Errorf("%s: got %+v, want a %q refusal", tool, got, RunRefusedTool)
		}
	}
}

// mcp/ is its own Go module, so nothing compiles between the tools it
// registers and the field lists. These tests read its checked-in files, so a
// new field fails a test instead of being silently refused.
const mcpDir = "../../../mcp/"

// Every write or delete tool of every runner set has a row, and every row is
// such a tool of some set. ToolSets is held to mcp/toolset.json by
// TestToolSets_MatchTheMCPSets.
func TestDecideUnattended_ClassifiesEveryRunnerWriteTool(t *testing.T) {
	asking := map[string]bool{}
	for _, set := range ToolSets {
		for _, tool := range set.Tools {
			if tool.Kind != ToolWrite && tool.Kind != ToolDelete {
				continue
			}
			asking[tool.Name] = true
			if _, ok := unattendedTools[tool.Name]; !ok {
				t.Errorf("%s (%s tool of the %s set) is not in unattendedTools: classify it as allowed, refused or inspected", tool.Name, tool.Kind, set.Name)
			}
		}
	}
	if len(asking) == 0 {
		t.Fatal("no runner set has a write or delete tool")
	}
	// Every row is a tool that still exists, so a removed tool leaves no stale row.
	for name := range unattendedTools {
		if !asking[name] {
			t.Errorf("unattendedTools names %s, which no runner set has as a write or delete tool", name)
		}
	}
}

var schemaProperty = regexp.MustCompile(`(?m)^"([a-z_]+)":\{`)

// schemaProperties returns the properties a tool's schema source starts a line
// with, less the names in nested.
func schemaProperties(t *testing.T, file string, nested ...string) []string {
	t.Helper()
	raw, err := os.ReadFile(mcpDir + file)
	if err != nil {
		t.Fatalf("reading %s: %v", file, err)
	}
	var out []string
	for _, m := range schemaProperty.FindAllStringSubmatch(string(raw), -1) {
		if !slices.Contains(nested, m[1]) {
			out = append(out, m[1])
		}
	}
	if len(out) == 0 {
		t.Fatalf("%s: found no schema property; has its layout changed?", file)
	}
	return out
}

func TestDecideUnattended_ClassifiesEveryUpdateItemsField(t *testing.T) {
	for _, p := range schemaProperties(t, "tool_update_items.go") {
		if !slices.Contains(updateItemsFields, p) && !slices.Contains(unattendedForbiddenFields, p) {
			t.Errorf("update_items property %q is neither allowed nor forbidden for an unattended run", p)
		}
	}
}

func TestDecideUnattended_ClassifiesEveryCreateItemsField(t *testing.T) {
	// "target" is a property of a relation, not of an item.
	for _, p := range schemaProperties(t, "tool_create_items.go", "target") {
		if !slices.Contains(createItemsFields, p) && !slices.Contains(unattendedForbiddenFields, p) {
			t.Errorf("create_items property %q is neither allowed nor forbidden for an unattended run", p)
		}
	}
}

// A top-level key beside updates or items is refused by name, before any
// element is read: a JSON decoder may match a differently cased key to the
// same field.
func TestDecideUnattended_ExtraTopLevelKeyNamed(t *testing.T) {
	got := DecideUnattended(UnattendedStandard, RunItem{}, "update_items", json.RawMessage(`{"updates":[{"items":["A-1"]}],"Updates":[{"items":["A-1"],"status":"Done"}]}`))
	if got.Allow || got.Reason != RunRefusedUnknownField || got.Params["field"] != "Updates" || got.Params["tool"] != "update_items" {
		t.Fatalf("got %+v, want an %q refusal naming Updates", got, RunRefusedUnknownField)
	}
}

// read_only refuses every call that asks: every write or delete tool of every
// runner set (the author set's add_attachments too), and a tool no set has.
func TestDecideUnattended_ReadOnlyRefusesEveryCall(t *testing.T) {
	tools := []string{"query-docs"}
	for _, set := range ToolSets {
		for _, tool := range set.Tools {
			if (tool.Kind == ToolWrite || tool.Kind == ToolDelete) && !slices.Contains(tools, tool.Name) {
				tools = append(tools, tool.Name)
			}
		}
	}
	if !slices.Contains(tools, "add_attachments") {
		t.Fatalf("no runner set has add_attachments as a write tool: %v", tools)
	}
	for _, tool := range tools {
		got := DecideUnattended(UnattendedReadOnly, RunItem{}, tool, json.RawMessage(`{"comments":[{"item":"A-1","body":"x"}]}`))
		if got.Allow || got.Reason != RunRefusedReadOnly || got.Params["tool"] != tool {
			t.Errorf("%s: got %+v, want a %q refusal naming the tool", tool, got, RunRefusedReadOnly)
		}
		if !strings.Contains(got.Message(), tool) || !strings.HasSuffix(got.Message(), "Leave this change to a person and say so in your hand-off.") {
			t.Errorf("%s: Message() = %q, want it to name the tool and end with the hand-off sentence", tool, got.Message())
		}
	}
}

func TestDecideUnattended_UnknownRuleRefusesEverything(t *testing.T) {
	for _, rule := range []string{UnattendedOff, "", "Standard", "designer"} {
		got := DecideUnattended(rule, RunItem{}, "split_item", json.RawMessage(`{}`)) // split_item is allowed under standard
		if got.Allow || got.Reason != RunRefusedTool {
			t.Errorf("rule %q: got %+v, want a %q refusal", rule, got, RunRefusedTool)
		}
	}
}

const handOffSentence = "Leave this change to a person and say so in your hand-off."

func TestDecideUnattended_OwnItem(t *testing.T) {
	tests := []struct {
		name       string
		tool       string
		input      string
		wantAllow  bool
		wantReason string
	}{
		{"comment on the item", "add_comments", `{"comments":[{"item":"A-1","body":"x","internal":true}]}`, true, ""},
		{"comment with namespace and empty edits", "add_comments", `{"comments":[{"item":"acme/A-1","body":"x"}],"edits":[]}`, true, ""},
		{"no comments", "add_comments", `{"comments":[]}`, true, ""},
		// A null list decodes to an empty one: the MCP server writes nothing for it.
		{"null comments list", "add_comments", `{"comments":null}`, true, ""},
		{"null attachments list", "add_attachments", `{"attachments":null}`, true, ""},
		{"text attachment", "add_attachments",
			`{"attachments":[{"item":"A-1","filename":"spec.md","content":"# S","content_type":"text/markdown","comment":"c"}]}`, true, ""},
		{"base64 attachment", "add_attachments", `{"attachments":[{"item":"A-1","filename":"a.png","content_base64":"AA=="}]}`, true, ""},
		{"show_screen", "show_screen", `{"html":"<p>x</p>"}`, true, ""},
		{"show_screen without input", "show_screen", ``, true, ""},

		{"comment on another item", "add_comments", `{"comments":[{"item":"A-2","body":"x"}]}`, false, RunRefusedOtherItem},
		{"batch with another item", "add_comments", `{"comments":[{"item":"A-1","body":"x"},{"item":"A-2","body":"x"}]}`, false, RunRefusedOtherItem},
		{"comment in another namespace", "add_comments", `{"comments":[{"item":"other/A-1","body":"x"}]}`, false, RunRefusedOtherItem},
		{"attachment on another project", "add_attachments", `{"attachments":[{"item":"B-1","filename":"a.md","content":"x"}]}`, false, RunRefusedOtherItem},
		{"comment without item", "add_comments", `{"comments":[{"body":"x"}]}`, false, RunRefusedOtherItem},
		{"attachment without item", "add_attachments", `{"attachments":[{"filename":"a.md","content":"x"}]}`, false, RunRefusedOtherItem},

		{"comment edit", "add_comments", `{"edits":[{"item":"A-1","comment_id":"c","body":"x"}]}`, false, RunRefusedCommentEdit},

		{"top-level key cased differently", "add_comments", `{"comments":[{"item":"A-1","body":"x"}],"Comments":[{"item":"A-2","body":"x"}]}`, false, RunRefusedUnknownField},
		{"comment field cased differently", "add_comments", `{"comments":[{"item":"A-1","body":"x","Item":"B-1"}]}`, false, RunRefusedUnknownField},
		{"attachment path", "add_attachments", `{"attachments":[{"item":"A-1","filename":"x","path":"/etc/x"}]}`, false, RunRefusedUnknownField},
		{"attachments top-level item", "add_attachments", `{"attachments":[{"item":"A-1","filename":"x","content":"y"}],"item":"A-1"}`, false, RunRefusedUnknownField},
		{"unknown field outranks another item", "add_comments", `{"comments":[{"item":"A-2","body":"x"},{"item":"A-1","body":"x","colour":"red"}]}`, false, RunRefusedUnknownField},

		{"comments without input", "add_comments", ``, false, RunRefusedInput},
		{"comments input an array", "add_comments", `[]`, false, RunRefusedMalformed},
		{"comments not an array", "add_comments", `{"comments":"x"}`, false, RunRefusedMalformed},
		{"comment item not a string", "add_comments", `{"comments":[{"item":5,"body":"x"}]}`, false, RunRefusedMalformed},
		{"edits not an array", "add_comments", `{"edits":"x"}`, false, RunRefusedMalformed},
		{"comment not an object", "add_comments", `{"comments":["A-1"]}`, false, RunRefusedMalformed},
		{"attachments without a list", "add_attachments", `{}`, false, RunRefusedMalformed},

		{"update_items", "update_items", `{"updates":[{"items":["A-1"],"title":"t"}]}`, false, RunRefusedTool},
		{"create_items", "create_items", `{"items":[{"project":"A","title":"t"}]}`, false, RunRefusedTool},
		{"split_item", "split_item", `{}`, false, RunRefusedTool},
		{"relate_items", "relate_items", `{}`, false, RunRefusedTool},
		{"delete", "delete", `{}`, false, RunRefusedTool},
		{"unknown tool", "query-docs", `{}`, false, RunRefusedTool},
	}
	item := RunItem{Namespace: "acme", ProjectKey: "A", Number: 1}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var input json.RawMessage
			if tc.input != "" {
				input = json.RawMessage(tc.input)
			}
			got := DecideUnattended(UnattendedOwnItem, item, tc.tool, input)
			if got.Allow != tc.wantAllow || got.Reason != tc.wantReason {
				t.Fatalf("DecideUnattended(own_item, %s, %s) = %+v, want allow=%v reason=%q", tc.tool, tc.input, got, tc.wantAllow, tc.wantReason)
			}
			if got.Allow && (got.Message() != "" || got.Params != nil) {
				t.Errorf("an allowed call has message %q and params %v, want none", got.Message(), got.Params)
			}
			if !got.Allow && !strings.HasSuffix(got.Message(), handOffSentence) {
				t.Errorf("Message() = %q, want it to end with the hand-off sentence", got.Message())
			}
		})
	}
}

// ownItemClassifies fails for each schema property of file that own_item
// neither accepts as a top-level key or an element field of tool, nor has in
// nested.
func ownItemClassifies(t *testing.T, tool, file string, topLevel []string, nested ...string) {
	t.Helper()
	for _, p := range schemaProperties(t, file, nested...) {
		if !slices.Contains(topLevel, p) && !slices.Contains(ownItemElementFields[tool], p) {
			t.Errorf("%s property %q is neither accepted nor listed as excluded for an own_item run", tool, p)
		}
	}
}

func TestDecideUnattended_OwnItemClassifiesEveryAddCommentsField(t *testing.T) {
	// "comment_id" is a property of an edit, and own_item refuses every edit.
	ownItemClassifies(t, "add_comments", "tool_add_comments.go", []string{"comments", "edits"}, "comment_id")
}

func TestDecideUnattended_OwnItemClassifiesEveryAddAttachmentsField(t *testing.T) {
	// tool_attachments.go also holds read_attachments, a read tool: its
	// "attachment_id", "start_line" and "end_line" belong to it.
	ownItemClassifies(t, "add_attachments", "tool_attachments.go", []string{"attachments"},
		"attachment_id", "start_line", "end_line")
}

// A run that does not know its item (the zero RunItem) may not comment or
// attach at all, whatever the call names; show_screen changes no Weaver data.
func TestDecideUnattended_OwnItemWithoutAnItemRefusesWrites(t *testing.T) {
	comment := json.RawMessage(`{"comments":[{"item":"A-1","body":"x"}]}`)
	attach := json.RawMessage(`{"attachments":[{"item":"A-1","filename":"a.md","content":"x"}]}`)
	for tool, input := range map[string]json.RawMessage{"add_comments": comment, "add_attachments": attach} {
		got := DecideUnattended(UnattendedOwnItem, RunItem{}, tool, input)
		want := map[string]string{"tool": tool}
		if got.Allow || got.Reason != RunRefusedTool || !reflect.DeepEqual(got.Params, want) {
			t.Errorf("%s: got %+v, want a %q refusal with params %v", tool, got, RunRefusedTool, want)
		}
	}
	if got := DecideUnattended(UnattendedOwnItem, RunItem{}, "show_screen", json.RawMessage(`{"html":"<p>x</p>"}`)); !got.Allow {
		t.Errorf("show_screen: got %+v, want it allowed", got)
	}
}

func TestDecideUnattended_OwnItemNamesTheItem(t *testing.T) {
	item := RunItem{Namespace: "acme", ProjectKey: "A", Number: 1}
	got := DecideUnattended(UnattendedOwnItem, item, "add_comments", json.RawMessage(`{"comments":[{"item":"A-2","body":"x"}]}`))
	want := map[string]string{"tool": "add_comments", "item": "A-1"}
	if got.Allow || got.Reason != RunRefusedOtherItem || !reflect.DeepEqual(got.Params, want) {
		t.Fatalf("got %+v, want an %q refusal with params %v", got, RunRefusedOtherItem, want)
	}
	for _, s := range []string{"A-1", "add_comments"} {
		if !strings.Contains(got.Message(), s) {
			t.Errorf("Message() = %q, want it to name %s", got.Message(), s)
		}
	}
}

// own_item allows exactly add_comments, add_attachments and show_screen of
// the runner sets' write and delete tools: any other, and any added later,
// is refused as a tool.
func TestDecideUnattended_OwnItemClassifiesEveryRunnerWriteTool(t *testing.T) {
	handled := []string{"add_comments", "add_attachments", ToolShowScreen}
	item := RunItem{Namespace: "acme", ProjectKey: "A", Number: 1}
	seen := map[string]bool{}
	for _, set := range ToolSets {
		for _, tool := range set.Tools {
			if tool.Kind != ToolWrite && tool.Kind != ToolDelete {
				continue
			}
			seen[tool.Name] = true
			got := DecideUnattended(UnattendedOwnItem, item, tool.Name, json.RawMessage(`{}`))
			if slices.Contains(handled, tool.Name) != (got.Reason != RunRefusedTool) {
				t.Errorf("%s (%s set): got %+v; own_item should refuse as %q only the tools other than %v", tool.Name, set.Name, got, RunRefusedTool, handled)
			}
		}
	}
	for _, name := range handled {
		if !seen[name] {
			t.Errorf("no runner set has %s as a write tool", name)
		}
	}
}
