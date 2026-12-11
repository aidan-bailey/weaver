package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestLoadAssistant(t *testing.T) {
	files := map[string]string{"/run/tok": " file-token \n", "/run/empty": "  \n"}
	readFile := func(p string) ([]byte, error) {
		if v, ok := files[p]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("no such file")
	}
	cases := []struct {
		name    string
		env     map[string]string
		want    *Assistant
		wantErr bool
	}{
		{name: "unset", env: map[string]string{}, want: nil},
		{name: "full", env: map[string]string{"ASSISTANT_URL": "http://assistant:7431/", "ASSISTANT_TOKEN": " tok "},
			want: &Assistant{URL: "http://assistant:7431", Token: "tok", RunConcurrency: 2, RunTimeout: 30 * time.Minute}},
		{name: "token file", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN_FILE": "/run/tok"},
			want: &Assistant{URL: "http://a", Token: "file-token", RunConcurrency: 2, RunTimeout: 30 * time.Minute}},
		{name: "token without url", env: map[string]string{"ASSISTANT_TOKEN": "tok"}, wantErr: true},
		{name: "token file without url", env: map[string]string{"ASSISTANT_TOKEN_FILE": "/run/tok"}, wantErr: true},
		{name: "url without token", env: map[string]string{"ASSISTANT_URL": "http://a"}, wantErr: true},
		{name: "both tokens", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN": "t", "ASSISTANT_TOKEN_FILE": "/run/tok"}, wantErr: true},
		{name: "unreadable file", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN_FILE": "/nope"}, wantErr: true},
		{name: "empty file", env: map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN_FILE": "/run/empty"}, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := LoadAssistant(func(k string) string { return c.env[k] }, readFile)
			if c.wantErr {
				if err == nil {
					t.Fatalf("want error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestLoadAssistant_RunSettings(t *testing.T) {
	base := map[string]string{"ASSISTANT_URL": "http://a", "ASSISTANT_TOKEN": "tok"}
	load := func(extra map[string]string) (*Assistant, error) {
		env := map[string]string{}
		for k, v := range base {
			env[k] = v
		}
		for k, v := range extra {
			env[k] = v
		}
		return LoadAssistant(func(k string) string { return env[k] }, nil)
	}

	got, err := load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.RunConcurrency != 2 || got.RunTimeout != 30*time.Minute {
		t.Fatalf("defaults = %d, %v", got.RunConcurrency, got.RunTimeout)
	}

	got, err = load(map[string]string{"ASSISTANT_RUN_CONCURRENCY": "4", "ASSISTANT_RUN_TIMEOUT": "45m"})
	if err != nil {
		t.Fatal(err)
	}
	if got.RunConcurrency != 4 || got.RunTimeout != 45*time.Minute {
		t.Fatalf("read = %d, %v", got.RunConcurrency, got.RunTimeout)
	}

	for _, v := range []string{"0", "-1", "x"} {
		if _, err := load(map[string]string{"ASSISTANT_RUN_CONCURRENCY": v}); err == nil ||
			!strings.Contains(err.Error(), "ASSISTANT_RUN_CONCURRENCY") {
			t.Errorf("concurrency %q: err = %v, want one naming ASSISTANT_RUN_CONCURRENCY", v, err)
		}
	}
	for _, v := range []string{"0s", "-5m", "x"} {
		if _, err := load(map[string]string{"ASSISTANT_RUN_TIMEOUT": v}); err == nil ||
			!strings.Contains(err.Error(), "ASSISTANT_RUN_TIMEOUT") {
			t.Errorf("timeout %q: err = %v, want one naming ASSISTANT_RUN_TIMEOUT", v, err)
		}
	}

	// Both are read only when ASSISTANT_URL is set.
	got, err = LoadAssistant(func(k string) string {
		return map[string]string{"ASSISTANT_RUN_CONCURRENCY": "x"}[k]
	}, nil)
	if err != nil || got != nil {
		t.Fatalf("without ASSISTANT_URL: got %+v, %v; want nil, nil", got, err)
	}
}
