package runner

import (
	"fmt"
	"slices"
	"testing"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// lineStep is one thing that happens to a lineList, and what it must answer:
// a lifecycle state for id, or with no id a result that lists lines.
type lineStep struct {
	id, state string
	announce  string
	listed    []string
	takenIn   []string
}

func TestLineList(t *testing.T) {
	started := func(id string) lineStep {
		return lineStep{id: id, state: "started", announce: assistant.LineStarted}
	}
	quiet := func(id, state string) lineStep { return lineStep{id: id, state: state} }
	cases := []struct {
		name  string
		add   []string
		steps []lineStep
		busy  bool
		want  []assistant.LiveLine
	}{
		{
			name: "a joined line ends with the turn it joined",
			add:  []string{"a", "b"},
			steps: []lineStep{
				quiet("a", "queued"), started("a"), quiet("b", "queued"), started("b"), quiet("b", "completed"),
				{listed: []string{"a", "b"}}, quiet("a", "completed"),
			},
			want: []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}, {ID: "b", State: assistant.LineEnded}},
		},
		{
			name:  "a waiting line outlives the turn before it",
			add:   []string{"a", "b"},
			steps: []lineStep{started("a"), quiet("b", "queued"), {listed: []string{"a"}}, quiet("a", "completed")},
			busy:  true,
			want:  []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}, {ID: "b", State: assistant.LineQueued}},
		},
		{
			name: "a dropped line is cancelled, not ended",
			add:  []string{"a", "b"},
			steps: []lineStep{
				started("a"), quiet("b", "queued"), {id: "b", state: "cancelled", announce: assistant.LineCancelled}, {listed: []string{"a"}},
			},
			want: []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}, {ID: "b", State: assistant.LineCancelled}},
		},
		{
			name:  "completed with no started was read by an earlier process",
			add:   []string{"a"},
			steps: []lineStep{{id: "a", state: "completed", announce: assistant.LineStarted}},
			want:  []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}},
		},
		{
			name:  "a listed line that never reported started was taken in",
			add:   []string{"a", "b"},
			steps: []lineStep{started("a"), {listed: []string{"a", "b"}, takenIn: []string{"b"}}},
			want:  []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}, {ID: "b", State: assistant.LineEnded}},
		},
		{
			name:  "a result releases a started line it does not list",
			add:   []string{"a"},
			steps: []lineStep{started("a"), {}},
			want:  []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}},
		},
		{
			name:  "with no lifecycle and no list, a result releases the oldest line",
			add:   []string{"a", "b"},
			steps: []lineStep{{takenIn: []string{"a"}}},
			busy:  true,
			want:  []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}, {ID: "b", State: assistant.LineQueued}},
		},
		{
			name:  "an ended line's late states announce nothing",
			add:   []string{"a"},
			steps: []lineStep{started("a"), {listed: []string{"a"}}, quiet("a", "cancelled"), quiet("a", "started")},
			want:  []assistant.LiveLine{{ID: "a", State: assistant.LineEnded}},
		},
		{
			name:  "unknown ids and states change nothing",
			add:   []string{"a"},
			steps: []lineStep{quiet("x", "started"), quiet("a", "paused"), {listed: []string{"x"}}},
			busy:  true,
			want:  []assistant.LiveLine{{ID: "a", State: assistant.LineQueued}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var l lineList
			for _, id := range tc.add {
				l.add(id, 0)
			}
			for i, s := range tc.steps {
				if s.id != "" {
					if got := l.apply(s.id, s.state); got != s.announce {
						t.Fatalf("step %d: %s %s announces %q, want %q", i, s.id, s.state, got, s.announce)
					}
				} else if got := l.endTurn(s.listed); !slices.Equal(got, s.takenIn) {
					t.Fatalf("step %d: a result listing %v took in %v, want %v", i, s.listed, got, s.takenIn)
				}
			}
			if l.busy() != tc.busy || !slices.Equal(l.live(), tc.want) {
				t.Fatalf("busy %t (want %t), lines %v, want %v", l.busy(), tc.busy, l.live(), tc.want)
			}
		})
	}
}

// The list keeps the last 50 lines that are over, and every line that is not.
func TestLineList_KeepsFiftyEnded(t *testing.T) {
	var l lineList
	l.add("open", 0)
	for i := range 51 {
		id := fmt.Sprint(i)
		l.add(id, 0)
		l.apply(id, "started")
		l.apply(id, "completed")
		if i == 49 && !l.known("0") {
			t.Fatal("the 50th ended line already pushed out the first")
		}
	}
	if l.known("0") || !l.known("1") || !l.known("50") || !l.known("open") {
		t.Fatalf("lines %v", l.lines)
	}
	if len(l.lines) != 51 || !l.busy() {
		t.Fatalf("%d lines, busy %t", len(l.lines), l.busy())
	}
}

func TestLineList_Remove(t *testing.T) {
	var l lineList
	l.add("a", 0)
	l.add("b", 0)
	l.remove("a")
	l.remove("x")
	if l.known("a") || !l.known("b") {
		t.Fatalf("lines %v", l.lines)
	}
}
