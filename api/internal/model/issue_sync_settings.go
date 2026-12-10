package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"time"
)

// SettingGitHubIssueSync is the system setting (an IssueSyncSettings object)
// that switches GitHub issue sync on or off and sets its intervals. Until an
// administrator saves it, the ISSUE_SYNC_* variables decide.
const SettingGitHubIssueSync = "github_issue_sync"

// The range an administrator may set an issue sync interval in.
const (
	MinIssueSyncInterval = time.Minute
	MaxIssueSyncInterval = 24 * time.Hour
)

// IssueSyncSettings is what an administrator can change about issue sync at run time.
type IssueSyncSettings struct {
	Enabled      bool
	Interval     time.Duration // repositories read with a credential
	AnonInterval time.Duration // repositories read without one
}

// issueSyncSettingsJSON is the setting's stored and served shape.
type issueSyncSettingsJSON struct {
	Enabled             bool  `json:"enabled"`
	IntervalSeconds     int64 `json:"interval_seconds"`
	AnonIntervalSeconds int64 `json:"anon_interval_seconds"`
}

// MarshalJSON writes the intervals as whole seconds.
func (s IssueSyncSettings) MarshalJSON() ([]byte, error) {
	return json.Marshal(issueSyncSettingsJSON{
		Enabled:             s.Enabled,
		IntervalSeconds:     int64(s.Interval / time.Second),
		AnonIntervalSeconds: int64(s.AnonInterval / time.Second),
	})
}

// Validate checks both intervals: whole seconds, from MinIssueSyncInterval to
// MaxIssueSyncInterval, whether or not issue sync is enabled, so a value saved
// while it is off is still sound when it is switched on.
func (s IssueSyncSettings) Validate() error {
	for _, iv := range []struct {
		field string
		d     time.Duration
	}{{"interval_seconds", s.Interval}, {"anon_interval_seconds", s.AnonInterval}} {
		if iv.d%time.Second != 0 {
			return fmt.Errorf("%w: %s must be a whole number of seconds", ErrValidation, iv.field)
		}
		if iv.d < MinIssueSyncInterval || iv.d > MaxIssueSyncInterval {
			return fmt.Errorf("%w: %s must be between %d and %d", ErrValidation, iv.field,
				int64(MinIssueSyncInterval/time.Second), int64(MaxIssueSyncInterval/time.Second))
		}
	}
	return nil
}

// ParseIssueSyncSettings reads the setting's JSON. All three fields are
// required and must have their types; it does not check the range (Validate does).
func ParseIssueSyncSettings(raw json.RawMessage) (IssueSyncSettings, error) {
	var in struct {
		Enabled             *bool  `json:"enabled"`
		IntervalSeconds     *int64 `json:"interval_seconds"`
		AnonIntervalSeconds *int64 `json:"anon_interval_seconds"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil {
		return IssueSyncSettings{}, fmt.Errorf("%w: invalid issue sync settings: %v", ErrValidation, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return IssueSyncSettings{}, fmt.Errorf("%w: invalid issue sync settings: unexpected data after the object", ErrValidation)
	}
	switch {
	case in.Enabled == nil:
		return IssueSyncSettings{}, fmt.Errorf("%w: enabled is required", ErrValidation)
	case in.IntervalSeconds == nil:
		return IssueSyncSettings{}, fmt.Errorf("%w: interval_seconds is required", ErrValidation)
	case in.AnonIntervalSeconds == nil:
		return IssueSyncSettings{}, fmt.Errorf("%w: anon_interval_seconds is required", ErrValidation)
	}
	// A count of seconds beyond what a Duration holds would wrap into range.
	const limit = math.MaxInt64 / int64(time.Second)
	for field, n := range map[string]int64{"interval_seconds": *in.IntervalSeconds, "anon_interval_seconds": *in.AnonIntervalSeconds} {
		if n > limit || n < -limit {
			return IssueSyncSettings{}, fmt.Errorf("%w: %s is out of range", ErrValidation, field)
		}
	}
	return IssueSyncSettings{
		Enabled:      *in.Enabled,
		Interval:     time.Duration(*in.IntervalSeconds) * time.Second,
		AnonInterval: time.Duration(*in.AnonIntervalSeconds) * time.Second,
	}, nil
}
