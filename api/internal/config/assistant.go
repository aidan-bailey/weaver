package config

import (
	"errors"
	"fmt"
	"strings"
)

// Assistant is the optional AI assistant: where its runner is and the token
// the API sends it.
type Assistant struct {
	URL   string // the runner's HTTP API, no trailing slash
	Token string
}

// LoadAssistant reads ASSISTANT_URL, ASSISTANT_TOKEN and ASSISTANT_TOKEN_FILE.
// It returns nil, nil when none is set, and an error for a partial set, for
// both token variables, or for an unreadable or empty token file.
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
	return &Assistant{URL: url, Token: token}, nil
}
