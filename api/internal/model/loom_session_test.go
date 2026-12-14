package model

import "testing"

func TestUsableAhead(t *testing.T) {
	two, h1, h2 := 2, "h1", "h2"
	cases := []struct {
		name string
		b    LoomSessionWhereabouts
		want *int
	}{
		{"counted at the recorded head", LoomSessionWhereabouts{Ahead: &two, AheadHead: &h1, HeadCommit: &h1}, &two},
		{"the head moved after the count", LoomSessionWhereabouts{Ahead: &two, AheadHead: &h1, HeadCommit: &h2}, nil},
		{"counted at an unknown head", LoomSessionWhereabouts{Ahead: &two, HeadCommit: &h1}, nil},
		{"never counted", LoomSessionWhereabouts{AheadHead: &h1, HeadCommit: &h1}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.b.UsableAhead()
			switch {
			case got == nil && c.want == nil:
			case got == nil || c.want == nil:
				t.Errorf("UsableAhead() = %v, want %v", got, c.want)
			case *got != *c.want:
				t.Errorf("UsableAhead() = %d, want %d", *got, *c.want)
			}
		})
	}
}
