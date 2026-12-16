package config

import (
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs/gitmirror"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadMirror_Defaults(t *testing.T) {
	got := LoadMirror(envMap(nil))
	want := Mirror{Dir: "", SyncInterval: 15 * time.Minute, FetchTimeout: 10 * time.Minute, PollInterval: time.Minute, Concurrency: 2, ServeTimeout: 30 * time.Minute, ServeConcurrency: 2, PushMaxBytes: 1 << 30}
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
	want := Mirror{Dir: "/var/lib/weaver/mirrors", SyncInterval: 5 * time.Minute, FetchTimeout: 30 * time.Minute, PollInterval: 2 * time.Second, Concurrency: 4, ServeTimeout: 30 * time.Minute, ServeConcurrency: 2, PushMaxBytes: 1 << 30}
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
	want := Mirror{Dir: "", SyncInterval: 15 * time.Minute, FetchTimeout: 10 * time.Minute, PollInterval: time.Minute, Concurrency: 2, ServeTimeout: 30 * time.Minute, ServeConcurrency: 2, PushMaxBytes: 1 << 30}
	if got != want {
		t.Errorf("LoadMirror() = %+v, want %+v", got, want)
	}
}

// The serving defaults are gitmirror's own, so a Server given zero options and
// a Mirror loaded from an empty environment cannot disagree.
func TestLoadMirror_ServeDefaultsAreGitmirrors(t *testing.T) {
	got := LoadMirror(envMap(nil))
	if got.ServeConcurrency != gitmirror.DefaultServeConcurrency || got.PushMaxBytes != gitmirror.DefaultPushMaxBytes {
		t.Errorf("serve defaults = %d, %d; want gitmirror's %d, %d", got.ServeConcurrency, got.PushMaxBytes, gitmirror.DefaultServeConcurrency, gitmirror.DefaultPushMaxBytes)
	}
}

func TestLoadMirror_ServeDefaults(t *testing.T) {
	got := LoadMirror(envMap(nil))
	if got.ServeTimeout != 30*time.Minute || got.ServeConcurrency != 2 || got.PushMaxBytes != 1<<30 {
		t.Errorf("serve defaults = %v, %d, %d; want 30m, 2, %d", got.ServeTimeout, got.ServeConcurrency, got.PushMaxBytes, 1<<30)
	}
}

func TestLoadMirror_ServeOverrides(t *testing.T) {
	got := LoadMirror(envMap(map[string]string{
		"MIRROR_SERVE_TIMEOUT":     "5m",
		"MIRROR_SERVE_CONCURRENCY": "3",
		"MIRROR_PUSH_MAX_BYTES":    "1048576",
	}))
	if got.ServeTimeout != 5*time.Minute || got.ServeConcurrency != 3 || got.PushMaxBytes != 1048576 {
		t.Errorf("serve overrides = %v, %d, %d; want 5m, 3, 1048576", got.ServeTimeout, got.ServeConcurrency, got.PushMaxBytes)
	}
	for _, bad := range []map[string]string{
		{"MIRROR_SERVE_TIMEOUT": "soon", "MIRROR_SERVE_CONCURRENCY": "many", "MIRROR_PUSH_MAX_BYTES": "big"},
		{"MIRROR_SERVE_TIMEOUT": "-1m", "MIRROR_SERVE_CONCURRENCY": "0", "MIRROR_PUSH_MAX_BYTES": "-5"},
	} {
		got := LoadMirror(envMap(bad))
		if got.ServeTimeout != 30*time.Minute || got.ServeConcurrency != 2 || got.PushMaxBytes != 1<<30 {
			t.Errorf("LoadMirror(%v) serve = %v, %d, %d; want the defaults", bad, got.ServeTimeout, got.ServeConcurrency, got.PushMaxBytes)
		}
	}
}
