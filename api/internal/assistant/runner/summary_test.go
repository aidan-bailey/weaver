package runner

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSummarize(t *testing.T) {
	cases := []struct{ tool, input, want string }{
		{"update_work_item", `{"display_id":"TF-141","status":"Done"}`, "update_work_item TF-141: status → Done"},
		{"delete_project", `{"project_key":"TF"}`, "delete_project TF"},
		{"update_work_item", `{"status":"Done","display_id":"TF-1","priority":"high"}`, "update_work_item TF-1: priority → high, status → Done"},
		{"create_project", `{"name":"Alpha","key":"AL"}`, "create_project: key → AL, name → Alpha"},
		{"log_time", `{"display_id":"TF-2","minutes":30}`, "log_time TF-2: minutes → 30"},
		{"add_labels", `{"display_id":"TF-1","labels":["bug"]}`, `add_labels TF-1: labels → ["bug"]`},
		{"whoami", `{}`, "whoami"},
		{"whoami", ``, "whoami"},
		{"weird", `not json`, "weird"},
	}
	for _, c := range cases {
		if got := Summarize(c.tool, []byte(c.input)); got != c.want {
			t.Errorf("Summarize(%s, %s) = %q, want %q", c.tool, c.input, got, c.want)
		}
	}
}

func TestSummarize_CutsLongValues(t *testing.T) {
	long := strings.Repeat("é", 80)
	got := Summarize("add_comment", []byte(`{"display_id":"TF-3","body":"`+long+`"}`))
	want := "add_comment TF-3: body → " + strings.Repeat("é", 60) + "…"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestSummarize_CapsTotal(t *testing.T) {
	input := `{"a":"` + strings.Repeat("x", 59) + `","b":"` + strings.Repeat("y", 59) + `","c":"` + strings.Repeat("z", 59) + `","d":"` + strings.Repeat("w", 59) + `"}`
	got := Summarize("update_queue", []byte(input))
	if n := utf8.RuneCountInString(got); n > 200 {
		t.Fatalf("summary has %d runes", n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("capped summary should end with …: %q", got)
	}
}
