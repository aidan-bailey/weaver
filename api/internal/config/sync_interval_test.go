package config

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// captureWarnings swaps zerolog's global logger for one writing to the
// returned buffer, restoring it when the test ends. Tests that use it do not
// run in parallel.
func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	saved := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = saved })
	return &buf
}

func TestLoadCISync_OutOfRangeIntervalKeepsDefaultAndWarns(t *testing.T) {
	def := LoadCISync(envMap(nil))
	cases := []struct{ key, value string }{
		{"CI_SYNC_INTERVAL", "10s"}, // below model.MinCISyncInterval
		{"CI_SYNC_INTERVAL", "25h"}, // above model.MaxCISyncInterval
		{"CI_SYNC_INTERVAL", "90500ms"},
		{"CI_SYNC_ACTIVE_INTERVAL", "1s"},
		{"CI_SYNC_ACTIVE_INTERVAL", "2h"},
		{"CI_SYNC_ANON_INTERVAL", "30s"},
		{"CI_SYNC_ANON_INTERVAL", "48h"},
	}
	for _, c := range cases {
		t.Run(c.key+"="+c.value, func(t *testing.T) {
			buf := captureWarnings(t)
			got := LoadCISync(envMap(map[string]string{c.key: c.value}))
			if got != def {
				t.Errorf("got %+v, want the defaults %+v", got, def)
			}
			if err := got.Defaults().Validate(); err != nil {
				t.Errorf("Defaults() fails the settings' own Validate: %v", err)
			}
			if out := buf.String(); !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, c.key) || !strings.Contains(out, c.value) {
				t.Errorf("log = %q, want a warning naming %s and %s", out, c.key, c.value)
			}
		})
	}
}

func TestLoadCISync_IntervalsAtTheBoundsAreKept(t *testing.T) {
	buf := captureWarnings(t)
	got := LoadCISync(envMap(map[string]string{
		"CI_SYNC_INTERVAL":        model.MinCISyncInterval.String(),
		"CI_SYNC_ACTIVE_INTERVAL": model.MinCISyncActiveInterval.String(),
		"CI_SYNC_ANON_INTERVAL":   model.MaxCISyncAnonInterval.String(),
	}))
	if got.Interval != model.MinCISyncInterval || got.ActiveInterval != model.MinCISyncActiveInterval || got.AnonInterval != model.MaxCISyncAnonInterval {
		t.Errorf("got %+v, want the bounds kept", got)
	}
	if err := got.Defaults().Validate(); err != nil {
		t.Errorf("Defaults() fails Validate: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("a value inside the range logged %q", buf.String())
	}
}

func TestLoadCISync_ZeroIntervalStillTurnsSyncOffWithoutAWarning(t *testing.T) {
	buf := captureWarnings(t)
	got := LoadCISync(envMap(map[string]string{"CI_SYNC_INTERVAL": "0"}))
	if got.Interval != 0 || got.Defaults().Enabled {
		t.Errorf("got %+v, want sync off", got)
	}
	if err := got.Defaults().Validate(); err != nil {
		t.Errorf("Defaults() fails Validate: %v", err)
	}
	if buf.Len() != 0 {
		t.Errorf("0 logged %q", buf.String())
	}
}

func TestLoadIssueSync_OutOfRangeIntervalKeepsDefaultAndWarns(t *testing.T) {
	def := LoadIssueSync(envMap(nil))
	cases := []struct{ key, value string }{
		{"ISSUE_SYNC_INTERVAL", "10s"}, // below model.MinIssueSyncInterval
		{"ISSUE_SYNC_INTERVAL", "25h"}, // above model.MaxIssueSyncInterval
		{"ISSUE_SYNC_INTERVAL", "90500ms"},
		{"ISSUE_SYNC_ANON_INTERVAL", "30s"},
		{"ISSUE_SYNC_ANON_INTERVAL", "48h"},
	}
	for _, c := range cases {
		t.Run(c.key+"="+c.value, func(t *testing.T) {
			buf := captureWarnings(t)
			got := LoadIssueSync(envMap(map[string]string{c.key: c.value}))
			if got != def {
				t.Errorf("got %+v, want the defaults %+v", got, def)
			}
			enabled, interval, anon := got.Defaults()
			if err := (model.IssueSyncSettings{Enabled: enabled, Interval: interval, AnonInterval: anon}).Validate(); err != nil {
				t.Errorf("Defaults() fails the settings' own Validate: %v", err)
			}
			if out := buf.String(); !strings.Contains(out, `"level":"warn"`) || !strings.Contains(out, c.key) || !strings.Contains(out, c.value) {
				t.Errorf("log = %q, want a warning naming %s and %s", out, c.key, c.value)
			}
		})
	}
}

func TestLoadIssueSync_IntervalsAtTheBoundsAreKept(t *testing.T) {
	buf := captureWarnings(t)
	got := LoadIssueSync(envMap(map[string]string{
		"ISSUE_SYNC_INTERVAL":      model.MinIssueSyncInterval.String(),
		"ISSUE_SYNC_ANON_INTERVAL": model.MaxIssueSyncInterval.String(),
	}))
	if got.Interval != model.MinIssueSyncInterval || got.AnonInterval != model.MaxIssueSyncInterval {
		t.Errorf("got %+v, want the bounds kept", got)
	}
	if buf.Len() != 0 {
		t.Errorf("a value inside the range logged %q", buf.String())
	}
}

func TestLoadIssueSync_ZeroIntervalStillTurnsSyncOffWithoutAWarning(t *testing.T) {
	buf := captureWarnings(t)
	if got := LoadIssueSync(envMap(map[string]string{"ISSUE_SYNC_INTERVAL": "0"})); got.Interval != 0 || got.Enabled() {
		t.Errorf("got %+v, want sync off", got)
	}
	if buf.Len() != 0 {
		t.Errorf("0 logged %q", buf.String())
	}
}
