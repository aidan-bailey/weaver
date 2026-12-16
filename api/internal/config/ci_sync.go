package config

import (
	"strconv"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

// CISync configures the worker's read-only copy of GitHub Actions runs.
type CISync struct {
	Interval       time.Duration // CI_SYNC_INTERVAL: age of the last attempt before an idle repository is synced again; 0 turns CI sync off
	ActiveInterval time.Duration // CI_SYNC_ACTIVE_INTERVAL: the same while the repository has an active run and a credential; at most the interval
	AnonInterval   time.Duration // CI_SYNC_ANON_INTERVAL: the same for repositories synced without a credential
	Timeout        time.Duration // CI_SYNC_TIMEOUT: limit on one repository's sync
	PollInterval   time.Duration // CI_SYNC_POLL_INTERVAL: how often the worker looks for due repositories
	Concurrency    int           // CI_SYNC_CONCURRENCY: concurrent syncs per worker
}

// Defaults is what CI sync does until an administrator saves a setting. A zero
// CI_SYNC_INTERVAL means off, and the interval then reads as the 60-second
// default, so switching sync on starts from a sensible value.
func (c CISync) Defaults() model.CISyncSettings {
	interval := c.Interval
	if interval == 0 {
		interval = defaultCISyncInterval
	}
	return model.CISyncSettings{
		Enabled:        c.Interval > 0,
		Interval:       interval,
		ActiveInterval: c.ActiveInterval,
		AnonInterval:   c.AnonInterval,
	}
}

const defaultCISyncInterval = time.Minute

// LoadCISync reads the CI_SYNC_* variables. An invalid or negative value keeps
// its default; only CI_SYNC_INTERVAL accepts zero, which disables CI sync. An
// interval outside the range the settings accept (model.MinCISyncInterval and
// its neighbours), or not in whole seconds, keeps its default with a logged
// warning, so Defaults() always passes CISyncSettings.Validate. An active
// interval above the interval (the 60-second default when the interval is 0)
// is lowered to it.
func LoadCISync(getenv func(string) string) CISync {
	c := CISync{
		Interval:       defaultCISyncInterval,
		ActiveInterval: 15 * time.Second,
		AnonInterval:   30 * time.Minute,
		Timeout:        2 * time.Minute,
		PollInterval:   5 * time.Second,
		Concurrency:    2,
	}
	duration := func(key string, dst *time.Duration) {
		if d, err := time.ParseDuration(getenv(key)); err == nil && d > 0 {
			*dst = d
		}
	}
	envSyncInterval(getenv, "CI_SYNC_INTERVAL", &c.Interval, model.MinCISyncInterval, model.MaxCISyncInterval, true)
	envSyncInterval(getenv, "CI_SYNC_ACTIVE_INTERVAL", &c.ActiveInterval, model.MinCISyncActiveInterval, model.MaxCISyncActiveInterval, false)
	envSyncInterval(getenv, "CI_SYNC_ANON_INTERVAL", &c.AnonInterval, model.MinCISyncAnonInterval, model.MaxCISyncAnonInterval, false)
	duration("CI_SYNC_TIMEOUT", &c.Timeout)
	duration("CI_SYNC_POLL_INTERVAL", &c.PollInterval)
	if n, err := strconv.Atoi(getenv("CI_SYNC_CONCURRENCY")); err == nil && n > 0 {
		c.Concurrency = n
	}
	effective := c.Interval
	if effective == 0 {
		effective = defaultCISyncInterval
	}
	if c.ActiveInterval > effective {
		c.ActiveInterval = effective
	}
	return c
}
