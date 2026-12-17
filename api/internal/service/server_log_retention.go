package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ServerLogRetentionReader answers how long and how large the server log may
// grow right now: the administrator's saved setting, or the environment's
// defaults until one is saved. The trimmer asks it on every run and the API for
// the settings page, so a change applies without a restart. It keeps no state,
// and reads one row by primary key each time.
type ServerLogRetentionReader struct {
	settings SystemSettingRepositoryInterface
	defaults model.ServerLogRetention
	logger   zerolog.Logger
}

// NewServerLogRetentionReader creates a ServerLogRetentionReader. defaults is
// what applies when nothing valid is saved.
func NewServerLogRetentionReader(settings SystemSettingRepositoryInterface, defaults model.ServerLogRetention, logger zerolog.Logger) *ServerLogRetentionReader {
	return &ServerLogRetentionReader{settings: settings, defaults: defaults, logger: logger}
}

// Effective returns the retention in force. A stored value that does not parse
// or validate (someone edited the row by hand) reads as the defaults, with a
// warning, so the log keeps being trimmed on sound limits. Any other read error
// is returned.
func (r *ServerLogRetentionReader) Effective(ctx context.Context) (model.ServerLogRetention, error) {
	saved, err := r.settings.Get(ctx, model.SettingServerLogRetention)
	if errors.Is(err, model.ErrNotFound) {
		return r.defaults, nil
	}
	if err != nil {
		return model.ServerLogRetention{}, fmt.Errorf("reading system setting %s: %w", model.SettingServerLogRetention, err)
	}
	v, err := model.ParseServerLogRetention(saved.Value)
	if err == nil {
		err = v.Validate()
	}
	if err != nil {
		r.logger.Warn().Err(err).Str("key", model.SettingServerLogRetention).
			Msg("saved system setting is invalid; using the environment's defaults")
		return r.defaults, nil
	}
	return v, nil
}

// ServerLogTrimStore is what the trimmer deletes through
// (*repository.ServerLogRepository).
type ServerLogTrimStore interface {
	TotalBytes(ctx context.Context) (int64, error)
	// DeleteOlderThan looks only at the oldest limit entries and deletes those
	// logged before cutoff.
	DeleteOlderThan(ctx context.Context, cutoff time.Time, limit int) (int, error)
	// DeleteOldest deletes the oldest entries, at most limit, stopping with
	// the one whose removal brings the freed size to minBytes. It returns how
	// many it deleted and their size.
	DeleteOldest(ctx context.Context, limit int, minBytes int64) (int, int64, error)
}

const (
	// ServerLogTrimInterval is how often the trim runs.
	ServerLogTrimInterval = 5 * time.Minute
	// ServerLogTrimBudget is how long one run may delete before it stops and
	// leaves the rest to the next.
	ServerLogTrimBudget = 20 * time.Second

	serverLogTrimBatch = 5000
)

// ServerLogTrimmer deletes the oldest server log entries past the retention
// limits, in bounded batches.
type ServerLogTrimmer struct {
	store    ServerLogTrimStore
	settings *ServerLogRetentionReader
	now      func() time.Time
	budget   time.Duration
}

// NewServerLogTrimmer creates a ServerLogTrimmer. A run stops deleting once
// budget has passed on the clock now.
func NewServerLogTrimmer(store ServerLogTrimStore, settings *ServerLogRetentionReader, now func() time.Time, budget time.Duration) *ServerLogTrimmer {
	return &ServerLogTrimmer{store: store, settings: settings, now: now, budget: budget}
}

// Trim applies the age limit, then the size limit, in batches, and stops at
// the budget. It reads the setting on every call, and deletes nothing when it
// cannot. A run that ends at the budget (or when ctx ends) returns nil with
// work left over: a limit lowered far below the stored size is worked off over
// several runs, never as one huge delete. A failure carries the
// server_log_trim_failed key (trimFailed).
func (t *ServerLogTrimmer) Trim(ctx context.Context) error {
	limits, err := t.settings.Effective(ctx)
	if err != nil {
		return trimFailed(fmt.Errorf("reading server log retention: %w", err))
	}

	start := t.now()
	over := func() bool { return ctx.Err() != nil || t.now().Sub(start) >= t.budget }

	// A pass of DeleteOlderThan that deletes fewer than a batch has seen the
	// last of the old entries.
	cutoff := start.UTC().AddDate(0, 0, -limits.MaxAgeDays)
	for !over() {
		n, err := t.store.DeleteOlderThan(ctx, cutoff, serverLogTrimBatch)
		if err != nil {
			return trimFailed(fmt.Errorf("trimming server log by age: %w", err))
		}
		if n < serverLogTrimBatch {
			break
		}
	}
	if over() {
		return nil
	}

	total, err := t.store.TotalBytes(ctx)
	if err != nil {
		return trimFailed(fmt.Errorf("measuring the server log: %w", err))
	}
	// Each batch frees only the excess, so a log a little over its limit loses
	// a few entries, not a batch of them.
	maxBytes := int64(limits.MaxSizeMB) << 20
	for total > maxBytes && !over() {
		n, freed, err := t.store.DeleteOldest(ctx, serverLogTrimBatch, total-maxBytes)
		if err != nil {
			return trimFailed(fmt.Errorf("trimming server log by size: %w", err))
		}
		if n == 0 {
			break
		}
		total -= freed
	}
	return nil
}

// trimFailed keys a failed trim's error, keeping its cause, so the run's server
// log entry carries an error key like any other failed task's.
func trimFailed(err error) error {
	return &model.KeyedError{Err: err, Key: "server_log_trim_failed"}
}
