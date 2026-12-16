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

// SettingGitHubCISync is the system setting (a CISyncSettings object) that
// switches GitHub CI sync on or off and sets its intervals. Until an
// administrator saves it, the CI_SYNC_* variables decide.
const SettingGitHubCISync = "github_ci_sync"

// The ranges an administrator may set a CI sync interval in.
const (
	MinCISyncInterval       = 15 * time.Second
	MaxCISyncInterval       = 24 * time.Hour
	MinCISyncActiveInterval = 5 * time.Second
	MaxCISyncActiveInterval = time.Hour
	MinCISyncAnonInterval   = time.Minute
	MaxCISyncAnonInterval   = 24 * time.Hour
)

// CISyncSettings is what an administrator can change about CI sync at run time.
type CISyncSettings struct {
	Enabled        bool
	Interval       time.Duration // an idle repository read with a credential
	ActiveInterval time.Duration // a repository with an active run, read with a credential; at most Interval
	AnonInterval   time.Duration // repositories read without a credential
}

// ciSyncSettingsJSON is the setting's stored and served shape.
type ciSyncSettingsJSON struct {
	Enabled               bool  `json:"enabled"`
	IntervalSeconds       int64 `json:"interval_seconds"`
	ActiveIntervalSeconds int64 `json:"active_interval_seconds"`
	AnonIntervalSeconds   int64 `json:"anon_interval_seconds"`
}

// MarshalJSON writes the intervals as whole seconds.
func (s CISyncSettings) MarshalJSON() ([]byte, error) {
	return json.Marshal(ciSyncSettingsJSON{
		Enabled:               s.Enabled,
		IntervalSeconds:       int64(s.Interval / time.Second),
		ActiveIntervalSeconds: int64(s.ActiveInterval / time.Second),
		AnonIntervalSeconds:   int64(s.AnonInterval / time.Second),
	})
}

// Validate checks the three intervals: whole seconds, each in its range, and
// the active interval at most the interval, whether or not CI sync is enabled,
// so a value saved while it is off is still sound when it is switched on.
func (s CISyncSettings) Validate() error {
	for _, iv := range []struct {
		field    string
		d        time.Duration
		min, max time.Duration
	}{
		{"interval_seconds", s.Interval, MinCISyncInterval, MaxCISyncInterval},
		{"active_interval_seconds", s.ActiveInterval, MinCISyncActiveInterval, MaxCISyncActiveInterval},
		{"anon_interval_seconds", s.AnonInterval, MinCISyncAnonInterval, MaxCISyncAnonInterval},
	} {
		if iv.d%time.Second != 0 {
			return fmt.Errorf("%w: %s must be a whole number of seconds", ErrValidation, iv.field)
		}
		if iv.d < iv.min || iv.d > iv.max {
			return fmt.Errorf("%w: %s must be between %d and %d", ErrValidation, iv.field,
				int64(iv.min/time.Second), int64(iv.max/time.Second))
		}
	}
	if s.ActiveInterval > s.Interval {
		return fmt.Errorf("%w: active_interval_seconds must not be more than interval_seconds", ErrValidation)
	}
	return nil
}

// ParseCISyncSettings reads the setting's JSON. All four fields are required
// and must have their types; it does not check the range (Validate does).
func ParseCISyncSettings(raw json.RawMessage) (CISyncSettings, error) {
	var in struct {
		Enabled               *bool  `json:"enabled"`
		IntervalSeconds       *int64 `json:"interval_seconds"`
		ActiveIntervalSeconds *int64 `json:"active_interval_seconds"`
		AnonIntervalSeconds   *int64 `json:"anon_interval_seconds"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&in); err != nil {
		return CISyncSettings{}, fmt.Errorf("%w: invalid CI sync settings: %v", ErrValidation, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return CISyncSettings{}, fmt.Errorf("%w: invalid CI sync settings: unexpected data after the object", ErrValidation)
	}
	switch {
	case in.Enabled == nil:
		return CISyncSettings{}, fmt.Errorf("%w: enabled is required", ErrValidation)
	case in.IntervalSeconds == nil:
		return CISyncSettings{}, fmt.Errorf("%w: interval_seconds is required", ErrValidation)
	case in.ActiveIntervalSeconds == nil:
		return CISyncSettings{}, fmt.Errorf("%w: active_interval_seconds is required", ErrValidation)
	case in.AnonIntervalSeconds == nil:
		return CISyncSettings{}, fmt.Errorf("%w: anon_interval_seconds is required", ErrValidation)
	}
	// A count of seconds beyond what a Duration holds would wrap into range.
	const limit = math.MaxInt64 / int64(time.Second)
	// In the order Validate checks them, so the error names the first one wrong.
	for _, f := range []struct {
		field string
		n     int64
	}{
		{"interval_seconds", *in.IntervalSeconds},
		{"active_interval_seconds", *in.ActiveIntervalSeconds},
		{"anon_interval_seconds", *in.AnonIntervalSeconds},
	} {
		if f.n > limit || f.n < -limit {
			return CISyncSettings{}, fmt.Errorf("%w: %s is out of range", ErrValidation, f.field)
		}
	}
	return CISyncSettings{
		Enabled:        *in.Enabled,
		Interval:       time.Duration(*in.IntervalSeconds) * time.Second,
		ActiveInterval: time.Duration(*in.ActiveIntervalSeconds) * time.Second,
		AnonInterval:   time.Duration(*in.AnonIntervalSeconds) * time.Second,
	}, nil
}
