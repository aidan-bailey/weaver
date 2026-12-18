package config

import (
	"testing"
	"time"
)

func TestLoadPullSync_Defaults(t *testing.T) {
	got := LoadPullSync(envMap(nil))
	want := PullSync{Interval: time.Minute, PollInterval: 5 * time.Second, Timeout: 2 * time.Minute, Concurrency: 2}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadPullSync_Overrides(t *testing.T) {
	got := LoadPullSync(envMap(map[string]string{
		"PULL_SYNC_INTERVAL":      "2m",
		"PULL_SYNC_POLL_INTERVAL": "10s",
		"PULL_SYNC_TIMEOUT":       "30s",
		"PULL_SYNC_CONCURRENCY":   "4",
	}))
	want := PullSync{Interval: 2 * time.Minute, PollInterval: 10 * time.Second, Timeout: 30 * time.Second, Concurrency: 4}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestLoadPullSync_ZeroIntervalTurnsItOff(t *testing.T) {
	got := LoadPullSync(envMap(map[string]string{"PULL_SYNC_INTERVAL": "0"}))
	if got.Interval != 0 {
		t.Fatalf("interval = %v, want 0", got.Interval)
	}
	if got.PollInterval != 5*time.Second || got.Timeout != 2*time.Minute || got.Concurrency != 2 {
		t.Errorf("zero interval changed the other settings: %+v", got)
	}
}

func TestLoadPullSync_InvalidKeepsDefaults(t *testing.T) {
	want := LoadPullSync(envMap(nil))
	for _, bad := range []string{"abc", "-5m", "7s"} { // 7s is below the minimum interval
		if got := LoadPullSync(envMap(map[string]string{"PULL_SYNC_INTERVAL": bad})); got != want {
			t.Errorf("PULL_SYNC_INTERVAL %q: got %+v, want %+v", bad, got, want)
		}
	}
	for _, bad := range []string{"abc", "-5m", "0"} {
		got := LoadPullSync(envMap(map[string]string{
			"PULL_SYNC_TIMEOUT":       bad,
			"PULL_SYNC_POLL_INTERVAL": bad,
			"PULL_SYNC_CONCURRENCY":   bad,
		}))
		if got != want {
			t.Errorf("value %q: got %+v, want %+v", bad, got, want)
		}
	}
}
