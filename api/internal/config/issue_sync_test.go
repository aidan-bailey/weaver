package config

import (
	"testing"
	"time"
)

func TestLoadIssueSync_Defaults(t *testing.T) {
	c := LoadIssueSync(envMap(nil))
	want := IssueSync{Interval: 5 * time.Minute, AnonInterval: 30 * time.Minute,
		Timeout: 2 * time.Minute, PollInterval: time.Minute, Concurrency: 2}
	if c != want || !c.Enabled() {
		t.Fatalf("got %+v", c)
	}
}

func TestLoadIssueSync_ZeroIntervalDisables(t *testing.T) {
	if LoadIssueSync(envMap(map[string]string{"ISSUE_SYNC_INTERVAL": "0"})).Enabled() {
		t.Fatal("0 must disable")
	}
}

func TestLoadIssueSync_InvalidKeepsDefaults(t *testing.T) {
	want := LoadIssueSync(envMap(nil))
	for _, bad := range []string{"abc", "-5m", "0"} {
		got := LoadIssueSync(envMap(map[string]string{
			"ISSUE_SYNC_ANON_INTERVAL": bad,
			"ISSUE_SYNC_TIMEOUT":       bad,
			"ISSUE_SYNC_POLL_INTERVAL": bad,
			"ISSUE_SYNC_CONCURRENCY":   bad,
		}))
		if got != want {
			t.Errorf("value %q: got %+v, want %+v", bad, got, want)
		}
	}
	for _, bad := range []string{"abc", "-5m"} {
		got := LoadIssueSync(envMap(map[string]string{"ISSUE_SYNC_INTERVAL": bad}))
		if got != want {
			t.Errorf("ISSUE_SYNC_INTERVAL %q: got %+v, want %+v", bad, got, want)
		}
	}
}

func TestLoadIssueSync_Overrides(t *testing.T) {
	got := LoadIssueSync(envMap(map[string]string{
		"ISSUE_SYNC_INTERVAL":      "1m",
		"ISSUE_SYNC_ANON_INTERVAL": "2h",
		"ISSUE_SYNC_TIMEOUT":       "30s",
		"ISSUE_SYNC_POLL_INTERVAL": "10s",
		"ISSUE_SYNC_CONCURRENCY":   "4",
	}))
	want := IssueSync{Interval: time.Minute, AnonInterval: 2 * time.Hour,
		Timeout: 30 * time.Second, PollInterval: 10 * time.Second, Concurrency: 4}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestIssueSync_Defaults(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		enabled  bool
		interval time.Duration
		anon     time.Duration
	}{
		{"unset", nil, true, 5 * time.Minute, 30 * time.Minute},
		{"interval 0 turns it off and keeps the default interval", map[string]string{"ISSUE_SYNC_INTERVAL": "0"}, false, 5 * time.Minute, 30 * time.Minute},
		{"overrides", map[string]string{"ISSUE_SYNC_INTERVAL": "45s", "ISSUE_SYNC_ANON_INTERVAL": "10m"}, true, 45 * time.Second, 10 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enabled, interval, anon := LoadIssueSync(envMap(tt.env)).Defaults()
			if enabled != tt.enabled || interval != tt.interval || anon != tt.anon {
				t.Fatalf("Defaults() = (%v, %v, %v), want (%v, %v, %v)", enabled, interval, anon, tt.enabled, tt.interval, tt.anon)
			}
		})
	}
}
