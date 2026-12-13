package config

import (
	"testing"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestLoadServerLog_Defaults(t *testing.T) {
	got := LoadServerLog(envMap(nil))
	if want := (ServerLog{MaxAgeDays: 30, MaxSizeMB: 1024, QueueMaxMB: 256}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got.Retention() != (model.ServerLogRetention{MaxAgeDays: 30, MaxSizeMB: 1024}) {
		t.Fatalf("Retention() = %+v", got.Retention())
	}
}

func TestLoadServerLog_Overrides(t *testing.T) {
	got := LoadServerLog(envMap(map[string]string{
		"SERVER_LOG_MAX_AGE_DAYS": "7",
		"SERVER_LOG_MAX_SIZE_MB":  "2048",
		"SERVER_LOG_QUEUE_MAX_MB": "64",
	}))
	if want := (ServerLog{MaxAgeDays: 7, MaxSizeMB: 2048, QueueMaxMB: 64}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got.Retention() != (model.ServerLogRetention{MaxAgeDays: 7, MaxSizeMB: 2048}) {
		t.Fatalf("Retention() = %+v", got.Retention())
	}
}

func TestLoadServerLog_InvalidKeepsDefaults(t *testing.T) {
	want := LoadServerLog(envMap(nil))
	for _, bad := range []string{"abc", "0", "-5", ""} {
		got := LoadServerLog(envMap(map[string]string{
			"SERVER_LOG_MAX_AGE_DAYS": bad,
			"SERVER_LOG_MAX_SIZE_MB":  bad,
			"SERVER_LOG_QUEUE_MAX_MB": bad,
		}))
		if got != want {
			t.Errorf("value %q: got %+v, want %+v", bad, got, want)
		}
	}
	// Age and size outside the model's bounds keep their defaults; the queue cap has no bound but positive.
	for name, env := range map[string]map[string]string{
		"age above max":  {"SERVER_LOG_MAX_AGE_DAYS": "3651"},
		"size below min": {"SERVER_LOG_MAX_SIZE_MB": "15"},
		"size above max": {"SERVER_LOG_MAX_SIZE_MB": "1048577"},
	} {
		if got := LoadServerLog(envMap(env)); got != want {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}
}
