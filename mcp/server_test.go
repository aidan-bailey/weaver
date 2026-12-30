package main

import (
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"testing"
)

// maxDefinitionBytes is the most the full set's tool definitions may take,
// as JSON. Every session that loads the server pays for them in its context
// before it sends a word. The 76 tools this set replaced took 48,446 bytes,
// and the target was half of that (24,000). The three symbol tools of
// ADEVT-644 (get_symbols, find_symbols, find_references) raised it. The label
// tools of ADEVT-703 (save_labels, delete's label kind) raised it, and
// ADEVT-1055's save_workflow raised it, and ADEVT-10's complexity levels
// on create_items, update_items and find_items raised it again, and
// ADEVT-1464's find_ci_runs (the shortest schema its seven arguments allow)
// raised it by what remained after that. ADEVT-2079's code graph tools
// (search_graph, find_graph_paths, get_graph) raised it: their three
// definitions take about 2,200 bytes.
const maxDefinitionBytes = 31400

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

// Each tool set registers exactly the tools toolset.json gives it, annotated
// from their kind. The assistant's permission lists and the prompts are tested
// against the same file (api/internal/assistant, api/internal/service), so
// this is what ties them to the tools a server really has.
func TestNewServer_RegistersEachToolSet(t *testing.T) {
	specs, err := loadToolSpecs()
	if err != nil {
		t.Fatal(err)
	}
	for _, set := range toolSets {
		s, err := newServer(env(map[string]string{"WEAVER_TOOLSET": set}))
		if err != nil {
			t.Fatalf("%s: %v", set, err)
		}
		tools := s.ListTools()
		var want, got []string
		for _, spec := range specs {
			if !slices.Contains(spec.Sets, set) {
				continue
			}
			want = append(want, spec.Name)
			tool := s.GetTool(spec.Name)
			if tool == nil {
				continue
			}
			if tool.Tool.Name != spec.Name {
				t.Errorf("%s: %s is defined as %q", set, spec.Name, tool.Tool.Name)
			}
			a := tool.Tool.Annotations
			if a.ReadOnlyHint == nil || a.DestructiveHint == nil {
				t.Errorf("%s: %s has no annotations", set, spec.Name)
				continue
			}
			if *a.ReadOnlyHint != (spec.Kind == kindRead) || *a.DestructiveHint != (spec.Kind == kindDelete) {
				t.Errorf("%s: %s (%s) is annotated readOnly=%v destructive=%v", set, spec.Name, spec.Kind, *a.ReadOnlyHint, *a.DestructiveHint)
			}
		}
		for name := range tools {
			got = append(got, name)
		}
		sort.Strings(want)
		sort.Strings(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s registers %v, want %v", set, got, want)
		}
	}
}

func TestNewServer_DefaultsToTheFullSet(t *testing.T) {
	s, err := newServer(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	// login is in the full set only.
	if s.GetTool("login") == nil {
		t.Error("with WEAVER_TOOLSET unset the server lacks login, a full-set tool")
	}
}

// A mistyped set must not start a server: falling back to the full set would
// hand an assistant or an agent tools it is not meant to have.
func TestNewServer_RefusesAnUnknownToolSet(t *testing.T) {
	if _, err := newServer(env(map[string]string{"WEAVER_TOOLSET": "asistant"})); err == nil || !strings.Contains(err.Error(), "asistant") {
		t.Fatalf("want an error naming the set, got %v", err)
	}
}

func TestToolImpls_MatchToolsetJSON(t *testing.T) {
	specs, err := loadToolSpecs()
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, spec := range specs {
		listed[spec.Name] = true
		if _, ok := toolImpls[spec.Name]; !ok {
			t.Errorf("toolset.json lists %s, which has no implementation", spec.Name)
		}
	}
	for name := range toolImpls {
		if !listed[name] {
			t.Errorf("%s is implemented and not in toolset.json, so no set registers it", name)
		}
	}
}

func TestToolDefinitions_FitTheSizeTarget(t *testing.T) {
	for _, set := range toolSets {
		s, err := newServer(env(map[string]string{"WEAVER_TOOLSET": set}))
		if err != nil {
			t.Fatal(err)
		}
		total := 0
		for name, tool := range s.ListTools() {
			raw, err := json.Marshal(tool.Tool)
			if err != nil {
				t.Fatalf("%s: %s does not encode: %v", set, name, err)
			}
			var def struct {
				Description string `json:"description"`
				InputSchema struct {
					Type string `json:"type"`
				} `json:"inputSchema"`
			}
			if err := json.Unmarshal(raw, &def); err != nil || def.Description == "" || def.InputSchema.Type != "object" {
				t.Errorf("%s: %s needs a description and an object schema (%v): %.200s", set, name, err, raw)
			}
			total += len(raw)
		}
		t.Logf("%s: %d tools, %d bytes of definitions", set, len(s.ListTools()), total)
		if total > maxDefinitionBytes {
			t.Errorf("%s: the tool definitions take %d bytes, over the %d target: shorten descriptions before adding more", set, total, maxDefinitionBytes)
		}
	}
}

// reader is the read-only set of Weaver's assistant runner: the read tools
// of the assistant set and nothing else.
func TestNewServer_ReaderRegistersTheReadTools(t *testing.T) {
	s, err := newServer(env(map[string]string{"WEAVER_TOOLSET": setReader}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for name := range s.ListTools() {
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"find_ci_runs", "find_graph_paths", "find_items", "find_memories", "find_references", "find_symbols", "find_users", "get_graph", "get_items", "get_projects", "get_symbols", "get_workflows", "read_code", "search_code", "search_graph"}
	if !slices.Equal(got, want) {
		t.Fatalf("reader tools %v, want %v", got, want)
	}
}

// author is the runner set of agents that write documents: the reader's
// tools, comments, the inline attachment tools and show_screen.
func TestNewServer_AuthorRegistersItsTools(t *testing.T) {
	s, err := newServer(env(map[string]string{"WEAVER_TOOLSET": setAuthor}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for name := range s.ListTools() {
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"add_attachments", "add_comments", "find_ci_runs", "find_graph_paths", "find_items", "find_memories", "find_references", "find_symbols", "find_users", "get_graph", "get_items", "get_projects", "get_symbols", "get_workflows", "read_attachments", "read_code", "search_code", "search_graph", "show_screen"}
	if !slices.Equal(got, want) {
		t.Fatalf("author tools %v, want %v", got, want)
	}
}

func TestRunnerSets_AreToolSets(t *testing.T) {
	for _, set := range runnerSets {
		if !slices.Contains(toolSets, set) {
			t.Errorf("runnerSets names %q, which toolSets does not know", set)
		}
	}
}
