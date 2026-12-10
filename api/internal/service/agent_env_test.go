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

func TestResolveAgentEnvPicks(t *testing.T) {
	options := []AgentEnvOption{
		{Name: "A", Scope: model.AgentEnvScopeRepository, Default: true},
		{Name: "B", Scope: model.AgentEnvScopeProject},
		{Name: "C", Scope: model.AgentEnvScopeNamespace, Default: true},
	}
	t.Run("not picked gives the defaults, sorted", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, []string{"ignored"}, false)
		if err != nil || strings.Join(got, ",") != "A,C" {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("picked nothing gives none, not nil", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, nil, true)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("got %#v, %v", got, err)
		}
	})
	t.Run("no defaults gives an empty list, not nil", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(nil, nil, false)
		if err != nil || got == nil || len(got) != 0 {
			t.Fatalf("got %#v, %v", got, err)
		}
	})
	t.Run("sorted and de-duplicated", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, []string{"C", "A", "C"}, true)
		if err != nil || strings.Join(got, ",") != "A,C" {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("a non-default name in reach is accepted", func(t *testing.T) {
		got, err := resolveAgentEnvPicks(options, []string{"B"}, true)
		if err != nil || strings.Join(got, ",") != "B" {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("a name out of reach", func(t *testing.T) {
		_, err := resolveAgentEnvPicks(options, []string{"NOPE"}, true)
		key, params := model.ErrorKey(err)
		if key != "agent_env_pick_unknown" || params["name"] != "NOPE" || !errors.Is(err, model.ErrValidation) {
			t.Fatalf("got %v (%s %v)", err, key, params)
		}
	})
	t.Run("a name that fails the pattern is refused before the reach check", func(t *testing.T) {
		_, err := resolveAgentEnvPicks(options, []string{"1A"}, true)
		if key, _ := model.ErrorKey(err); key != "agent_env_name_invalid" {
			t.Fatalf("got %v", err)
		}
		_, err = resolveAgentEnvPicks(options, []string{"NOPE", "1A"}, true)
		if key, _ := model.ErrorKey(err); key != "agent_env_name_invalid" {
			t.Fatalf("an invalid name later in the list is found first: %v", err)
		}
	})
	t.Run("the limit counts the list before duplicates are dropped", func(t *testing.T) {
		picks := make([]string, model.MaxAgentEnvNames+1)
		for i := range picks {
			picks[i] = "A"
		}
		_, err := resolveAgentEnvPicks(options, picks, true)
		key, params := model.ErrorKey(err)
		if key != "agent_env_picks_too_many" || params["max"] != "300" {
			t.Fatalf("got %v (%s %v)", err, key, params)
		}
		if _, err := resolveAgentEnvPicks(options, picks[:model.MaxAgentEnvNames], true); err != nil {
			t.Fatalf("300 picks pass: %v", err)
		}
	})
}
