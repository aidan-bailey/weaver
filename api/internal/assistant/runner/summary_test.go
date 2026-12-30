package runner

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/aidan-bailey/weaver/internal/assistant"
	"github.com/aidan-bailey/weaver/internal/model"
)

func TestSummarize(t *testing.T) {
	cases := []struct{ tool, input, want string }{
		// One target reads like a call that took no list.
		{"update_items", `{"updates":[{"items":["TF-141"],"status":"Done"}]}`, "update_items TF-141: status → Done"},
		{"update_items", `{"updates":[{"status":"Done","items":["acme/TF-1"],"priority":"high"}]}`, "update_items acme/TF-1: priority → high, status → Done"},
		{"get_items", `{"items":["TF-1"]}`, "get_items TF-1"},
		{"add_comments", `{"comments":[{"item":"TF-3","body":"Done."}]}`, "add_comments TF-3: body → Done."},
		{"add_attachments", `{"attachments":[{"item":"acme/TF-7","filename":"spec.md","content":"# Spec"}]}`, "add_attachments acme/TF-7: content → # Spec, filename → spec.md"},
		{"log_time", `{"entries":[{"item":"TF-2","minutes":30}]}`, "log_time TF-2: minutes → 30"},
		{"delete", `{"kind":"comment","targets":[{"item":"TF-1","id":"c1"}]}`, "delete comment TF-1: id → c1"},
		{"delete", `{"kind":"project","targets":[{"project":"acme/TF"}]}`, "delete project acme/TF"},
		{"read_code", `{"repository":"weaver","paths":[{"path":"api/main.go"}]}`, "read_code weaver: path → api/main.go"},
		{"search_code", `{"project":"TF","queries":["func main"]}`, "search_code TF: query → func main"},
		{"get_symbols", `{"repository":"weaver","paths":["a.go"]}`, "get_symbols weaver: path → a.go"},
		{"find_symbols", `{"project":"TF","names":["Total"]}`, "find_symbols TF: name → Total"},
		{"find_references", `{"repository":"weaver","symbols":[{"name":"Total","path":"a.go"}]}`, "find_references weaver: name → Total, path → a.go"},
		{"search_graph", `{"repository":"weaver","questions":["how is a mirror synced"]}`, "search_graph weaver: question → how is a mirror synced"},
		{"search_graph", `{"repository":"weaver","questions":["a","b"],"max_nodes":10}`, "search_graph weaver: 2 questions, max_nodes"},
		{"find_graph_paths", `{"repository":"weaver","paths":[{"from":"A","to":"B"}]}`, "find_graph_paths weaver: from → A, to → B"},
		{"find_graph_paths", `{"repository":"weaver","paths":[{"from":"A","to":"B"},{"from":"A","to":"C"}]}`, "find_graph_paths weaver: 2 paths"},
		{"get_graph", `{"repositories":["weaver"]}`, "get_graph weaver"},
		{"get_graph", `{"repositories":["weaver","loom"]}`, "get_graph: 2 repositories"},
		{"update_project", `{"project":"TF","members":[{"user":"ann@x.io","role":"admin"}]}`, "update_project TF: role → admin, user → ann@x.io"},
		// Several targets: how many, and the fields set, without values.
		{"update_items", `{"updates":[{"items":["TF-1","TF-2"],"parent":"TF-9"},{"items":["TF-3"],"parent":"TF-9"}]}`, "update_items: 3 items, parent"},
		{"get_items", `{"items":["TF-1","TF-2"],"include":["comments"]}`, "get_items: 2 items, include"},
		{"create_items", `{"items":[{"project":"TF","title":"A","type":"bug"},{"project":"TF","title":"B"}]}`, "create_items: 2 items, type"},
		{"add_comments", `{"comments":[{"item":"TF-1","body":"a"},{"item":"TF-2","body":"b"}],"edits":[{"item":"TF-3","comment_id":"c","body":"c"}]}`, "add_comments: 2 comments, 1 edit, body"},
		{"relate_items", `{"add":[{"from":"TF-1","type":"blocks","to":"TF-2"}],"remove":[{"from":"TF-1","type":"blocks","to":"TF-3"}]}`, "relate_items: 1 relation to add, 1 relation to remove, type"},
		{"delete", `{"kind":"item","targets":[{"item":"TF-1"},{"item":"TF-2"},{"item":"TF-3"}]}`, "delete item: 3 targets"},
		{"update_project", `{"project":"TF","name":"New","members":[{"user":"a@x.io"},{"user":"b@x.io","remove":true}]}`, "update_project TF: 2 members, remove, name"},
		{"save_transition_actions", `{"workflow":"Default","transition":"Open -> Done","actions":[{"action_type":"prompt_session","prompt":"x"},{"id":"a1","enabled":false}]}`, "save_transition_actions Default: 2 actions, action_type, enabled, prompt, transition"},
		{"save_labels", `{"labels":[{"name":"size/XS","color":"#22c55e"}]}`, "save_labels: color → #22c55e, name → size/XS"},
		{"save_labels", `{"labels":[{"project":"TF","label":"bug","color":"#112233"}]}`, "save_labels TF: color → #112233, label → bug"},
		{"save_labels", `{"labels":[{"name":"size/XS","color":"#22c55e","description":"One file, a few lines"},{"label":"size/S","color":"#84cc16"}]}`, "save_labels: 2 labels, color, description, name"},
		{"delete", `{"kind":"label","targets":[{"label":"size/XL"}]}`, "delete label: label → size/XL"},
		{"delete", `{"kind":"label","targets":[{"label":"size/XL"},{"label":"bug","namespace":"acme"}]}`, "delete label: 2 targets"},
		// No target list: the fields as given.
		{"split_item", `{"item":"TF-7"}`, "split_item TF-7"},
		{"find_items", `{"project":"TF","status":["Open"]}`, `find_items TF: status → ["Open"]`},
		{"update_project", `{"create":{"key":"AL","name":"Alpha"}}`, `update_project: create → {"key":"AL","name":"Alpha"}`},
		{"save_transition_actions", `{"workflow":"Default","transition":"t1","order":["a2","a1"]}`, `save_transition_actions Default: order → ["a2","a1"], transition → t1`},
		{"find_users", `{}`, "find_users"},
		{"find_users", ``, "find_users"},
		{"weird", `not json`, "weird"},
	}
	for _, c := range cases {
		if got := Summarize(c.tool, []byte(c.input)); got != c.want {
			t.Errorf("Summarize(%s, %s)\n got %q\nwant %q", c.tool, c.input, got, c.want)
		}
	}
}

func TestSummarize_CutsLongValues(t *testing.T) {
	long := strings.Repeat("é", 80)
	got := Summarize("add_comments", []byte(`{"comments":[{"item":"TF-3","body":"`+long+`"}]}`))
	want := "add_comments TF-3: body → " + strings.Repeat("é", 60) + "…"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

// A screen's summary is its title: the html is a page, never a line.
func TestSummarize_ShowScreenIsItsTitle(t *testing.T) {
	if got := Summarize("show_screen", []byte(`{"title":"Layouts","html":"<h2>Pick</h2>"}`)); got != "Layouts" {
		t.Errorf("got %q, want Layouts", got)
	}
	// The API stores the title cleaned and never cut (an 80-character one is
	// kept whole), and the page matches a line to its screen by that title.
	long := strings.Repeat("é", model.AssistantScreenTitleMaxRunes)
	if got := Summarize("show_screen", []byte(`{"title":"`+long+`","html":"<p>x</p>"}`)); got != long {
		t.Errorf("80-rune title: got %q, want it whole", got)
	}
	// A title over the cap is refused by the tool and the API, so its line is cut.
	over := strings.Repeat("é", 500)
	if got := Summarize("show_screen", []byte(`{"title":"`+over+`","html":"<p>x</p>"}`)); got != long+"…" {
		t.Errorf("500-rune title: got %d runes, want the first %d and an ellipsis", utf8.RuneCountInString(got), model.AssistantScreenTitleMaxRunes)
	}
	// A tab and surrounding spaces and newlines: the line reads as the stored title does.
	got := Summarize("show_screen", []byte(`{"title":"  \tTwo layouts\n ","html":"<p>x</p>"}`))
	if want := model.NormalizeScreenTitle("  \tTwo layouts\n "); got != want || got != "Two layouts" {
		t.Errorf("messy title: got %q, want %q", got, want)
	}
	if got := Summarize("show_screen", []byte(`{"html":"<p>x</p>"}`)); got != "show_screen" {
		t.Errorf("no title: got %q, want the tool's name", got)
	}
}

func TestSummarize_CapsTotal(t *testing.T) {
	input := `{"a":"` + strings.Repeat("x", 59) + `","b":"` + strings.Repeat("y", 59) + `","c":"` + strings.Repeat("z", 59) + `","d":"` + strings.Repeat("w", 59) + `"}`
	got := Summarize("update_project", []byte(input))
	if n := utf8.RuneCountInString(got); n > 200 {
		t.Fatalf("summary has %d runes", n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("capped summary should end with …: %q", got)
	}
}

func TestTargetCount(t *testing.T) {
	cases := []struct {
		tool, input string
		want        int
	}{
		{"update_items", `{"updates":[{"items":["TF-1","TF-2"]},{"items":["TF-3"]}]}`, 3},
		{"add_comments", `{"comments":[{"item":"TF-1"}],"edits":[{"item":"TF-2"},{"item":"TF-3"}]}`, 3},
		{"delete", `{"kind":"item","targets":[{"item":"TF-1"}]}`, 1},
		{"update_project", `{"project":"TF","name":"x"}`, 0},
		{"split_item", `{"item":"TF-1"}`, 0},
		{"update_items", `{"updates":"oops"}`, 0},
		{"update_items", `not json`, 0},
		{"unknown_tool", `{"items":["a","b"]}`, 0},
	}
	for _, c := range cases {
		if got := TargetCount(c.tool, []byte(c.input)); got != c.want {
			t.Errorf("TargetCount(%s, %s) = %d, want %d", c.tool, c.input, got, c.want)
		}
	}
}

// Every list of toolTargets belongs to a tool some runner set has, so a
// renamed tool cannot leave its batches counted as one target.
func TestToolTargets_NameRunnerTools(t *testing.T) {
	for tool := range toolTargets {
		if !slices.ContainsFunc(assistant.ToolSets, func(s assistant.ToolSet) bool { return s.Has(tool) }) {
			t.Errorf("toolTargets lists %s, which no runner set has (assistant.ToolSets, held to mcp/toolset.json)", tool)
		}
	}
}
