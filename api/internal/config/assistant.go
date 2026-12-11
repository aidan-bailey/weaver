package config

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAssistantRunConcurrency = 2
	defaultAssistantRunTimeout     = 30 * time.Minute
)

// Assistant is the optional AI assistant: where its runner is and the token
// the API sends it, and how its unattended runs (a transition's
// run_assistant_skill action) are paced.
type Assistant struct {
	URL            string // the runner's HTTP API, no trailing slash
	Token          string
	RunConcurrency int           // how many runs go at once
	RunTimeout     time.Duration // how long one run may take
}

// LoadAssistant reads ASSISTANT_URL, ASSISTANT_TOKEN and ASSISTANT_TOKEN_FILE,
// and, when ASSISTANT_URL is set, ASSISTANT_RUN_CONCURRENCY (an integer of at
// least 1, default 2) and ASSISTANT_RUN_TIMEOUT (a Go duration above 0, default
// 30m). It returns nil, nil when none of the first three is set, and an error
// for a partial set, for both token variables, for an unreadable or empty
// token file, or for an invalid run setting.
func LoadAssistant(getenv func(string) string, readFile func(string) ([]byte, error)) (*Assistant, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	url := strings.TrimRight(get("ASSISTANT_URL"), "/")
	token := get("ASSISTANT_TOKEN")
	tokenFile := get("ASSISTANT_TOKEN_FILE")

	if url == "" {
		if token != "" || tokenFile != "" {
			return nil, errors.New("ASSISTANT_TOKEN is set but ASSISTANT_URL is not")
		}
		return nil, nil
	}
	if token != "" && tokenFile != "" {
		return nil, errors.New("set only one of ASSISTANT_TOKEN and ASSISTANT_TOKEN_FILE")
	}
	if token == "" && tokenFile == "" {
		return nil, errors.New("ASSISTANT_URL is set: ASSISTANT_TOKEN or ASSISTANT_TOKEN_FILE must be set too")
	}
	if tokenFile != "" {
		b, err := readFile(tokenFile)
		if err != nil {
			return nil, fmt.Errorf("reading ASSISTANT_TOKEN_FILE: %w", err)
		}
		token = strings.TrimSpace(string(b))
		if token == "" {
			return nil, errors.New("ASSISTANT_TOKEN_FILE is empty")
		}
	}
	a := &Assistant{URL: url, Token: token,
		RunConcurrency: defaultAssistantRunConcurrency, RunTimeout: defaultAssistantRunTimeout}
	if v := get("ASSISTANT_RUN_CONCURRENCY"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("ASSISTANT_RUN_CONCURRENCY must be an integer of at least 1, got %q", v)
		}
		a.RunConcurrency = n
	}
	if v := get("ASSISTANT_RUN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("ASSISTANT_RUN_TIMEOUT must be a Go duration above 0 such as 30m, got %q", v)
		}
		a.RunTimeout = d
	}
	return a, nil
}
