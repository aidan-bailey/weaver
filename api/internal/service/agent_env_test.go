package service

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestCheckAgentEnvValue(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantKey string // "" = accepted
	}{
		{"empty", "", ""},
		{"at the limit", strings.Repeat("a", 8192), ""},
		{"over the limit", strings.Repeat("a", 8193), "agent_env_value_too_long"},
		{"newline", "a\nb", "agent_env_value_invalid"},
		{"NUL", "a\x00b", "agent_env_value_invalid"},
		{"tab", "a\tb", "agent_env_value_invalid"},
		{"carriage return", "a\rb", "agent_env_value_invalid"},
		{"multibyte", "日本", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkAgentEnvValue(tc.value)
			if tc.wantKey == "" {
				if err != nil {
					t.Fatalf("got %v, want nil", err)
				}
				return
			}
			key, params := model.ErrorKey(err)
			if key != tc.wantKey || !errors.Is(err, model.ErrValidation) {
				t.Fatalf("got key %q (%v), want %q as a validation error", key, err, tc.wantKey)
			}
			if tc.wantKey == "agent_env_value_too_long" && params["max"] != "8192" {
				t.Errorf("max = %q, want 8192", params["max"])
			}
		})
	}
}

func TestEffectiveAgentEnv_Precedence(t *testing.T) {
	ns, pr, rp := uuid.New(), uuid.New(), uuid.New()
	v := func(scope, name, enc string) model.AgentEnvVar {
		return model.AgentEnvVar{Scope: scope, Name: name, ValueEnc: enc, NamespaceID: &ns, ProjectID: &pr, RepositoryID: &rp}
	}
	in := []model.AgentEnvVar{
		v(model.AgentEnvScopeRepository, "K", "k-repo"),
		v(model.AgentEnvScopeNamespace, "K", "k-ns"),
		v(model.AgentEnvScopeProject, "K", "k-proj"),
		v(model.AgentEnvScopeProject, "P", "p-proj"),
		v(model.AgentEnvScopeNamespace, "P", "p-ns"),
		v(model.AgentEnvScopeNamespace, "api_key", "lower"),
		v(model.AgentEnvScopeRepository, "API_KEY", "upper"),
	}
	var got []string
	for _, e := range effectiveAgentEnv(in) {
		got = append(got, e.Name+"="+e.ValueEnc)
	}
	want := "[API_KEY=upper K=k-repo P=p-proj api_key=lower]"
	if fmt.Sprint(got) != want {
		t.Errorf("got %v, want %s", got, want)
	}
}
