package config

import (
	"strconv"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

// IssueSync configures the worker's read-only copy of GitHub issues.
type IssueSync struct {
	Interval     time.Duration // ISSUE_SYNC_INTERVAL: age of the last attempt before a repository's issues are synced again; 0 turns issue sync off
	AnonInterval time.Duration // ISSUE_SYNC_ANON_INTERVAL: the same for repositories synced without a credential
	Timeout      time.Duration // ISSUE_SYNC_TIMEOUT: limit on one repository's sync
	PollInterval time.Duration // ISSUE_SYNC_POLL_INTERVAL: how often the worker looks for due repositories
	Concurrency  int           // ISSUE_SYNC_CONCURRENCY: concurrent syncs per worker
}

// Enabled reports whether the environment turns issue sync on.
func (c IssueSync) Enabled() bool { return c.Interval > 0 }

// Defaults is what issue sync does until an administrator saves a setting. A
// zero ISSUE_SYNC_INTERVAL means off, and the interval then reads as the
// five-minute default, so switching sync on starts from a sensible value.
func (c IssueSync) Defaults() (enabled bool, interval, anonInterval time.Duration) {
	interval = c.Interval
	if interval == 0 {
		interval = 5 * time.Minute
	}
	return c.Enabled(), interval, c.AnonInterval
}

// LoadIssueSync reads the ISSUE_SYNC_* variables. An invalid or negative value
// keeps its default; only ISSUE_SYNC_INTERVAL accepts zero, which disables
// issue sync. An interval outside the range the settings accept
// (model.MinIssueSyncInterval, model.MaxIssueSyncInterval), or not in whole
// seconds, keeps its default with a logged warning, so Defaults() always
// passes IssueSyncSettings.Validate.
func LoadIssueSync(getenv func(string) string) IssueSync {
	c := IssueSync{
		Interval:     5 * time.Minute,
		AnonInterval: 30 * time.Minute,
		Timeout:      2 * time.Minute,
		PollInterval: time.Minute,
		Concurrency:  2,
	}
	duration := func(key string, dst *time.Duration) {
		if d, err := time.ParseDuration(getenv(key)); err == nil && d > 0 {
			*dst = d
		}
	}
	envSyncInterval(getenv, "ISSUE_SYNC_INTERVAL", &c.Interval, model.MinIssueSyncInterval, model.MaxIssueSyncInterval, true)
	envSyncInterval(getenv, "ISSUE_SYNC_ANON_INTERVAL", &c.AnonInterval, model.MinIssueSyncInterval, model.MaxIssueSyncInterval, false)
	duration("ISSUE_SYNC_TIMEOUT", &c.Timeout)
	duration("ISSUE_SYNC_POLL_INTERVAL", &c.PollInterval)
	if n, err := strconv.Atoi(getenv("ISSUE_SYNC_CONCURRENCY")); err == nil && n > 0 {
		c.Concurrency = n
	}
	return c
}
