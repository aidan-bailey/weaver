package config

import (
	"strconv"
	"strings"
	"time"
)

// Mirror configures the worker's read-only repository mirrors.
type Mirror struct {
	Dir          string        // MIRROR_DIR: where mirrors live; empty disables mirroring
	SyncInterval time.Duration // MIRROR_SYNC_INTERVAL: age of the last attempt before a mirror is fetched again
	FetchTimeout time.Duration // MIRROR_FETCH_TIMEOUT: limit on one repository's sync
	PollInterval time.Duration // MIRROR_POLL_INTERVAL: how often the worker looks for due mirrors
	Concurrency  int           // MIRROR_CONCURRENCY: concurrent fetches per worker
}

// Enabled reports whether mirroring is configured.
func (m Mirror) Enabled() bool { return m.Dir != "" }

// LoadMirror reads the MIRROR_* variables. An invalid or non-positive value
// keeps its default.
func LoadMirror(getenv func(string) string) Mirror {
	m := Mirror{
		Dir:          strings.TrimSpace(getenv("MIRROR_DIR")),
		SyncInterval: 15 * time.Minute,
		FetchTimeout: 10 * time.Minute,
		PollInterval: time.Minute,
		Concurrency:  2,
	}
	duration := func(key string, dst *time.Duration) {
		if d, err := time.ParseDuration(getenv(key)); err == nil && d > 0 {
			*dst = d
		}
	}
	duration("MIRROR_SYNC_INTERVAL", &m.SyncInterval)
	duration("MIRROR_FETCH_TIMEOUT", &m.FetchTimeout)
	duration("MIRROR_POLL_INTERVAL", &m.PollInterval)
	if n, err := strconv.Atoi(getenv("MIRROR_CONCURRENCY")); err == nil && n > 0 {
		m.Concurrency = n
	}
	return m
}
