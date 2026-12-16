package config

import (
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestLoadCISync_Defaults(t *testing.T) {
	got := LoadCISync(envMap(nil))
	want := CISync{Interval: 60 * time.Second, ActiveInterval: 15 * time.Second, AnonInterval: 30 * time.Minute,
		Timeout: 2 * time.Minute, PollInterval: 5 * time.Second, Concurrency: 2}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadCISync_Overrides(t *testing.T) {
	got := LoadCISync(envMap(map[string]string{
		"CI_SYNC_INTERVAL":        "2m",
		"CI_SYNC_ACTIVE_INTERVAL": "30s",
		"CI_SYNC_ANON_INTERVAL":   "2h",
		"CI_SYNC_TIMEOUT":         "30s",
		"CI_SYNC_POLL_INTERVAL":   "10s",
		"CI_SYNC_CONCURRENCY":     "4",
	}))
	want := CISync{Interval: 2 * time.Minute, ActiveInterval: 30 * time.Second, AnonInterval: 2 * time.Hour,
		Timeout: 30 * time.Second, PollInterval: 10 * time.Second, Concurrency: 4}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadCISync_InvalidKeepsDefaults(t *testing.T) {
	want := LoadCISync(envMap(nil))
	for _, bad := range []string{"abc", "-5m", "0"} {
		got := LoadCISync(envMap(map[string]string{
			"CI_SYNC_ACTIVE_INTERVAL": bad,
			"CI_SYNC_ANON_INTERVAL":   bad,
			"CI_SYNC_TIMEOUT":         bad,
			"CI_SYNC_POLL_INTERVAL":   bad,
			"CI_SYNC_CONCURRENCY":     bad,
		}))
		if got != want {
			t.Errorf("value %q: got %+v, want %+v", bad, got, want)
		}
	}
	for _, bad := range []string{"abc", "-5m"} {
		if got := LoadCISync(envMap(map[string]string{"CI_SYNC_INTERVAL": bad})); got != want {
			t.Errorf("CI_SYNC_INTERVAL %q: got %+v, want %+v", bad, got, want)
		}
	}
}

func TestLoadCISync_ActiveIntervalAboveTheIntervalIsLowered(t *testing.T) {
	got := LoadCISync(envMap(map[string]string{"CI_SYNC_INTERVAL": "20s", "CI_SYNC_ACTIVE_INTERVAL": "45s"}))
	if got.Interval != 20*time.Second || got.ActiveInterval != 20*time.Second {
		t.Fatalf("got interval %v, active %v; want both 20s", got.Interval, got.ActiveInterval)
	}
	// With the default interval of 60 s.
	got = LoadCISync(envMap(map[string]string{"CI_SYNC_ACTIVE_INTERVAL": "5m"}))
	if got.ActiveInterval != time.Minute {
		t.Fatalf("active = %v, want 1m", got.ActiveInterval)
	}
	// An interval of 0 turns sync off but reads as 60 s, so the comparison uses 60 s.
	got = LoadCISync(envMap(map[string]string{"CI_SYNC_INTERVAL": "0", "CI_SYNC_ACTIVE_INTERVAL": "5m"}))
	if got.Interval != 0 || got.ActiveInterval != time.Minute {
		t.Fatalf("got interval %v, active %v; want 0 and 1m", got.Interval, got.ActiveInterval)
	}
}

func TestCISync_Defaults(t *testing.T) {
	tests := []struct {
		name string
		env  map[string]string
		want model.CISyncSettings
	}{
		{"unset", nil, model.CISyncSettings{Enabled: true, Interval: time.Minute, ActiveInterval: 15 * time.Second, AnonInterval: 30 * time.Minute}},
		{"interval 0 turns it off and keeps the 60 s interval", map[string]string{"CI_SYNC_INTERVAL": "0"},
			model.CISyncSettings{Enabled: false, Interval: time.Minute, ActiveInterval: 15 * time.Second, AnonInterval: 30 * time.Minute}},
		{"overrides", map[string]string{"CI_SYNC_INTERVAL": "45s", "CI_SYNC_ACTIVE_INTERVAL": "10s", "CI_SYNC_ANON_INTERVAL": "10m"},
			model.CISyncSettings{Enabled: true, Interval: 45 * time.Second, ActiveInterval: 10 * time.Second, AnonInterval: 10 * time.Minute}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := LoadCISync(envMap(tt.env)).Defaults(); got != tt.want {
				t.Fatalf("Defaults() = %+v, want %+v", got, tt.want)
			}
		})
	}
}
