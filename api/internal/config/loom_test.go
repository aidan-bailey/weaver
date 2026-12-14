package config

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func fullLoomEnv() map[string]string {
	return map[string]string{
		"LOOM_URL":              "http://host.docker.internal:7421/",
		"LOOM_TOKEN":            "tok",
		"LOOM_AGENT_USER":       "agent@example.com",
		"LOOM_AGENT_WEAVER_URL": "http://localhost:8080/",
	}
}

func TestLoadLoom_NotConfigured(t *testing.T) {
	cfg, err := LoadLoom(envOf(nil), noFile)
	if cfg != nil || err != nil {
		t.Fatalf("got %+v, %v; want nil, nil", cfg, err)
	}
}

func TestLoadLoom_Complete(t *testing.T) {
	cfg, err := LoadLoom(envOf(fullLoomEnv()), noFile)
	if err != nil {
		t.Fatal(err)
	}
	want := Loom{
		URL:             "http://host.docker.internal:7421",
		Token:           "tok",
		AgentUser:       "agent@example.com",
		AgentWeaverURL:  "http://localhost:8080",
		AgentMCPCommand: DefaultLoomAgentMCPCommand,
	}
	want.TransitionOutputTimeout = 30 * time.Minute
	want.TransitionActionTimeout = 70 * time.Second
	want.MergeInterval = 5 * time.Minute
	if *cfg != want {
		t.Fatalf("got %+v, want %+v", *cfg, want)
	}
}

func TestLoadLoom_OptionalVars(t *testing.T) {
	env := fullLoomEnv()
	env["LOOM_AGENT_MCP_COMMAND"] = "/usr/local/bin/weaver-mcp"
	env["LOOM_WEB_URL"] = "http://loom.localhost:7420/"
	cfg, err := LoadLoom(envOf(env), noFile)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AgentMCPCommand != "/usr/local/bin/weaver-mcp" || cfg.WebURL != "http://loom.localhost:7420" {
		t.Fatalf("got %+v", *cfg)
	}
}

func TestLoadLoom_TokenFile(t *testing.T) {
	env := fullLoomEnv()
	delete(env, "LOOM_TOKEN")
	env["LOOM_TOKEN_FILE"] = "/run/secrets/loom"
	read := func(path string) ([]byte, error) {
		if path != "/run/secrets/loom" {
			return nil, errors.New("unexpected path")
		}
		return []byte("  filetok\n"), nil
	}
	cfg, err := LoadLoom(envOf(env), read)
	if err != nil || cfg.Token != "filetok" {
		t.Fatalf("got %+v, %v", cfg, err)
	}
}

func TestLoadLoom_Invalid(t *testing.T) {
	cases := map[string]struct {
		mutate func(map[string]string)
		want   string
	}{
		"vars without URL": {func(m map[string]string) { delete(m, "LOOM_URL") }, "LOOM_URL"},
		"no token":         {func(m map[string]string) { delete(m, "LOOM_TOKEN") }, "LOOM_TOKEN"},
		"both tokens":      {func(m map[string]string) { m["LOOM_TOKEN_FILE"] = "/x" }, "only one"},
		"no agent user":    {func(m map[string]string) { delete(m, "LOOM_AGENT_USER") }, "LOOM_AGENT_USER"},
		"no agent URL":     {func(m map[string]string) { delete(m, "LOOM_AGENT_WEAVER_URL") }, "LOOM_AGENT_WEAVER_URL"},
		"unreadable file":  {func(m map[string]string) { delete(m, "LOOM_TOKEN"); m["LOOM_TOKEN_FILE"] = "/x" }, "LOOM_TOKEN_FILE"},
		"web URL alone":    {func(m map[string]string) { clear(m); m["LOOM_WEB_URL"] = "http://x" }, "LOOM_URL"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			env := fullLoomEnv()
			c.mutate(env)
			cfg, err := LoadLoom(envOf(env), noFile)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %+v, %v; want an error naming %q", cfg, err, c.want)
			}
		})
	}
}

func TestLoadLoom_EmptyTokenFile(t *testing.T) {
	env := fullLoomEnv()
	delete(env, "LOOM_TOKEN")
	env["LOOM_TOKEN_FILE"] = "/x"
	_, err := LoadLoom(envOf(env), func(string) ([]byte, error) { return []byte(" \n"), nil })
	if err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("got %v; want an empty-file error", err)
	}
}

func TestLoadLoom_TransitionOutputTimeout(t *testing.T) {
	t.Run("unset is 30m", func(t *testing.T) {
		cfg, err := LoadLoom(envOf(fullLoomEnv()), noFile)
		if err != nil || cfg.TransitionOutputTimeout != 30*time.Minute {
			t.Fatalf("got %+v, %v; want 30m", cfg, err)
		}
	})
	t.Run("set", func(t *testing.T) {
		env := fullLoomEnv()
		env["LOOM_TRANSITION_OUTPUT_TIMEOUT"] = "45m"
		cfg, err := LoadLoom(envOf(env), noFile)
		if err != nil || cfg.TransitionOutputTimeout != 45*time.Minute {
			t.Fatalf("got %+v, %v; want 45m", cfg, err)
		}
	})
	for _, v := range []string{"soon", "0s", "-1m"} {
		t.Run("rejects "+v, func(t *testing.T) {
			env := fullLoomEnv()
			env["LOOM_TRANSITION_OUTPUT_TIMEOUT"] = v
			_, err := LoadLoom(envOf(env), noFile)
			if err == nil || !strings.Contains(err.Error(), "LOOM_TRANSITION_OUTPUT_TIMEOUT must be a positive duration") {
				t.Fatalf("got %v; want the positive-duration error", err)
			}
		})
	}
	t.Run("without LOOM_URL", func(t *testing.T) {
		_, err := LoadLoom(envOf(map[string]string{"LOOM_TRANSITION_OUTPUT_TIMEOUT": "45m"}), noFile)
		if err == nil || !strings.Contains(err.Error(), "LOOM_* variables are set but LOOM_URL is not") {
			t.Fatalf("got %v; want the partial-set error", err)
		}
	})
}

func TestLoadLoom_MergeInterval(t *testing.T) {
	t.Run("unset is 5m", func(t *testing.T) {
		cfg, err := LoadLoom(envOf(fullLoomEnv()), noFile)
		if err != nil || cfg.MergeInterval != 5*time.Minute {
			t.Fatalf("got %+v, %v; want 5m", cfg, err)
		}
	})
	t.Run("set", func(t *testing.T) {
		env := fullLoomEnv()
		env["LOOM_MERGE_INTERVAL"] = "2s"
		cfg, err := LoadLoom(envOf(env), noFile)
		if err != nil || cfg.MergeInterval != 2*time.Second {
			t.Fatalf("got %+v, %v; want 2s", cfg, err)
		}
	})
	for _, v := range []string{"0", "-1m", "soon"} {
		t.Run("rejects "+v, func(t *testing.T) {
			env := fullLoomEnv()
			env["LOOM_MERGE_INTERVAL"] = v
			_, err := LoadLoom(envOf(env), noFile)
			if err == nil || !strings.Contains(err.Error(), "LOOM_MERGE_INTERVAL must be a positive duration") {
				t.Fatalf("got %v; want the positive-duration error", err)
			}
		})
	}
	t.Run("without LOOM_URL", func(t *testing.T) {
		_, err := LoadLoom(envOf(map[string]string{"LOOM_MERGE_INTERVAL": "2s"}), noFile)
		if err == nil || !strings.Contains(err.Error(), "LOOM_* variables are set but LOOM_URL is not") {
			t.Fatalf("got %v; want the partial-set error", err)
		}
	})
}

func TestLoadLoom_TransitionActionTimeout(t *testing.T) {
	t.Run("unset is 70s", func(t *testing.T) {
		cfg, err := LoadLoom(envOf(fullLoomEnv()), noFile)
		if err != nil || cfg.TransitionActionTimeout != 70*time.Second {
			t.Fatalf("got %+v, %v; want 70s", cfg, err)
		}
	})
	t.Run("set", func(t *testing.T) {
		env := fullLoomEnv()
		env["LOOM_TRANSITION_ACTION_TIMEOUT"] = "90s"
		cfg, err := LoadLoom(envOf(env), noFile)
		if err != nil || cfg.TransitionActionTimeout != 90*time.Second {
			t.Fatalf("got %+v, %v; want 90s", cfg, err)
		}
	})
	for _, v := range []string{"soon", "0s", "-1m"} {
		t.Run("rejects "+v, func(t *testing.T) {
			env := fullLoomEnv()
			env["LOOM_TRANSITION_ACTION_TIMEOUT"] = v
			_, err := LoadLoom(envOf(env), noFile)
			if err == nil || !strings.Contains(err.Error(), "LOOM_TRANSITION_ACTION_TIMEOUT must be a positive duration") {
				t.Fatalf("got %v; want the positive-duration error", err)
			}
		})
	}
	t.Run("without LOOM_URL", func(t *testing.T) {
		_, err := LoadLoom(envOf(map[string]string{"LOOM_TRANSITION_ACTION_TIMEOUT": "90s"}), noFile)
		if err == nil || !strings.Contains(err.Error(), "LOOM_* variables are set but LOOM_URL is not") {
			t.Fatalf("got %v; want the partial-set error", err)
		}
	})
}
