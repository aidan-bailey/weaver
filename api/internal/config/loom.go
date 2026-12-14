package config

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// DefaultLoomTransitionOutputTimeout is how long Weaver waits, while the
// session sits idle, for an agent's reply to a transition action's prompt when
// LOOM_TRANSITION_OUTPUT_TIMEOUT is unset.
const DefaultLoomTransitionOutputTimeout = 30 * time.Minute

// DefaultLoomTransitionActionTimeout is how long one transition action may
// take to dispatch when LOOM_TRANSITION_ACTION_TIMEOUT is unset. It sits above
// loom's own 60 s session-start timeout, so loom's fires first.
const DefaultLoomTransitionActionTimeout = 70 * time.Second

// DefaultLoomMergeInterval is how often the worker looks for the merge commits
// of agent sessions' branches when LOOM_MERGE_INTERVAL is unset.
const DefaultLoomMergeInterval = 5 * time.Minute

// DefaultLoomAgentMCPCommand is the Weaver MCP server command a loom session
// runs when LOOM_AGENT_MCP_COMMAND is unset.
const DefaultLoomAgentMCPCommand = "weaver-mcp"

// Loom is the optional loom integration: where loom's integration listener
// is, its token, and what an agent session gets to reach Weaver.
type Loom struct {
	URL             string // loom's integration listener, no trailing slash
	Token           string // loom's integration token
	AgentUser       string // email of the bot user agent sessions act as
	AgentWeaverURL  string // Weaver's URL as the agent on the loom host reaches it
	AgentMCPCommand string // the MCP server command on the loom host
	WebURL          string // loom's web app origin, for "Open in loom"; may be empty

	// TransitionOutputTimeout is how long a transition action's reply is
	// waited for, counting only the time loom shows the session idle, before
	// the run is given up.
	TransitionOutputTimeout time.Duration

	// TransitionActionTimeout is how long one transition action may take to
	// dispatch after a status change, before the engine gives up on it.
	TransitionActionTimeout time.Duration

	// MergeInterval is how often the worker looks for the merge commits of
	// sessions' branches on the repository mirrors.
	MergeInterval time.Duration
}

// LoadLoom reads the LOOM_* variables through getenv and LOOM_TOKEN_FILE
// through readFile. It returns nil, nil when none is set, and an error for a
// partial set, for both token variables, or for an unreadable or empty token
// file.
func LoadLoom(getenv func(string) string, readFile func(string) ([]byte, error)) (*Loom, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	url := strings.TrimRight(get("LOOM_URL"), "/")
	token := get("LOOM_TOKEN")
	tokenFile := get("LOOM_TOKEN_FILE")
	agentUser := get("LOOM_AGENT_USER")
	agentURL := strings.TrimRight(get("LOOM_AGENT_WEAVER_URL"), "/")
	mcpCommand := get("LOOM_AGENT_MCP_COMMAND")
	webURL := strings.TrimRight(get("LOOM_WEB_URL"), "/")
	outputTimeout := get("LOOM_TRANSITION_OUTPUT_TIMEOUT")
	actionTimeout := get("LOOM_TRANSITION_ACTION_TIMEOUT")
	mergeInterval := get("LOOM_MERGE_INTERVAL")

	if url == "" {
		if token != "" || tokenFile != "" || agentUser != "" || agentURL != "" || mcpCommand != "" || webURL != "" || outputTimeout != "" || actionTimeout != "" || mergeInterval != "" {
			return nil, errors.New("LOOM_* variables are set but LOOM_URL is not")
		}
		return nil, nil
	}
	if token != "" && tokenFile != "" {
		return nil, errors.New("set only one of LOOM_TOKEN and LOOM_TOKEN_FILE")
	}
	if token == "" && tokenFile == "" {
		return nil, errors.New("LOOM_URL is set: LOOM_TOKEN or LOOM_TOKEN_FILE must be set too")
	}
	if agentUser == "" {
		return nil, errors.New("LOOM_URL is set: LOOM_AGENT_USER must be set too")
	}
	if agentURL == "" {
		return nil, errors.New("LOOM_URL is set: LOOM_AGENT_WEAVER_URL must be set too")
	}
	transitionOutputTimeout := DefaultLoomTransitionOutputTimeout
	if outputTimeout != "" {
		d, err := time.ParseDuration(outputTimeout)
		if err != nil || d <= 0 {
			return nil, errors.New("LOOM_TRANSITION_OUTPUT_TIMEOUT must be a positive duration")
		}
		transitionOutputTimeout = d
	}
	transitionActionTimeout := DefaultLoomTransitionActionTimeout
	if actionTimeout != "" {
		d, err := time.ParseDuration(actionTimeout)
		if err != nil || d <= 0 {
			return nil, errors.New("LOOM_TRANSITION_ACTION_TIMEOUT must be a positive duration")
		}
		transitionActionTimeout = d
	}
	loomMergeInterval := DefaultLoomMergeInterval
	if mergeInterval != "" {
		d, err := time.ParseDuration(mergeInterval)
		if err != nil || d <= 0 {
			return nil, errors.New("LOOM_MERGE_INTERVAL must be a positive duration")
		}
		loomMergeInterval = d
	}
	if tokenFile != "" {
		b, err := readFile(tokenFile)
		if err != nil {
			return nil, fmt.Errorf("reading LOOM_TOKEN_FILE: %w", err)
		}
		token = strings.TrimSpace(string(b))
		if token == "" {
			return nil, errors.New("LOOM_TOKEN_FILE is empty")
		}
	}
	if mcpCommand == "" {
		mcpCommand = DefaultLoomAgentMCPCommand
	}
	return &Loom{
		URL:             url,
		Token:           token,
		AgentUser:       agentUser,
		AgentWeaverURL:  agentURL,
		AgentMCPCommand: mcpCommand,
		WebURL:          webURL,

		TransitionOutputTimeout: transitionOutputTimeout,
		TransitionActionTimeout: transitionActionTimeout,
		MergeInterval:           loomMergeInterval,
	}, nil
}
