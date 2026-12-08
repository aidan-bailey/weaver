package service

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func textItem(s string) loomItem { return loomItem{Kind: "text", Text: &s} }

func TestMergeOlderPage(t *testing.T) {
	ids := func(ts []loomTurn) []int64 {
		out := make([]int64, len(ts))
		for i, x := range ts {
			out[i] = x.ID
		}
		return out
	}
	t.Run("a partial first turn folds into the older page's last turn", func(t *testing.T) {
		older := []loomTurn{{ID: 1, Items: []loomItem{textItem("a")}}}
		newer := []loomTurn{{ID: 1, Partial: true, Items: []loomItem{textItem("b")}}, {ID: 2}}
		got := mergeOlderPage(older, newer)
		if len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 {
			t.Fatalf("turns = %v, want ids [1 2]", ids(got))
		}
		if len(got[0].Items) != 2 || *got[0].Items[0].Text != "a" || *got[0].Items[1].Text != "b" {
			t.Errorf("items = %+v, want [a b]", got[0].Items)
		}
		if got[0].Partial {
			t.Error("the merged turn is still partial")
		}
		if len(older[0].Items) != 1 {
			t.Error("the older page's items were modified in place")
		}
	})
	t.Run("without a partial the pages are concatenated", func(t *testing.T) {
		got := mergeOlderPage([]loomTurn{{ID: 1}}, []loomTurn{{ID: 2}, {ID: 3}})
		if g := ids(got); len(g) != 3 || g[0] != 1 || g[1] != 2 || g[2] != 3 {
			t.Errorf("ids = %v, want [1 2 3]", g)
		}
	})
	t.Run("an empty older page returns the newer", func(t *testing.T) {
		got := mergeOlderPage(nil, []loomTurn{{ID: 2, Partial: true}, {ID: 3}})
		if g := ids(got); len(g) != 2 || g[0] != 2 || g[1] != 3 {
			t.Errorf("ids = %v, want [2 3]", g)
		}
	})
}

func TestReplyTurnIndex(t *testing.T) {
	sentAt := time.Date(2026, 12, 6, 12, 0, 0, 700_000_000, time.UTC)
	you := func(at string) loomTurn { return loomTurn{From: "you", At: at} }
	cases := []struct {
		name  string
		turns []loomTurn
		want  int
	}{
		{"the first you-turn at the send's second", []loomTurn{you("2026-12-06T11:59:59Z"), you("2026-12-06T12:00:00Z"), you("2026-12-06T12:05:00Z")}, 1},
		{"skips task, peer and plugin turns", []loomTurn{
			{From: "task", At: "2026-12-06T12:00:01Z"}, {From: "peer", At: "2026-12-06T12:00:01Z"},
			{From: "plugin", At: "2026-12-06T12:00:01Z"}, you("2026-12-06T12:00:02Z")}, 3},
		{"skips a partial turn", []loomTurn{{From: "you", At: "2026-12-06T12:00:01Z", Partial: true}, you("2026-12-06T12:00:02Z")}, 1},
		{"every you-turn earlier", []loomTurn{you("2026-12-06T11:00:00Z"), you("2026-12-06T11:59:59Z")}, -1},
		{"fractional seconds", []loomTurn{you("2026-12-06T12:00:00.123Z")}, 0},
		{"another zone", []loomTurn{you("2026-12-06T14:00:01+02:00")}, 0},
		{"another zone, earlier", []loomTurn{you("2026-12-06T13:59:59+02:00")}, -1},
		{"unparseable at", []loomTurn{you("later"), you("")}, -1},
		{"no turns", nil, -1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := replyTurnIndex(c.turns, sentAt); got != c.want {
				t.Errorf("replyTurnIndex = %d, want %d", got, c.want)
			}
		})
	}
}

func TestReachesBefore(t *testing.T) {
	sentAt := time.Date(2026, 12, 6, 12, 0, 0, 700_000_000, time.UTC)
	cases := []struct {
		name  string
		turns []loomTurn
		want  bool
	}{
		{"first turn before the send", []loomTurn{{At: "2026-12-06T11:59:59Z"}}, true},
		{"first turn before, in another zone", []loomTurn{{At: "2026-12-06T13:59:59+02:00"}}, true},
		{"empty", nil, false},
		{"partial first turn", []loomTurn{{At: "2026-12-06T11:00:00Z", Partial: true}}, false},
		{"first turn in the send's second", []loomTurn{{At: "2026-12-06T12:00:00Z"}}, false},
		{"first turn after the send", []loomTurn{{At: "2026-12-06T12:00:05Z"}}, false},
		{"unparseable first turn", []loomTurn{{At: "later"}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := reachesBefore(c.turns, sentAt); got != c.want {
				t.Errorf("reachesBefore = %v, want %v", got, c.want)
			}
		})
	}
}

func TestReplyOutput(t *testing.T) {
	steps := loomItem{Kind: "steps"}
	trunc := func(s string) loomItem { it := textItem(s); it.Truncated = true; return it }
	cases := []struct {
		name string
		turn loomTurn
		want replyText
	}{
		{"the text after the last steps item", loomTurn{Items: []loomItem{textItem("plan"), steps, textItem("## Done\n- a"), textItem("- b")}},
			replyText{Text: "## Done\n- a\n\n- b"}},
		{"thinking is ignored", loomTurn{Items: []loomItem{steps, {Kind: "thinking"}, textItem("x"), {Kind: "thinking"}}},
			replyText{Text: "x"}},
		{"no steps item: every text item", loomTurn{Items: []loomItem{textItem("a"), {Kind: "thinking"}, textItem("b")}},
			replyText{Text: "a\n\nb"}},
		{"a truncated text item after the last steps", loomTurn{Items: []loomItem{steps, trunc("cut")}},
			replyText{Text: "cut", Truncated: true}},
		{"a truncated text item before the last steps is not counted", loomTurn{Items: []loomItem{trunc("old"), steps, textItem("new")}},
			replyText{Text: "new"}},
		{"a final error note", loomTurn{Items: []loomItem{steps, textItem("partial"), {Kind: "note", Error: true, Text: ptr("overloaded")}}},
			replyText{Text: "partial", ErrorNote: "overloaded"}},
		{"a final note that is not an error", loomTurn{Items: []loomItem{textItem("hi"), {Kind: "note", Text: ptr("compacted")}}},
			replyText{Text: "hi"}},
		{"an error note that is not last", loomTurn{Items: []loomItem{{Kind: "note", Error: true, Text: ptr("old")}, textItem("hi")}},
			replyText{Text: "hi"}},
		{"a text item without text: an older loom", loomTurn{Items: []loomItem{steps, {Kind: "text"}}},
			replyText{MissingText: true}},
		{"whitespace padding is trimmed", loomTurn{Items: []loomItem{textItem("\n  hi"), textItem("there \n\n")}},
			replyText{Text: "hi\n\nthere"}},
		{"a whitespace-only text item leaves no output", loomTurn{Items: []loomItem{steps, textItem("  \n"), textItem("\n")}},
			replyText{}},
		{"only steps", loomTurn{Items: []loomItem{steps}}, replyText{}},
		{"no items", loomTurn{}, replyText{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := replyOutput(c.turn); got != c.want {
				t.Errorf("replyOutput = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestOutputCommentBody(t *testing.T) {
	const header = "**Agent output: In Progress → In Review**\n\n"
	const note = "_(Cut to fit. The full reply is in the item's agent chat.)_"
	t.Run("a short reply", func(t *testing.T) {
		if got := outputCommentBody("In Progress", "In Review", "Hi", false); got != header+"Hi" {
			t.Errorf("body = %q", got)
		}
	})
	t.Run("a truncated reply gets the note", func(t *testing.T) {
		if got := outputCommentBody("In Progress", "In Review", "Hi", true); got != header+"Hi\n\n"+note {
			t.Errorf("body = %q", got)
		}
	})
	t.Run("a long multi-byte reply is cut at a rune boundary", func(t *testing.T) {
		got := outputCommentBody("In Progress", "In Review", strings.Repeat("é", 40<<10), false)
		if len(got) > agentOutputMaxBytes {
			t.Errorf("len = %d, want <= %d", len(got), agentOutputMaxBytes)
		}
		if !utf8.ValidString(got) {
			t.Error("the body is not valid UTF-8")
		}
		if !strings.HasSuffix(got, "\n\n"+note) || strings.Count(got, note) != 1 {
			t.Error("the body does not end in the cut note, once")
		}
	})
	t.Run("a reply cut inside a fenced block closes the fence", func(t *testing.T) {
		out := "```go\n" + strings.Repeat("x := 1\n", 10<<10)
		got := outputCommentBody("In Progress", "In Review", out, false)
		if len(got) > agentOutputMaxBytes {
			t.Errorf("len = %d, want <= %d", len(got), agentOutputMaxBytes)
		}
		before := strings.TrimSuffix(got, "\n\n"+note)
		if before == got {
			t.Fatal("the body does not end in the cut note")
		}
		fences := 0
		for _, line := range strings.Split(before, "\n") {
			if strings.HasPrefix(strings.TrimLeft(line, " "), "```") {
				fences++
			}
		}
		if fences%2 != 0 {
			t.Errorf("%d fence lines before the note, want an even number", fences)
		}
	})
	t.Run("a reply that fits exactly is left whole", func(t *testing.T) {
		out := strings.Repeat("a", agentOutputMaxBytes-len(header))
		if got := outputCommentBody("In Progress", "In Review", out, false); got != header+out {
			t.Errorf("a reply that fits was changed (len %d)", len(got))
		}
	})
}

func TestFailureNoteBody(t *testing.T) {
	got := failureNoteBody("In Progress", "In Review", 1, "prompt_session", "no reply after the session sat idle for 30 minutes")
	want := "**Agent output: In Progress → In Review**\n\nNo reply was collected for action 2 (prompt_session): no reply after the session sat idle for 30 minutes."
	if got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestDurationWords(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{30 * time.Minute, "30 minutes"},
		{time.Minute, "1 minute"},
		{90 * time.Second, "1m30s"},
		{45 * time.Second, "45s"},
	}
	for _, c := range cases {
		if got := durationWords(c.d); got != c.want {
			t.Errorf("durationWords(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}
