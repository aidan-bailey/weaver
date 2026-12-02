package service

import (
	"flag"
	"os"
	"strings"
	"testing"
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
	for _, s := range []string{"Ada Admin (ada@example.test)", "https://weaver.example/<namespace>/projects/<KEY>/items/<n>", "set_namespace"} {
		if !strings.Contains(got, s) {
			t.Errorf("prompt lacks %q", s)
		}
	}
}
