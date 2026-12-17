package gitmirror

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRunner_RejectsUnlistedSubcommands(t *testing.T) {
	// A git path that does not exist proves no process is started: the
	// allow-list refuses before exec.
	r := runner{gitPath: "/nonexistent/git"}
	for _, sub := range []string{"push", "send-pack", "receive-pack", "upload-pack", "clone", "remote", "gc", ""} {
		_, err := r.run(context.Background(), runOpts{}, sub, "origin")
		if !errors.Is(err, ErrSubcommandNotAllowed) {
			t.Errorf("run(%q) error = %v, want ErrSubcommandNotAllowed", sub, err)
		}
	}
	if _, err := r.run(context.Background(), runOpts{}); !errors.Is(err, ErrSubcommandNotAllowed) {
		t.Errorf("run() with no args error = %v, want ErrSubcommandNotAllowed", err)
	}
}

func TestRunner_AllowsListedSubcommands(t *testing.T) {
	for _, sub := range []string{"init", "config", "fetch", "ls-remote", "symbolic-ref", "for-each-ref", "rev-parse", "count-objects", "update-ref", "merge-base", "rev-list"} {
		if !allowedSubcommands[sub] {
			t.Errorf("%q not allowed", sub)
		}
	}
	if len(allowedSubcommands) != 11 {
		t.Errorf("allow-list has %d entries, want exactly 11", len(allowedSubcommands))
	}
}

func TestRunner_TimeoutKillsHelperProcesses(t *testing.T) {
	// git does its network I/O in a git-remote-http child that inherits
	// git's stderr. Killing git alone leaves that child holding the pipe, and
	// run would wait for it, however long a stalled server keeps it.
	git := fakeGit(t, "sleep 30 &\nsleep 30")
	r := runner{gitPath: git}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := r.run(ctx, runOpts{dir: t.TempDir()}, "fetch")
	if !errors.Is(err, ErrTimeout) {
		t.Errorf("run error = %v, want ErrTimeout", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("run returned after %v, want the whole process group killed at the deadline", elapsed)
	}
}

func TestRunner_EnvAbortsStalledTransfers(t *testing.T) {
	cfg := map[string]string{}
	keys := map[string]string{}
	for _, kv := range (&runner{}).env(runOpts{}) {
		k, v, _ := strings.Cut(kv, "=")
		if n, ok := strings.CutPrefix(k, "GIT_CONFIG_KEY_"); ok {
			keys[n] = v
		}
		if n, ok := strings.CutPrefix(k, "GIT_CONFIG_VALUE_"); ok {
			cfg[n] = v
		}
	}
	got := map[string]string{}
	for n, k := range keys {
		got[k] = cfg[n]
	}
	if got["http.lowSpeedLimit"] != "1000" || got["http.lowSpeedTime"] != "60" {
		t.Errorf("lowSpeedLimit=%q lowSpeedTime=%q, want 1000 and 60", got["http.lowSpeedLimit"], got["http.lowSpeedTime"])
	}
}

func TestScrub_EveryFormOfTheToken(t *testing.T) {
	// A token whose escapes differ: a space is %20 in a path and + in a query.
	const token = "s3cr3t to+ken/?"
	forms := map[string]string{
		"raw":                  token,
		"the Basic credential": basicAuth(token),
		"bare base64":          base64.StdEncoding.EncodeToString([]byte(token)),
		"query-escaped":        url.QueryEscape(token),
		"path-escaped":         url.PathEscape(token),
	}
	for name, form := range forms {
		got := scrub("fatal: "+form+" end", token)
		if strings.Contains(got, form) || got != "fatal: *** end" {
			t.Errorf("%s: scrub = %q, want the form replaced with ***", name, got)
		}
	}
	if got := scrub("nothing here", ""); got != "nothing here" {
		t.Errorf("an empty token must leave the text alone, got %q", got)
	}
}
