package runner

import (
	"errors"
	"strings"

	"github.com/aidan-bailey/weaver/internal/assistant"
)

// APIKeyVar is the runner's own environment variable holding the Anthropic
// API key. No child process sees it under this name: a claude process started
// in key mode gets it as ANTHROPIC_API_KEY.
const APIKeyVar = "ASSISTANT_ANTHROPIC_API_KEY"

// Context7KeyVar is the runner's own environment variable holding the optional
// Context7 key. No child process sees it: the key reaches Claude Code only as
// the Context7 server's bearer token in the conversation's mcp.json.
const Context7KeyVar = "ASSISTANT_CONTEXT7_API_KEY"

// anthropicAPIKeyVar is what Claude Code reads; in -p mode it beats a login.
const anthropicAPIKeyVar = "ANTHROPIC_API_KEY"

// ErrAPIKeyMissing refuses a process asked to start in key mode when the
// runner has no key.
var ErrAPIKeyMissing = errors.New("the assistant is set to use an API key but ASSISTANT_ANTHROPIC_API_KEY is not set")

// SubscriptionEnv returns base without any ANTHROPIC_API_KEY,
// ASSISTANT_ANTHROPIC_API_KEY or ASSISTANT_CONTEXT7_API_KEY entry, in order, so
// a claude process (or the sign-in probe) falls back to the subscription login
// and never holds the runner's own keys.
func SubscriptionEnv(base []string) []string {
	out := make([]string, 0, len(base))
	for _, kv := range base {
		if strings.HasPrefix(kv, anthropicAPIKeyVar+"=") || strings.HasPrefix(kv, APIKeyVar+"=") || strings.HasPrefix(kv, Context7KeyVar+"=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// ProcessEnv is a claude process's environment for auth (an assistant.Auth*
// value, "" meaning the subscription): SubscriptionEnv(base), plus
// ANTHROPIC_API_KEY=key in key mode. Key mode with no key is ErrAPIKeyMissing.
func ProcessEnv(base []string, auth, key string) ([]string, error) {
	if auth == assistant.AuthAPIKey && key == "" {
		return nil, ErrAPIKeyMissing
	}
	env := SubscriptionEnv(base)
	if auth == assistant.AuthAPIKey {
		env = append(env, anthropicAPIKeyVar+"="+key)
	}
	return env, nil
}
