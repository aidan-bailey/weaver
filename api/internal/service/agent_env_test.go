package service

import (
	"errors"
	"strings"
	"testing"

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
