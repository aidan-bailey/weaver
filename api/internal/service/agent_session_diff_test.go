package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// diffLoom answers Diff from raw or err and records what it was asked. The
// shared fake leaves Diff unfaked, so a test of another feature never takes an
// empty body for a patch.
type diffLoom struct {
	*asFakeLoom
	raw   json.RawMessage
	err   error
	asked []int64
	modes []string
}

func (d *diffLoom) Diff(_ context.Context, id int64, against string) (json.RawMessage, error) {
	d.asked = append(d.asked, id)
	d.modes = append(d.modes, against)
	return d.raw, d.err
}

// diffEnv is an env with a running agent session whose loom answers Diff.
func diffEnv(t *testing.T) (*asEnv, *diffLoom) {
	t.Helper()
	e := newASEnv(t)
	fake := &diffLoom{asFakeLoom: e.loom}
	e.svc = NewAgentSessionService(e.deps(fake))
	e.start(t)
	return e, fake
}

// assertSessionLive says the diff read left the session row open and loom's
// session unkilled: a 404 or an unreadable body from the diff route says
// nothing about whether the session is gone.
func assertSessionLive(t *testing.T, e *asEnv) {
	t.Helper()
	for _, row := range e.sessions.rows {
		if row.EndedAt != nil {
			t.Errorf("the row was ended at %v", row.EndedAt)
		}
	}
	if len(e.loom.killed) != 0 {
		t.Errorf("loom was told to kill %v", e.loom.killed)
	}
}

func TestAgentDiff_ViewerReadsLoomsJSONUnchanged(t *testing.T) {
	e, fake := diffEnv(t)
	fake.raw = json.RawMessage(`{"base":"6aebaa2","files":[{"path":"a.go"}]}`)

	for _, role := range []string{model.ProjectRoleViewer, model.ProjectRoleMember, model.ProjectRoleAdmin, model.ProjectRoleOwner} {
		got, err := e.svc.Diff(context.Background(), e.user(role), "PROJ", 23, "head")
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if string(got) != string(fake.raw) {
			t.Errorf("%s: body = %s, want loom's unchanged", role, got)
		}
	}
	if len(fake.asked) != 4 || fake.asked[0] != 7001 || fake.modes[0] != "head" {
		t.Errorf("loom was asked for %v with %v, want session 7001 and head each time", fake.asked, fake.modes)
	}
	assertSessionLive(t, e)
}

func TestAgentDiff_NonMemberIsRefusedBeforeLoomIsAsked(t *testing.T) {
	e, fake := diffEnv(t)

	_, err := e.svc.Diff(context.Background(), e.user(""), "PROJ", 23, "")
	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("non-member: %v, want ErrNotFound as the turns read refuses them", err)
	}
	if len(fake.asked) != 0 {
		t.Errorf("loom was asked %d times for a caller who may not read", len(fake.asked))
	}
}

func TestAgentDiff_BadAgainstIsRefusedBeforeLoomIsAsked(t *testing.T) {
	e, fake := diffEnv(t)

	_, err := e.svc.Diff(context.Background(), e.user(model.ProjectRoleViewer), "PROJ", 23, "tip")
	if !errors.Is(err, model.ErrValidation) || asKey(err) != "agent_diff_against_invalid" {
		t.Fatalf("against=tip: %v", err)
	}
	if len(fake.asked) != 0 {
		t.Errorf("loom was asked %d times", len(fake.asked))
	}
}

func TestAgentDiff_LoomAnswersLeaveTheSessionLive(t *testing.T) {
	rejected := &loom.RejectedError{Status: 409, Message: "the worktree is gone"}
	tests := []struct {
		name     string
		err      error
		sentinel error
		key      string
		contains string
	}{
		{"a loom without the route", loom.ErrNotFound, model.ErrNotFound, "agent_diff_unavailable", ""},
		{"a body that is not JSON", fmt.Errorf("%w: GET /sessions/7001/diff", loom.ErrInvalidBody), model.ErrUnavailable, "agent_diff_unreadable", "it may be too large"},
		{"a refusal", rejected, model.ErrValidation, "loom_rejected", rejected.Message},
		{"an unreachable loom", loom.ErrUnreachable, model.ErrUnavailable, "loom_unreachable", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e, fake := diffEnv(t)
			fake.err = tc.err

			_, err := e.svc.Diff(context.Background(), e.user(model.ProjectRoleViewer), "PROJ", 23, "")
			if err == nil || asKey(err) != tc.key {
				t.Fatalf("err = %v (key %q), want key %q", err, asKey(err), tc.key)
			}
			if tc.key != "loom_rejected" && !errors.Is(err, tc.sentinel) {
				t.Errorf("err = %v, want %v", err, tc.sentinel)
			}
			if tc.contains != "" && !strings.Contains(err.Error(), tc.contains) {
				t.Errorf("message %q lacks %q", err.Error(), tc.contains)
			}
			assertSessionLive(t, e)
		})
	}
}
