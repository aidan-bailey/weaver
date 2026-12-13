package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// fakeActivity is an ActivityRecorder that keeps what it is given, with the
// context of each call. It is safe for concurrent use: services record from
// goroutines.
type fakeActivity struct {
	mu      sync.Mutex
	entries []model.ServerLogEntry
	ctxs    []context.Context
}

func (f *fakeActivity) Record(ctx context.Context, e model.ServerLogEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	f.ctxs = append(f.ctxs, ctx)
}

// all returns a copy of the entries recorded so far, oldest first.
func (f *fakeActivity) all() []model.ServerLogEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.ServerLogEntry(nil), f.entries...)
}

// named returns the entries recorded under name, oldest first.
func (f *fakeActivity) named(name string) []model.ServerLogEntry {
	var out []model.ServerLogEntry
	for _, e := range f.all() {
		if e.Name == name {
			out = append(out, e)
		}
	}
	return out
}

// only returns the one entry recorded under name, failing when there is not
// exactly one.
func (f *fakeActivity) only(t *testing.T, name string) model.ServerLogEntry {
	t.Helper()
	got := f.named(name)
	if len(got) != 1 {
		t.Fatalf("entries named %q = %d, want 1 (all: %+v)", name, len(got), f.all())
	}
	return got[0]
}

func (f *fakeActivity) ctxOf(i int) context.Context {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ctxs[i]
}

func TestRecordActivity_NilRecorderIsSafe(t *testing.T) {
	recordActivity(context.Background(), nil, actionEntry("x", model.ServerLogTriggerTransition))

	act := &fakeActivity{}
	recordActivity(context.Background(), act, actionEntry("x", model.ServerLogTriggerTransition))
	e := act.only(t, "x")
	if e.Kind != model.ServerLogKindAction || e.Trigger != model.ServerLogTriggerTransition ||
		e.Outcome != model.ServerLogOutcomeOK || e.ActorType != model.ServerLogActorSystem {
		t.Fatalf("entry = %+v", e)
	}
}

func TestWithOutcome_KeyedError(t *testing.T) {
	e := withOutcome(actionEntry("x", ""), model.NewKeyedError(model.ErrValidation, "agent_session_active", "a session is active", nil))
	if e.Outcome != model.ServerLogOutcomeError || e.ErrorKey != "agent_session_active" {
		t.Fatalf("keyed: outcome %q key %q", e.Outcome, e.ErrorKey)
	}
	e = withOutcome(actionEntry("x", ""), context.DeadlineExceeded)
	if e.Outcome != model.ServerLogOutcomeError || e.ErrorKey != "" {
		t.Fatalf("unkeyed: outcome %q key %q", e.Outcome, e.ErrorKey)
	}
	e = withOutcome(e, nil)
	if e.Outcome != model.ServerLogOutcomeOK || e.ErrorKey != "" {
		t.Fatalf("nil: outcome %q key %q", e.Outcome, e.ErrorKey)
	}
}

func TestActorFromInfo(t *testing.T) {
	uid, kid := uuid.New(), uuid.New()
	base := actionEntry("x", "")

	if e := actorFromInfo(base, nil); e.ActorType != model.ServerLogActorSystem || e.UserID != nil {
		t.Fatalf("nil info: %+v", e)
	}
	e := actorFromInfo(base, &model.AuthInfo{UserID: uid, Email: "ada@example.test"})
	if e.ActorType != model.ServerLogActorUser || e.UserID == nil || *e.UserID != uid || e.UserEmail != "ada@example.test" ||
		e.KeyType != "" || e.KeyID != nil {
		t.Fatalf("user: %+v", e)
	}
	e = actorFromInfo(base, &model.AuthInfo{UserID: uid, KeyType: model.KeyTypeUser, KeyID: kid, KeyName: "ci"})
	if e.ActorType != model.ServerLogActorAPIKey || e.KeyType != model.KeyTypeUser || e.KeyID == nil || *e.KeyID != kid || e.KeyName != "ci" {
		t.Fatalf("user key: %+v", e)
	}
	e = actorFromInfo(base, &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyID: kid, KeyName: "bot"})
	if e.ActorType != model.ServerLogActorSystemKey || e.UserID != nil || e.KeyID == nil || e.KeyName != "bot" {
		t.Fatalf("system key: %+v", e)
	}
}

// assertEntryHasNoText fails when e, as stored, holds secret anywhere or has a
// reason_params key: an entry never carries an error's params.
func assertEntryHasNoText(t *testing.T, e model.ServerLogEntry, secret string) {
	t.Helper()
	raw, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("entry holds %q: %s", secret, raw)
	}
	if strings.Contains(string(raw), "reason_params") {
		t.Fatalf("entry has reason_params: %s", raw)
	}
}
