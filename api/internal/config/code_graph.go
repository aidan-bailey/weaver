package config

import (
	"strings"
	"time"
)

// CodeGraph configures the worker's code graph builds.
type CodeGraph struct {
	PollInterval time.Duration // CODE_GRAPH_POLL_INTERVAL: how often the worker looks for a graph that is due
	Timeout      time.Duration // CODE_GRAPH_TIMEOUT: limit on one build
	Bin          string        // GRAPHIFY_BIN: the extractor, a name on PATH or its path inside Root
	Root         string        // GRAPHIFY_ROOT: the extractor's own root directory; empty runs it in the worker's file system
}

// LoadCodeGraph reads the CODE_GRAPH_* and GRAPHIFY_* variables. An invalid or
// non-positive duration, and a value that is only spaces, keep their default.
func LoadCodeGraph(getenv func(string) string) CodeGraph {
	c := CodeGraph{
		PollInterval: time.Minute,
		Timeout:      5 * time.Minute,
		Bin:          "graphify",
		Root:         strings.TrimSpace(getenv("GRAPHIFY_ROOT")),
	}
	duration := func(key string, dst *time.Duration) {
		if d, err := time.ParseDuration(getenv(key)); err == nil && d > 0 {
			*dst = d
		}
	}
	duration("CODE_GRAPH_POLL_INTERVAL", &c.PollInterval)
	duration("CODE_GRAPH_TIMEOUT", &c.Timeout)
	if bin := strings.TrimSpace(getenv("GRAPHIFY_BIN")); bin != "" {
		c.Bin = bin
	}
	return c
}
