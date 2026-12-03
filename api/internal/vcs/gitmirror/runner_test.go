package gitmirror

import (
	"context"
	"errors"
	"testing"
)

func TestRunner_RejectsUnlistedSubcommands(t *testing.T) {
	// A git path that does not exist proves no process is started: the
	// allow-list refuses before exec.
	r := runner{gitPath: "/nonexistent/git"}
	for _, sub := range []string{"push", "send-pack", "clone", "remote", "gc", "update-ref", ""} {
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
	for _, sub := range []string{"init", "config", "fetch", "ls-remote", "symbolic-ref", "for-each-ref", "rev-parse", "count-objects"} {
		if !allowedSubcommands[sub] {
			t.Errorf("%q not allowed", sub)
		}
	}
	if len(allowedSubcommands) != 8 {
		t.Errorf("allow-list has %d entries, want exactly 8", len(allowedSubcommands))
	}
}
