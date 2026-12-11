package runner

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestProcessEnv(t *testing.T) {
	base := []string{"PATH=/bin", "ANTHROPIC_API_KEY=sk-inherited", "ASSISTANT_ANTHROPIC_API_KEY=sk-config", "HOME=/h"}
	cases := map[string]struct {
		auth, key string
		want      []string
	}{
		"empty auth is the subscription": {"", "sk-config", []string{"PATH=/bin", "HOME=/h"}},
		"subscription":                   {"subscription", "sk-config", []string{"PATH=/bin", "HOME=/h"}},
		"api key":                        {"api_key", "sk-config", []string{"PATH=/bin", "HOME=/h", "ANTHROPIC_API_KEY=sk-config"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := ProcessEnv(slices.Clone(base), tc.auth, tc.key)
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("got %q %v, want %q", got, err, tc.want)
			}
		})
	}
	t.Run("api key mode without a key", func(t *testing.T) {
		got, err := ProcessEnv(slices.Clone(base), "api_key", "")
		if !errors.Is(err, ErrAPIKeyMissing) || got != nil {
			t.Fatalf("got %q %v, want ErrAPIKeyMissing", got, err)
		}
		if strings.Contains(err.Error(), "sk-") {
			t.Fatalf("the error names a key: %v", err)
		}
	})
}

func TestSubscriptionEnv(t *testing.T) {
	base := []string{"ANTHROPIC_API_KEY_X=1", "ANTHROPIC_API_KEY=sk-a", "XASSISTANT_ANTHROPIC_API_KEY=2", "ASSISTANT_ANTHROPIC_API_KEY=sk-b", "ANTHROPIC_API_KEY=",
		"ASSISTANT_CONTEXT7_API_KEY=ctx7sk-x", "XASSISTANT_CONTEXT7_API_KEY=3"}
	want := []string{"ANTHROPIC_API_KEY_X=1", "XASSISTANT_ANTHROPIC_API_KEY=2", "XASSISTANT_CONTEXT7_API_KEY=3"}
	if got := SubscriptionEnv(base); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
