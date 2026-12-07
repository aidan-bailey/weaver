package config

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Graphiti is the optional Graphiti service behind the memory graph: where it
// is, its bearer token, and how often the worker ingests and curates.
type Graphiti struct {
	URL              string        // the Graphiti service, no trailing slash
	Token            string        // bearer token the service expects
	IngestInterval   time.Duration // GRAPHITI_INGEST_INTERVAL, default 10s
	CurateInterval   time.Duration // GRAPHITI_CURATE_INTERVAL, default 60s
	CurationDebounce time.Duration // GRAPHITI_CURATION_DEBOUNCE, default 2m
}

// LoadGraphiti reads the GRAPHITI_* variables through getenv. It returns
// nil, nil when GRAPHITI_URL and GRAPHITI_TOKEN are both unset (the feature is
// off), and an error for a partial set or for a duration that does not parse
// as a positive time.Duration.
func LoadGraphiti(getenv func(string) string) (*Graphiti, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }
	url := strings.TrimRight(get("GRAPHITI_URL"), "/")
	token := get("GRAPHITI_TOKEN")
	if url == "" && token == "" {
		return nil, nil
	}
	if url == "" {
		return nil, errors.New("GRAPHITI_TOKEN is set but GRAPHITI_URL is not")
	}
	if token == "" {
		return nil, errors.New("GRAPHITI_URL is set but GRAPHITI_TOKEN is not")
	}
	g := &Graphiti{URL: url, Token: token}
	for _, d := range []struct {
		name string
		def  time.Duration
		dst  *time.Duration
	}{
		{"GRAPHITI_INGEST_INTERVAL", 10 * time.Second, &g.IngestInterval},
		{"GRAPHITI_CURATE_INTERVAL", 60 * time.Second, &g.CurateInterval},
		{"GRAPHITI_CURATION_DEBOUNCE", 2 * time.Minute, &g.CurationDebounce},
	} {
		*d.dst = d.def
		v := get(d.name)
		if v == "" {
			continue
		}
		parsed, err := time.ParseDuration(v)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", d.name, err)
		}
		if parsed <= 0 {
			return nil, fmt.Errorf("%s must be positive, got %q", d.name, v)
		}
		*d.dst = parsed
	}
	return g, nil
}
