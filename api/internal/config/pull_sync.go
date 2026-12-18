package config

import (
	"strconv"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

// PullSync configures the worker's task that reads pull requests from GitHub.
type PullSync struct {
	Interval     time.Duration // PULL_SYNC_INTERVAL: age of the last attempt before a repository is read again; 0 turns the sync off
	PollInterval time.Duration // PULL_SYNC_POLL_INTERVAL: how often the worker looks for due repositories
	Timeout      time.Duration // PULL_SYNC_TIMEOUT: limit on one repository's sync
	Concurrency  int           // PULL_SYNC_CONCURRENCY: concurrent syncs per worker
}

// LoadPullSync reads the PULL_SYNC_* variables. An invalid or negative value
// keeps its default; only PULL_SYNC_INTERVAL accepts zero, which turns the sync
// off. An interval that is not whole seconds from model.MinPullSyncInterval to
// model.MaxPullSyncInterval keeps its default with a logged warning.
func LoadPullSync(getenv func(string) string) PullSync {
	c := PullSync{
		Interval:     time.Minute,
		PollInterval: 5 * time.Second,
		Timeout:      2 * time.Minute,
		Concurrency:  2,
	}
	duration := func(key string, dst *time.Duration) {
		if d, err := time.ParseDuration(getenv(key)); err == nil && d > 0 {
			*dst = d
		}
	}
	envSyncInterval(getenv, "PULL_SYNC_INTERVAL", &c.Interval, model.MinPullSyncInterval, model.MaxPullSyncInterval, true)
	duration("PULL_SYNC_POLL_INTERVAL", &c.PollInterval)
	duration("PULL_SYNC_TIMEOUT", &c.Timeout)
	if n, err := strconv.Atoi(getenv("PULL_SYNC_CONCURRENCY")); err == nil && n > 0 {
		c.Concurrency = n
	}
	return c
}
