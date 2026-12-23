package model

import (
	"testing"

	"github.com/google/uuid"
)

func TestReservedEmail(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"a@agents.weaver.local", true},
		{"A@Agents.Weaver.Local", true},
		{"google_1@oauth.weaver.local", true},
		{"a@example.com", false},
		{"a@weaver.local", false},
		{"agents.weaver.local@example.com", false},
		{"agents.weaver.local", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := ReservedEmail(tt.addr); got != tt.want {
			t.Errorf("ReservedEmail(%q) = %v, want %v", tt.addr, got, tt.want)
		}
	}
}

func TestAgentUserEmail(t *testing.T) {
	id := uuid.MustParse("4b052c12-8b56-4851-9b65-8617a9883aea")
	want := "agent-4b052c12-8b56-4851-9b65-8617a9883aea@agents.weaver.local"
	if got := AgentUserEmail(id); got != want {
		t.Errorf("AgentUserEmail = %q, want %q", got, want)
	}
}

func TestUser_IsAgent(t *testing.T) {
	if (&User{}).IsAgent() || (&User{Kind: UserKindPerson}).IsAgent() {
		t.Error("a person is not an agent")
	}
	if !(&User{Kind: UserKindAgent}).IsAgent() {
		t.Error("a user of kind agent is an agent")
	}
}

func TestAuthInfo_IsAgent(t *testing.T) {
	var none *AuthInfo
	if none.IsAgent() {
		t.Error("a nil AuthInfo is not an agent")
	}
	for _, kind := range []string{"", "person"} {
		if (&AuthInfo{Kind: kind}).IsAgent() {
			t.Errorf("Kind %q is not an agent", kind)
		}
	}
	if !(&AuthInfo{Kind: "agent"}).IsAgent() {
		t.Error(`Kind "agent" is an agent`)
	}
}
