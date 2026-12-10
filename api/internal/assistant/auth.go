package assistant

// Which credential a claude process uses: the Claude subscription Claude Code
// is signed in to in the assistant container, or the Anthropic API key set on
// that container (ASSISTANT_ANTHROPIC_API_KEY). An empty value means the
// subscription.
const (
	AuthSubscription = "subscription"
	AuthAPIKey       = "api_key"
)

// ValidAuth reports whether s is AuthSubscription or AuthAPIKey.
func ValidAuth(s string) bool {
	return s == AuthSubscription || s == AuthAPIKey
}
