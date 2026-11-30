package service

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mattn/go-runewidth"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata golden files")

func testWidth(s string) int {
	c := runewidth.NewCondition()
	c.EastAsianWidth = false
	return c.StringWidth(s)
}

func TestAgentSessionTitle(t *testing.T) {
	if got := agentSessionTitle("PROJ-23", "Fix   login\nredirect"); got != "[PROJ-23] Fix login redirect" {
		t.Fatalf("short title: %q", got)
	}
	long := agentSessionTitle("PROJ-23", "Make the sidebar remember its collapsed state across reloads")
	if testWidth(long) > 32 || !strings.HasPrefix(long, "[PROJ-23] Make") || !strings.HasSuffix(long, "…") {
		t.Fatalf("long title: %q (width %d)", long, testWidth(long))
	}
	wide := agentSessionTitle("P-1", "日本語のタイトルがとても長いのでカットされる")
	if testWidth(wide) > 32 || !strings.HasPrefix(wide, "[P-1] 日本") || !strings.HasSuffix(wide, "…") {
		t.Fatalf("wide title: %q (width %d)", wide, testWidth(wide))
	}
}

func goldenPromptData() agentPromptData {
	return agentPromptData{
		DisplayID:     "PROJ-23",
		Title:         "Fix login redirect",
		Type:          "bug",
		ItemURL:       "http://weaver.test/acme/projects/PROJ/items/23",
		RepoName:      "acme/weaver",
		DefaultBranch: "main",
		Description:   "After login the app sends people to /home instead of where they were.",
		Instructions:  "Start with the API side only.",
	}
}

func TestRenderAgentPrompt_Golden(t *testing.T) {
	got, err := renderAgentPrompt(goldenPromptData())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "agent_prompt.golden")
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden (run with -update to create it): %v", err)
	}
	if got != string(want) {
		t.Fatalf("prompt differs from %s:\n--- got ---\n%s\n--- want ---\n%s", path, got, want)
	}
}

func TestRenderAgentPrompt_Optional(t *testing.T) {
	d := goldenPromptData()
	d.Instructions = ""
	d.Description = ""
	d.DefaultBranch = ""
	got, err := renderAgentPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"## Extra instructions", "default branch", "was cut"} {
		if strings.Contains(got, absent) {
			t.Errorf("prompt should not contain %q:\n%s", absent, got)
		}
	}
	if !strings.Contains(got, "(No description.)") {
		t.Errorf("an empty description should say so:\n%s", got)
	}
}

func TestRenderAgentPrompt_CutsDescription(t *testing.T) {
	d := goldenPromptData()
	d.Description = strings.Repeat("é", 40000) // 80,000 bytes
	got, err := renderAgentPrompt(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) > loomMaxPromptBytes {
		t.Fatalf("prompt is %d bytes, over %d", len(got), loomMaxPromptBytes)
	}
	if !strings.Contains(got, "get_work_item") || !strings.Contains(got, "was cut") {
		t.Fatal("a cut description must say so and point at get_work_item")
	}
	if !strings.Contains(got, "Start with the API side only.") || !strings.Contains(got, "Prefix every commit message with [PROJ-23].") {
		t.Fatal("only the description may be cut")
	}
	if !strings.Contains(got, "éé") || strings.ContainsRune(got, '\uFFFD') {
		t.Fatal("the cut must keep whole runes")
	}
}
