package config

import (
	"strings"
	"testing"
	"time"
)

func TestConfig_ItemCheckDurations(t *testing.T) {
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("STORAGE_ACCESS_KEY", "a")
	t.Setenv("STORAGE_SECRET_KEY", "b")

	load := func(t *testing.T, interval, delay string) *Config {
		t.Helper()
		t.Setenv("ITEM_CHECK_INTERVAL", interval)
		t.Setenv("ITEM_CHECK_DELAY", delay)
		cfg, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	tests := []struct {
		name            string
		interval, delay string
		wantInterval    time.Duration
		wantDelay       time.Duration
	}{
		{"defaults", "", "", 30 * time.Second, 2 * time.Minute},
		{"both read", "5s", "1s", 5 * time.Second, time.Second},
		{"unparsable keeps the default", "nope", "later", 30 * time.Second, 2 * time.Minute},
		{"zero keeps the default", "0s", "0s", 30 * time.Second, 2 * time.Minute},
		{"negative keeps the default", "-5s", "-1m", 30 * time.Second, 2 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := load(t, tt.interval, tt.delay)
			if cfg.ItemCheckInterval != tt.wantInterval {
				t.Errorf("ItemCheckInterval = %s, want %s", cfg.ItemCheckInterval, tt.wantInterval)
			}
			if cfg.ItemCheckDelay != tt.wantDelay {
				t.Errorf("ItemCheckDelay = %s, want %s", cfg.ItemCheckDelay, tt.wantDelay)
			}
		})
	}
}

func TestEnvDuration(t *testing.T) {
	const def = 45 * time.Second
	tests := []struct {
		name, value string
		want        time.Duration
	}{
		{"unset keeps the default", "", def},
		{"a duration is read", "5s", 5 * time.Second},
		{"unparsable keeps the default", "nope", def},
		{"zero keeps the default", "0s", def},
		{"negative keeps the default", "-5s", def},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			getenv := func(name string) string {
				if name != "SOME_INTERVAL" {
					t.Errorf("read %s, want SOME_INTERVAL", name)
				}
				return tt.value
			}
			if got := envDuration(getenv, "SOME_INTERVAL", def); got != tt.want {
				t.Errorf("envDuration = %s, want %s", got, tt.want)
			}
		})
	}
}
