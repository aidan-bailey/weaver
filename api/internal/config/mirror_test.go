package config

import (
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadMirror_Defaults(t *testing.T) {
	got := LoadMirror(envMap(nil))
	want := Mirror{Dir: "", SyncInterval: 15 * time.Minute, FetchTimeout: 10 * time.Minute, PollInterval: time.Minute, Concurrency: 2}
	if got != want {
		t.Errorf("LoadMirror() = %+v, want %+v", got, want)
	}
	if got.Enabled() {
		t.Error("Enabled() with no MIRROR_DIR, want false")
	}
}

func TestLoadMirror_Overrides(t *testing.T) {
	got := LoadMirror(envMap(map[string]string{
		"MIRROR_DIR":           "/var/lib/weaver/mirrors",
		"MIRROR_SYNC_INTERVAL": "5m",
		"MIRROR_FETCH_TIMEOUT": "30m",
		"MIRROR_POLL_INTERVAL": "2s",
		"MIRROR_CONCURRENCY":   "4",
	}))
	want := Mirror{Dir: "/var/lib/weaver/mirrors", SyncInterval: 5 * time.Minute, FetchTimeout: 30 * time.Minute, PollInterval: 2 * time.Second, Concurrency: 4}
	if got != want {
		t.Errorf("LoadMirror() = %+v, want %+v", got, want)
	}
	if !got.Enabled() {
		t.Error("Enabled() with MIRROR_DIR set, want true")
	}
}

func TestLoadMirror_InvalidKeepsDefaults(t *testing.T) {
	got := LoadMirror(envMap(map[string]string{
		"MIRROR_DIR":           "  ",
		"MIRROR_SYNC_INTERVAL": "soon",
		"MIRROR_FETCH_TIMEOUT": "-1m",
		"MIRROR_POLL_INTERVAL": "0s",
		"MIRROR_CONCURRENCY":   "0",
	}))
	want := Mirror{Dir: "", SyncInterval: 15 * time.Minute, FetchTimeout: 10 * time.Minute, PollInterval: time.Minute, Concurrency: 2}
	if got != want {
		t.Errorf("LoadMirror() = %+v, want %+v", got, want)
	}
}
