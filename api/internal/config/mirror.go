package config

import (
	"strconv"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

// Mirror configures the worker's read-only repository mirrors.
type Mirror struct {
	Dir          string        // MIRROR_DIR: where mirrors live; empty disables mirroring
	SyncInterval time.Duration // MIRROR_SYNC_INTERVAL: age of the last attempt before a mirror is fetched again
	FetchTimeout time.Duration // MIRROR_FETCH_TIMEOUT: limit on one repository's sync
	PollInterval time.Duration // MIRROR_POLL_INTERVAL: how often the worker looks for due mirrors
	Concurrency  int           // MIRROR_CONCURRENCY: concurrent fetches per worker

	ServeTimeout     time.Duration // MIRROR_SERVE_TIMEOUT: limit on one clone, fetch or push over HTTP
	ServeConcurrency int           // MIRROR_SERVE_CONCURRENCY: git processes serving clones, fetches and pushes at once per API process
	PushMaxBytes     int64         // MIRROR_PUSH_MAX_BYTES: largest push git accepts (receive.maxInputSize)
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

		ServeTimeout:     30 * time.Minute,
		ServeConcurrency: gitmirror.DefaultServeConcurrency,
		PushMaxBytes:     gitmirror.DefaultPushMaxBytes,
	}
	duration := func(key string, dst *time.Duration) {
		if d, err := time.ParseDuration(getenv(key)); err == nil && d > 0 {
			*dst = d
		}
	}
	duration("MIRROR_SYNC_INTERVAL", &m.SyncInterval)
	duration("MIRROR_FETCH_TIMEOUT", &m.FetchTimeout)
	duration("MIRROR_POLL_INTERVAL", &m.PollInterval)
	duration("MIRROR_SERVE_TIMEOUT", &m.ServeTimeout)
	if n, err := strconv.Atoi(getenv("MIRROR_CONCURRENCY")); err == nil && n > 0 {
		m.Concurrency = n
	}
	if n, err := strconv.Atoi(getenv("MIRROR_SERVE_CONCURRENCY")); err == nil && n > 0 {
		m.ServeConcurrency = n
	}
	if n, err := strconv.ParseInt(getenv("MIRROR_PUSH_MAX_BYTES"), 10, 64); err == nil && n > 0 {
		m.PushMaxBytes = n
	}
	return m
}
