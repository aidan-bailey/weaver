package main

import (
	"testing"
	"time"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadSettings_Defaults(t *testing.T) {
	s, err := loadSettings(env(map[string]string{"SERENA_TOKEN": " tok\n", "MIRROR_DIR": "/mirrors", "PATH": "/usr/bin:/bin"}))
	if err != nil {
		t.Fatal(err)
	}
	if s.Token != "tok" || s.MirrorDir != "/mirrors" || s.PathEnv != "/usr/bin:/bin" {
		t.Errorf("settings = %+v", s)
	}
	if s.PollInterval != 30*time.Second || s.DataDir != "/var/lib/serena" || s.Addr != ":9140" || s.SerenaBin != "serena" || s.LanguageServersDir != "" {
		t.Errorf("defaults = %+v", s)
	}
}

func TestLoadSettings_Overrides(t *testing.T) {
	s, err := loadSettings(env(map[string]string{
		"SERENA_TOKEN": "tok", "MIRROR_DIR": "/m", "SERENA_POLL_INTERVAL": "5s",
		"SERENA_DATA_DIR": "/data", "SERENA_ADDR": "127.0.0.1:1", "SERENA_BIN": "/opt/serena",
		"SERENA_LS_DIR": "/opt/serena/language_servers",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.PollInterval != 5*time.Second || s.DataDir != "/data" || s.Addr != "127.0.0.1:1" || s.SerenaBin != "/opt/serena" || s.LanguageServersDir != "/opt/serena/language_servers" {
		t.Errorf("settings = %+v", s)
	}
}

func TestLoadSettings_Errors(t *testing.T) {
	cases := map[string]map[string]string{
		"no token":          {"MIRROR_DIR": "/m"},
		"blank token":       {"SERENA_TOKEN": "  ", "MIRROR_DIR": "/m"},
		"no mirror dir":     {"SERENA_TOKEN": "t"},
		"bad interval":      {"SERENA_TOKEN": "t", "MIRROR_DIR": "/m", "SERENA_POLL_INTERVAL": "soon"},
		"zero interval":     {"SERENA_TOKEN": "t", "MIRROR_DIR": "/m", "SERENA_POLL_INTERVAL": "0s"},
		"negative interval": {"SERENA_TOKEN": "t", "MIRROR_DIR": "/m", "SERENA_POLL_INTERVAL": "-5s"},
	}
	for name, vars := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := loadSettings(env(vars)); err == nil {
				t.Error("no error")
			}
		})
	}
}
