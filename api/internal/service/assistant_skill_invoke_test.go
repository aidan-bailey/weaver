package service

import (
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestParseSkillInvocation(t *testing.T) {
	cases := []struct {
		in       string
		ok       bool
		token    string
		personal bool
		name     string
		request  string
	}{
		{"/new-item add CSV", true, "new-item", false, "new-item", "add CSV"},
		{"/me:notes  keep  spaces ", true, "me:notes", true, "notes", "keep  spaces "},
		{"/x\nline two", true, "x", false, "x", "line two"},
		{"/x\tdo it", true, "x", false, "x", "do it"},
		{"/x", true, "x", false, "x", ""},
		{"/New-Item hi", true, "New-Item", false, "New-Item", "hi"},
		{"/me:", true, "me:", true, "", ""},
		{"/foo:bar", true, "foo:bar", false, "foo:bar", ""},
		{"/etc/hosts is broken", false, "", false, "", ""},
		{"/ hello", false, "", false, "", ""},
		{"hello /new-item", false, "", false, "", ""},
		{"/new-item, please", false, "", false, "", ""},
	}
	for _, tc := range cases {
		inv, ok := parseSkillInvocation(tc.in)
		if ok != tc.ok {
			t.Errorf("%q: ok = %v, want %v", tc.in, ok, tc.ok)
			continue
		}
		if !ok {
			continue
		}
		want := skillInvocation{Token: tc.token, Personal: tc.personal, Name: tc.name, Request: tc.request}
		if inv != want {
			t.Errorf("%q: got %+v, want %+v", tc.in, inv, want)
		}
	}
}

func TestSkillBlock(t *testing.T) {
	got := skillBlock(&model.AssistantSkill{Name: "new-item", Scope: "global", Version: 3, Body: "B"})
	want := "<skill name=\"new-item\" scope=\"global\" version=\"3\">\nB\n</skill>"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestJoinTurn(t *testing.T) {
	if got := joinTurn("", "P", "R"); got != "P\n\nR" {
		t.Errorf("got %q", got)
	}
	if got := joinTurn("S", "", ""); got != "S" {
		t.Errorf("got %q", got)
	}
}
