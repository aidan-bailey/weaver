package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// assertKeyedRefusal checks err is the refusal named key, a validation error,
// or nil when key is empty.
func assertKeyedRefusal(t *testing.T, err error, key string) {
	t.Helper()
	if key == "" {
		if err != nil {
			t.Errorf("got %v, want no error", err)
		}
		return
	}
	got, _ := model.ErrorKey(err)
	if got != key || !errors.Is(err, model.ErrValidation) {
		t.Errorf("got %v (key %q), want a validation error keyed %q", err, got, key)
	}
}

func TestAgentProjectRole(t *testing.T) {
	roles := []string{
		model.ProjectRoleOwner, model.ProjectRoleAdmin, model.ProjectRoleMember,
		model.ProjectRoleViewer, model.ProjectRoleCustomer,
	}
	for _, role := range roles {
		t.Run(role, func(t *testing.T) {
			assertKeyedRefusal(t, agentProjectRole(&model.User{Kind: model.UserKindPerson}, role), "")

			want := "agent_role_member_only"
			if role == model.ProjectRoleMember {
				want = ""
			}
			assertKeyedRefusal(t, agentProjectRole(&model.User{Kind: model.UserKindAgent}, role), want)
		})
	}
}

func TestAgentNotAllowed(t *testing.T) {
	assertKeyedRefusal(t, agentNotAllowed(&model.User{Kind: model.UserKindPerson}), "")
	assertKeyedRefusal(t, agentNotAllowed(&model.User{Kind: model.UserKindAgent}), "agent_user_not_allowed")
}

func TestAgentCallerNotAllowed(t *testing.T) {
	assertKeyedRefusal(t, agentCallerNotAllowed(&model.AuthInfo{Kind: model.UserKindPerson}), "")
	assertKeyedRefusal(t, agentCallerNotAllowed(&model.AuthInfo{Kind: model.UserKindAgent}), "agent_user_not_allowed")
}

// An id that names no user keeps the caller's own answer. A read that fails
// refuses, since nothing then says the user is not an agent.
func TestRefuseByID(t *testing.T) {
	ctx := context.Background()
	unreadable := errors.New("connection reset")

	if err := refuseByID(ctx, newMockUserRepo(), uuid.New(), agentNotAllowed); err != nil {
		t.Errorf("unknown id: got %v, want no error", err)
	}
	err := refuseByID(ctx, failingUserRepo{mockUserRepo: newMockUserRepo(), err: unreadable}, uuid.New(), agentNotAllowed)
	if !errors.Is(err, unreadable) {
		t.Errorf("failed read: got %v, want it to wrap %v", err, unreadable)
	}
}
