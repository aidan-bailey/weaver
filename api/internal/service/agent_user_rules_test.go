package service

import (
	"errors"
	"testing"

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
