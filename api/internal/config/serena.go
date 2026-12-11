package config

import (
	"errors"
	"strings"
)

// Serena is the optional Serena service behind code intelligence: where it is
// and its bearer token.
type Serena struct {
	URL   string // the Serena service, no trailing slash
	Token string // bearer token the service expects
}

// LoadSerena reads SERENA_URL and SERENA_TOKEN through getenv. It returns
// nil, nil when both are unset (code intelligence is unavailable), and an
// error naming the missing variable when only one is set.
func LoadSerena(getenv func(string) string) (*Serena, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	url := strings.TrimRight(get("SERENA_URL"), "/")
	token := get("SERENA_TOKEN")
	if url == "" && token == "" {
		return nil, nil
	}
	if url == "" {
		return nil, errors.New("SERENA_TOKEN is set but SERENA_URL is not")
	}
	if token == "" {
		return nil, errors.New("SERENA_URL is set but SERENA_TOKEN is not")
	}
	return &Serena{URL: url, Token: token}, nil
}
