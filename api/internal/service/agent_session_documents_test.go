package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	docSpec = "docs/superpowers/specs/a-design.md"
	docPlan = "docs/superpowers/plans/a.md"
	stamp1  = "2026-12-13T10:00:00Z"
	stamp2  = "2026-12-13T11:00:00Z"
)

// flowJSON is one loom flow, with the stamp it was last updated at.
func flowJSON(plan, spec, title, stage, updated string) string {
	return fmt.Sprintf(`{"plan":%q,"spec":%q,"title":%q,"stage":%q,"updated":%q}`, plan, spec, title, stage, updated)
}

func flowsRaw(flows ...string) string {
	return `{"id":1,"flows":[` + strings.Join(flows, ",") + `]}`
}

func TestSessionDocuments(t *testing.T) {
	const spec, plan = docSpec, docPlan
	cases := []struct {
		name, raw string
		want      []sessionDocument
	}{
		{"design stage", `{"flows":[{"plan":"` + spec + `","spec":"` + spec + `","title":"A","stage":"design","updated":"t1"}]}`,
			[]sessionDocument{{Kind: "design", Path: spec, Title: "A", FlowPlan: spec, Doc: "spec", Updated: "t1"}}},
		{"plan with spec", `{"flows":[{"plan":"` + plan + `","spec":"` + spec + `","title":"A","stage":"draft","updated":"t2"}]}`,
			[]sessionDocument{
				{Kind: "design", Path: spec, Title: "A", FlowPlan: plan, Doc: "spec", Updated: "t2"},
				{Kind: "plan", Path: plan, Title: "A", FlowPlan: plan, Doc: "plan", Updated: "t2"}}},
		{"plan without spec", `{"flows":[{"plan":"` + plan + `","spec":"","stage":"run","updated":"t3"}]}`,
			[]sessionDocument{{Kind: "plan", Path: plan, FlowPlan: plan, Doc: "plan", Updated: "t3"}}},
		{"a spec shared by two flows is one design, the first flow's",
			`{"flows":[{"plan":"p1.md","spec":"` + spec + `","title":"One","stage":"run","updated":"u1"},` +
				`{"plan":"p2.md","spec":"` + spec + `","title":"Two","stage":"run","updated":"u2"}]}`,
			[]sessionDocument{
				{Kind: "design", Path: spec, Title: "One", FlowPlan: "p1.md", Doc: "spec", Updated: "u1"},
				{Kind: "plan", Path: "p1.md", Title: "One", FlowPlan: "p1.md", Doc: "plan", Updated: "u1"},
				{Kind: "plan", Path: "p2.md", Title: "Two", FlowPlan: "p2.md", Doc: "plan", Updated: "u2"}}},
		{"an unreadable flow is skipped", `{"flows":[{"plan":"x.json","spec":"","stage":"run","unreadable":"torn"}]}`, nil},
		{"a bad entry between two good ones drops only itself",
			`{"flows":[{"plan":"p1.md","spec":"","stage":"run","updated":"u1"},null,"x",7,{"plan":5,"spec":"s.md"},{"plan":"p2.md","spec":"","stage":"run","updated":"u2"}]}`,
			[]sessionDocument{
				{Kind: "plan", Path: "p1.md", FlowPlan: "p1.md", Doc: "plan", Updated: "u1"},
				{Kind: "plan", Path: "p2.md", FlowPlan: "p2.md", Doc: "plan", Updated: "u2"}}},
		{"flows null", `{"flows":null}`, nil},
		{"no flows", `{"id":1}`, nil},
		{"flows a string", `{"flows":"soon"}`, nil},
		{"flows an object", `{"flows":{"plan":"p"}}`, nil},
		{"not JSON", `{"flows":[`, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := sessionDocuments(json.RawMessage(c.raw))
			if len(got) == 0 && len(c.want) == 0 {
				return
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("sessionDocuments = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestDocumentKey_EscapesThePath(t *testing.T) {
	row := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	got := documentKey(row, "design", "docs/a b/é#1%-design.md")
	want := "loom-archives/11111111-1111-1111-1111-111111111111/documents/design/" + url.PathEscape("docs/a b/é#1%-design.md") + ".json"
	if got != want {
		t.Errorf("documentKey = %q, want %q", got, want)
	}
	if got == documentKey(row, "design", "docs/a b/é#1%-design2.md") || got == documentKey(row, "plan", "docs/a b/é#1%-design.md") {
		t.Error("different documents share a key")
	}
	if strings.Contains(strings.TrimPrefix(got, "loom-archives/11111111-1111-1111-1111-111111111111/documents/design/"), "/") {
		t.Errorf("the path's slashes were not escaped in %q", got)
	}
}

// docEnv is an env with one active session row (loom id 1) that reports a
// design stage flow, and the deadline a run copies until.
func docEnv(t *testing.T) (*asEnv, *model.LoomSession, time.Time) {
	t.Helper()
	e := newASEnv(t)
	row := e.seedRow(i64(1), e.now)
	return e, row, e.now.Add(time.Hour)
}

func designFlows(updated string) json.RawMessage {
	return json.RawMessage(flowsRaw(flowJSON(docSpec, docSpec, "A", "design", updated)))
}

func TestCopyDocuments_StoresANewDocument(t *testing.T) {
	e, row, deadline := docEnv(t)
	body := `{"text":"# Design","cut":true}`
	e.loom.docs[docSpec+"|spec"] = body
	if !e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false) {
		t.Fatal("copyDocuments reported loom unreachable")
	}
	if len(e.docs.rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(e.docs.rows))
	}
	d := e.docs.rows[0]
	key := documentKey(row.ID, "design", docSpec)
	if d.LoomSessionRowID != row.ID || d.Kind != "design" || d.Path != docSpec || d.Title != "A" || d.FlowPlan != docSpec || !d.Cut || d.StorageKey != key {
		t.Errorf("row = %+v", d)
	}
	if d.Bytes != int64(len(body)) {
		t.Errorf("Bytes = %d, want %d", d.Bytes, len(body))
	}
	want, _ := time.Parse(time.RFC3339, stamp1)
	if d.LoomUpdatedAt == nil || !d.LoomUpdatedAt.Equal(want) {
		t.Errorf("LoomUpdatedAt = %v, want %v", d.LoomUpdatedAt, want)
	}
	if string(e.store.objs[key]) != body || e.store.types[key] != "application/json" {
		t.Errorf("object = %q (%s)", e.store.objs[key], e.store.types[key])
	}
}

func TestCopyDocuments_ABodyWithoutTheFlagIsNotCut(t *testing.T) {
	e, row, deadline := docEnv(t)
	e.loom.docs[docSpec+"|spec"] = `["not an object"]`
	e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false)
	if len(e.docs.rows) != 1 || e.docs.rows[0].Cut {
		t.Errorf("rows = %+v", e.docs.rows)
	}
}

func TestCopyDocuments_ReplacesAChangedOneAndSkipsAnUnchangedOne(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	key := documentKey(row.ID, "design", docSpec)
	e.loom.docs[docSpec+"|spec"] = `{"text":"one"}`
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 1 {
		t.Fatalf("calls after the first copy = %d, want 1", len(e.loom.docCalls))
	}
	id := e.docs.rows[0].ID
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 1 {
		t.Fatalf("an unchanged document was asked for again: %d calls", len(e.loom.docCalls))
	}
	e.loom.docs[docSpec+"|spec"] = `{"text":"two"}`
	e.svc.copyDocuments(ctx, row, designFlows(stamp2), deadline, false)
	if len(e.loom.docCalls) != 2 {
		t.Fatalf("calls after the change = %d, want 2", len(e.loom.docCalls))
	}
	if len(e.docs.rows) != 1 || e.docs.rows[0].ID != id {
		t.Errorf("rows = %+v, want the same one", e.docs.rows)
	}
	if string(e.store.objs[key]) != `{"text":"two"}` {
		t.Errorf("object = %q", e.store.objs[key])
	}
}

// Postgres rounds a timestamp to the microsecond, so the stamp is truncated
// before it is stored: what comes back then equals what was sent, and a run
// that sees the same stamp again finds nothing changed.
func TestCopyDocuments_NanosecondStampIsStoredToTheMicrosecondAndUnchangedAfterwards(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	const reported = "2026-12-13T10:00:00.123456789Z"
	e.loom.docs[docSpec+"|spec"] = `{}`
	e.svc.copyDocuments(ctx, row, designFlows(reported), deadline, false)
	if len(e.docs.rows) != 1 || e.docs.rows[0].LoomUpdatedAt == nil {
		t.Fatalf("rows = %+v", e.docs.rows)
	}
	if got := e.docs.rows[0].LoomUpdatedAt; got.Nanosecond()%1000 != 0 || got.Nanosecond() != 123456000 {
		t.Errorf("stored LoomUpdatedAt has nanoseconds %d, want 123456000", got.Nanosecond())
	}
	e.svc.copyDocuments(ctx, row, designFlows(reported), deadline, false)
	if len(e.loom.docCalls) != 1 {
		t.Errorf("calls = %v, want one: the stored stamp must read as unchanged", e.loom.docCalls)
	}
}

func TestCopyDocuments_AnUnparseableStampIsUnchangedOnceStored(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docs[docSpec+"|spec"] = `{}`
	e.svc.copyDocuments(ctx, row, designFlows("soon"), deadline, false)
	e.svc.copyDocuments(ctx, row, designFlows("later"), deadline, false)
	if len(e.loom.docCalls) != 1 || len(e.docs.rows) != 1 || e.docs.rows[0].LoomUpdatedAt != nil {
		t.Errorf("calls = %v, rows = %+v", e.loom.docCalls, e.docs.rows)
	}
}

func TestCopyDocuments_AStoredRowWithoutAStampIsReplacedByAStampedOne(t *testing.T) {
	e, row, deadline := docEnv(t)
	e.docs.rows = []model.LoomSessionDocument{{ID: uuid.New(), LoomSessionRowID: row.ID, Kind: "design", Path: docSpec}}
	e.loom.docs[docSpec+"|spec"] = `{}`
	e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 1 || e.docs.rows[0].LoomUpdatedAt == nil {
		t.Errorf("calls = %v, rows = %+v", e.loom.docCalls, e.docs.rows)
	}
}

func TestCopyDocuments_KeepsADocumentLoomNoLongerReports(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docs[docSpec+"|spec"] = `{"text":"kept"}`
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if !e.svc.copyDocuments(ctx, row, json.RawMessage(`{"flows":null}`), deadline, false) {
		t.Fatal("copyDocuments reported loom unreachable")
	}
	if len(e.docs.rows) != 1 || string(e.store.objs[documentKey(row.ID, "design", docSpec)]) != `{"text":"kept"}` {
		t.Errorf("rows = %+v, objects = %v", e.docs.rows, e.store.objs)
	}
}

func TestCopyDocuments_ARefusalIsRememberedUntilTheDocumentChanges(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docErrs[docPlan+"|spec"] = &loom.RejectedError{Status: 409, Message: "no spec"}
	e.loom.docs[docPlan+"|plan"] = `{"text":"plan"}`
	flows := func(updated string) json.RawMessage {
		return json.RawMessage(flowsRaw(flowJSON(docPlan, docSpec, "A", "run", updated)))
	}
	asked := func() int {
		n := 0
		for _, c := range e.loom.docCalls {
			if c == docPlan+"|spec" {
				n++
			}
		}
		return n
	}
	e.svc.copyDocuments(ctx, row, flows(stamp1), deadline, false)
	if asked() != 1 || len(e.docs.rows) != 1 || e.docs.rows[0].Kind != "plan" {
		t.Fatalf("run 1: asked %d, rows %+v", asked(), e.docs.rows)
	}
	e.svc.copyDocuments(ctx, row, flows(stamp1), deadline, false)
	if asked() != 1 {
		t.Errorf("run 2 asked again: %d", asked())
	}
	e.svc.copyDocuments(ctx, row, flows(stamp2), deadline, false)
	if asked() != 2 {
		t.Errorf("a changed document was not asked again: %d", asked())
	}
}

func TestCopyDocuments_ARememberedRefusalIsReadAgainAfterTheTTL(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docErrs[docSpec+"|spec"] = &loom.RejectedError{Status: 409, Message: "the session is Loading"}
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 1 {
		t.Fatalf("a refusal within the TTL was asked again: %d calls", len(e.loom.docCalls))
	}
	e.now = e.now.Add(agentDocumentRefusalTTL)
	delete(e.loom.docErrs, docSpec+"|spec")
	e.loom.docs[docSpec+"|spec"] = `{"text":"now readable"}`
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 2 || len(e.docs.rows) != 1 {
		t.Errorf("after the TTL: calls = %v, rows = %+v", e.loom.docCalls, e.docs.rows)
	}
}

func TestCopyDocuments_ForceReadsARememberedRefusalAndRemembersANewOne(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docErrs[docSpec+"|spec"] = &loom.RejectedError{Status: 409, Message: "the session is Loading"}
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, true)
	if len(e.loom.docCalls) != 2 {
		t.Fatalf("a forced run did not ask again: %d calls", len(e.loom.docCalls))
	}
	// The refusal met under force is remembered for the runs that follow.
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 2 {
		t.Errorf("a refusal met under force was not remembered: %d calls", len(e.loom.docCalls))
	}
}

func TestCopyDocuments_AnInvalidBodyIsRemembered(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docErrs[docSpec+"|spec"] = loom.ErrInvalidBody
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 1 || len(e.docs.rows) != 0 {
		t.Errorf("calls = %v, rows = %+v", e.loom.docCalls, e.docs.rows)
	}
}

func TestCopyDocuments_A404IsRetriedNextRun(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docErrs[docSpec+"|spec"] = loom.ErrNotFound
	if !e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false) || !e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false) {
		t.Fatal("a 404 reported loom unreachable")
	}
	if len(e.loom.docCalls) != 2 {
		t.Errorf("calls = %v, want 2", e.loom.docCalls)
	}
}

func TestCopyDocuments_AnUnreachableOrRefusingLoomStopsAndReportsFalse(t *testing.T) {
	for _, loomErr := range []error{loom.ErrUnreachable, loom.ErrUnauthorized} {
		t.Run(loomErr.Error(), func(t *testing.T) {
			e, row, deadline := docEnv(t)
			ctx := context.Background()
			raw := json.RawMessage(flowsRaw(flowJSON(docPlan, docSpec, "A", "run", stamp1)))
			e.loom.docErrs[docPlan+"|spec"] = loomErr
			e.loom.docs[docPlan+"|plan"] = `{}`
			if e.svc.copyDocuments(ctx, row, raw, deadline, false) {
				t.Fatal("copyDocuments reported true for an unreachable loom")
			}
			if !reflect.DeepEqual(e.loom.docCalls, []string{docPlan + "|spec"}) {
				t.Fatalf("calls = %v, want only the design", e.loom.docCalls)
			}
			delete(e.loom.docErrs, docPlan+"|spec")
			e.loom.docs[docPlan+"|spec"] = `{}`
			e.svc.copyDocuments(ctx, row, raw, deadline, false)
			if len(e.loom.docCalls) != 3 || len(e.docs.rows) != 2 {
				t.Errorf("after loom came back: calls = %v, rows = %d", e.loom.docCalls, len(e.docs.rows))
			}
		})
	}
}

func TestCopyDocuments_AStorageFailureIsRetried(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	key := documentKey(row.ID, "design", docSpec)
	e.loom.docs[docSpec+"|spec"] = `{}`
	e.store.putErr = func(k string) error {
		if k == key {
			return errors.New("disk full")
		}
		return nil
	}
	if !e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false) {
		t.Fatal("a storage failure reported loom unreachable")
	}
	if len(e.docs.rows) != 0 {
		t.Fatalf("rows = %+v, want none", e.docs.rows)
	}
	e.store.putErr = nil
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 2 || len(e.docs.rows) != 1 {
		t.Errorf("calls = %v, rows = %d", e.loom.docCalls, len(e.docs.rows))
	}
}

func TestCopyDocuments_ADatabaseFailureIsRetried(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	e.loom.docs[docSpec+"|spec"] = `{}`
	e.docs.upsertErr = errors.New("database down")
	if !e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false) {
		t.Fatal("a database failure reported loom unreachable")
	}
	e.docs.upsertErr = nil
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	if len(e.loom.docCalls) != 2 || len(e.docs.rows) != 1 {
		t.Errorf("calls = %v, rows = %d", e.loom.docCalls, len(e.docs.rows))
	}
}

// secretFlows is a flow past the design stage whose paths and title hold a
// secret, so its design and its plan are both copied.
func secretFlows(updated string) json.RawMessage {
	return json.RawMessage(flowsRaw(flowJSON("docs/SECRET-plan.md", "docs/SECRET-design.md", "SECRET title", "run", updated)))
}

// Each stored copy records one session.document_copied entry with the
// document's kind, size and cut flag, never its title, path or body. A close's
// copy is on behalf of who asked for the close.
func TestCopyDocuments_RecordsEachStoredCopy(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	act := &fakeActivity{}
	e.svc.log = act
	starter, closer := uuid.New(), uuid.New()
	row.StartedBy = &starter
	design, plan := `{"text":"SECRET design","cut":true}`, `{"text":"SECRET plan"}`
	e.loom.docs["docs/SECRET-plan.md|spec"] = design
	e.loom.docs["docs/SECRET-plan.md|plan"] = plan

	e.svc.copyDocuments(ctx, row, secretFlows(stamp1), deadline, false)
	got := act.named("session.document_copied")
	if len(got) != 2 {
		t.Fatalf("entries = %+v, want one per document", act.all())
	}
	for i, want := range []struct {
		kind  string
		bytes int64
		cut   bool
	}{{"design", int64(len(design)), true}, {"plan", int64(len(plan)), false}} {
		g := got[i]
		if g.Outcome != model.ServerLogOutcomeOK || g.Trigger != model.ServerLogTriggerSchedule ||
			g.SessionID == nil || *g.SessionID != row.ID || g.WorkItemID == nil || *g.WorkItemID != row.WorkItemID ||
			g.UserID == nil || *g.UserID != starter {
			t.Errorf("entry %d = %+v", i, g)
		}
		if g.Metadata["kind"] != want.kind || g.Metadata["bytes"] != want.bytes || g.Metadata["cut"] != want.cut || len(g.Metadata) != 3 {
			t.Errorf("entry %d metadata = %v, want kind %s, bytes %d, cut %v", i, g.Metadata, want.kind, want.bytes, want.cut)
		}
		assertEntryHasNoText(t, g, "SECRET")
	}

	// Nothing changed: nothing is copied, and nothing recorded.
	e.svc.copyDocuments(ctx, row, secretFlows(stamp1), deadline, false)
	if n := len(act.named("session.document_copied")); n != 2 {
		t.Fatalf("entries = %d after a run that copied nothing, want 2", n)
	}

	row.CloseRequestedBy = &closer
	e.svc.copyDocuments(ctx, row, secretFlows(stamp2), deadline, true)
	got = act.named("session.document_copied")
	if len(got) != 4 || got[2].UserID == nil || *got[2].UserID != closer {
		t.Fatalf("entries after the close's copy = %+v", got)
	}
}

// A storage or database failure records the copy as failed, with no message.
func TestCopyDocuments_RecordsAFailedCopy(t *testing.T) {
	for name, fail := range map[string]func(e *asEnv){
		"storage":  func(e *asEnv) { e.store.putErr = func(string) error { return errors.New("SECRET disk full") } },
		"database": func(e *asEnv) { e.docs.upsertErr = errors.New("SECRET database down") },
	} {
		t.Run(name, func(t *testing.T) {
			e, row, deadline := docEnv(t)
			act := &fakeActivity{}
			e.svc.log = act
			e.loom.docs[docSpec+"|spec"] = `{}`
			fail(e)
			e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false)
			g := act.only(t, "session.document_copied")
			if g.Outcome != model.ServerLogOutcomeError || g.ErrorKey != agentDocumentCopyFailed || g.Metadata["kind"] != "design" {
				t.Fatalf("entry = %+v", g)
			}
			assertEntryHasNoText(t, g, "SECRET")
		})
	}
}

// A document loom refuses, or one an earlier refusal skips, is not a copy and
// records nothing.
func TestCopyDocuments_ALoomRefusalRecordsNothing(t *testing.T) {
	e, row, deadline := docEnv(t)
	ctx := context.Background()
	act := &fakeActivity{}
	e.svc.log = act
	e.loom.docErrs[docSpec+"|spec"] = &loom.RejectedError{Status: 409, Message: "the session is Loading"}
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
	e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false) // skipped
	if got := act.all(); len(got) != 0 {
		t.Fatalf("entries = %+v, want none", got)
	}
}

func TestCopyDocuments_AListFailureCopiesNothing(t *testing.T) {
	e, row, deadline := docEnv(t)
	e.docs.listErr = errors.New("database down")
	e.loom.docs[docSpec+"|spec"] = `{}`
	if !e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false) {
		t.Fatal("a database failure reported loom unreachable")
	}
	if len(e.loom.docCalls) != 0 {
		t.Errorf("calls = %v, want none", e.loom.docCalls)
	}
}

func TestCopyDocuments_StopsAtTheDeadline(t *testing.T) {
	e, row, _ := docEnv(t)
	e.loom.docs[docSpec+"|spec"] = `{}`
	if !e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), e.now, false) {
		t.Fatal("the deadline reported loom unreachable")
	}
	if len(e.loom.docCalls) != 0 {
		t.Errorf("calls = %v, want none", e.loom.docCalls)
	}
}

func TestCopyDocuments_WithoutStorageDoesNothing(t *testing.T) {
	e, row, deadline := docEnv(t)
	d := e.deps(e.loom)
	d.Storage, d.Documents = nil, nil
	svc := NewAgentSessionService(d)
	if !svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false) || len(e.loom.docCalls) != 0 {
		t.Errorf("calls = %v", e.loom.docCalls)
	}
}

func TestCopyDocuments_WithoutALoomIDDoesNothing(t *testing.T) {
	e, _, deadline := docEnv(t)
	row := e.seedRow(nil, e.now)
	if !e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false) || len(e.loom.docCalls) != 0 {
		t.Errorf("calls = %v", e.loom.docCalls)
	}
}

func TestCopyDocuments_MalformedFlowsCopyNothing(t *testing.T) {
	e, row, deadline := docEnv(t)
	if !e.svc.copyDocuments(context.Background(), row, json.RawMessage(`{"flows":"soon"}`), deadline, false) || len(e.loom.docCalls) != 0 {
		t.Errorf("calls = %v", e.loom.docCalls)
	}
}

func TestCopyDocuments_NeverWritesTheSessionRow(t *testing.T) {
	e, row, deadline := docEnv(t)
	e.loom.docs[docSpec+"|spec"] = `{}`
	before := *e.sessions.rows[row.ID]
	e.svc.copyDocuments(context.Background(), row, designFlows(stamp1), deadline, false)
	if !reflect.DeepEqual(before, *e.sessions.rows[row.ID]) {
		t.Errorf("the row changed: %+v -> %+v", before, *e.sessions.rows[row.ID])
	}
}

// The service's only state shared between the worker task and a close is the
// docSkips; the fakes of the other collaborators are not goroutine-safe, so
// the race is exercised on it directly.
func TestCopyDocuments_ConcurrentRunsAreSafe(t *testing.T) {
	skips := newDocSkips()
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	rows := []uuid.UUID{uuid.New(), uuid.New()}
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				row := rows[i%2]
				path := fmt.Sprintf("p%d.md", i%5)
				skips.remember(row, "design", path, "u", at)
				_ = skips.skip(row, "design", path, "u", at)
				skips.keep(map[uuid.UUID]bool{rows[0]: true})
				skips.forget(row, "design", path)
			}
		}()
	}
	wg.Wait()
}

func TestDocSkips(t *testing.T) {
	skips := newDocSkips()
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	a, b := uuid.New(), uuid.New()
	skips.remember(a, "design", "x.md", "u1", at)
	skips.remember(b, "plan", "y.md", "u1", at)
	if !skips.skip(a, "design", "x.md", "u1", at) || skips.skip(a, "design", "x.md", "u2", at) || skips.skip(a, "plan", "x.md", "u1", at) {
		t.Error("skip must match the row, kind, path and stamp")
	}
	skips.keep(map[uuid.UUID]bool{a: true})
	if !skips.skip(a, "design", "x.md", "u1", at) || skips.skip(b, "plan", "y.md", "u1", at) {
		t.Error("keep must drop only the rows outside the set")
	}
	skips.forget(a, "design", "x.md")
	if skips.skip(a, "design", "x.md", "u1", at) {
		t.Error("forget did not forget")
	}
}

func TestDocSkips_ARefusalLapsesAfterTheTTL(t *testing.T) {
	skips := newDocSkips()
	at := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	row := uuid.New()
	skips.remember(row, "design", "x.md", "u1", at)
	if !skips.skip(row, "design", "x.md", "u1", at.Add(agentDocumentRefusalTTL-time.Nanosecond)) {
		t.Error("a refusal just inside the TTL must still be remembered")
	}
	if skips.skip(row, "design", "x.md", "u1", at.Add(agentDocumentRefusalTTL)) {
		t.Error("a refusal at the TTL must be asked again")
	}
}

func TestSyncDocuments_CopiesEveryActiveSession(t *testing.T) {
	e := newASEnv(t)
	ctx := context.Background()
	r1 := e.seedRow(i64(1), e.now.Add(-3*time.Hour))
	r2 := e.seedRow(i64(2), e.now.Add(-2*time.Hour))
	idless := e.seedRow(nil, e.now.Add(-time.Hour))
	e.loom.raw[1] = flowsRaw(flowJSON(docSpec, docSpec, "A", "design", stamp1))
	e.loom.raw[2] = flowsRaw(flowJSON(docPlan, "", "B", "run", stamp1))
	e.loom.docs[docSpec+"|spec"] = `{"text":"a"}`
	e.loom.docs[docPlan+"|plan"] = `{"text":"b"}`
	if err := e.svc.SyncDocuments(ctx); err != nil {
		t.Fatal(err)
	}
	got := map[uuid.UUID]string{}
	for _, d := range e.docs.rows {
		got[d.LoomSessionRowID] = d.Kind
	}
	if len(e.docs.rows) != 2 || got[r1.ID] != "design" || got[r2.ID] != "plan" {
		t.Errorf("rows = %+v", e.docs.rows)
	}
	if _, ok := got[idless.ID]; ok || e.loom.sessionCalls != 2 {
		t.Errorf("the row without a loom id was read: sessionCalls = %d", e.loom.sessionCalls)
	}
}

func TestSyncDocuments_SkipsASessionLoomNoLongerHas(t *testing.T) {
	e := newASEnv(t)
	gone := e.seedRow(i64(1), e.now.Add(-2*time.Hour))
	e.seedRow(i64(2), e.now.Add(-time.Hour))
	e.loom.sessionErr[1] = loom.ErrNotFound
	e.loom.raw[2] = flowsRaw(flowJSON(docSpec, docSpec, "A", "design", stamp1))
	e.loom.docs[docSpec+"|spec"] = `{}`
	if err := e.svc.SyncDocuments(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.sessions.rows[gone.ID].EndedAt != nil {
		t.Error("the row of a session loom no longer has was ended")
	}
	if len(e.docs.rows) != 1 {
		t.Errorf("rows = %+v, want the other session's document", e.docs.rows)
	}
}

func TestSyncDocuments_StopsOnAnUnreachableLoom(t *testing.T) {
	e := newASEnv(t)
	r1 := e.seedRow(i64(1), e.now.Add(-2*time.Hour))
	r2 := e.seedRow(i64(2), e.now.Add(-time.Hour))
	e.loom.sessionErr[1] = loom.ErrUnreachable
	e.loom.raw[2] = flowsRaw(flowJSON(docSpec, docSpec, "A", "design", stamp1))
	e.loom.docs[docSpec+"|spec"] = `{}`
	if err := e.svc.SyncDocuments(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.loom.docCalls) != 0 || len(e.docs.rows) != 0 {
		t.Errorf("calls = %v, rows = %+v", e.loom.docCalls, e.docs.rows)
	}
	for _, r := range []*model.LoomSession{r1, r2} {
		if e.sessions.rows[r.ID].SyncError != nil {
			t.Errorf("row %v got a sync error", r.ID)
		}
	}
}

func TestSyncDocuments_StopsWhenADocumentCannotBeReached(t *testing.T) {
	e := newASEnv(t)
	e.seedRow(i64(1), e.now.Add(-2*time.Hour))
	e.seedRow(i64(2), e.now.Add(-time.Hour))
	e.loom.raw[1] = flowsRaw(flowJSON(docSpec, docSpec, "A", "design", stamp1))
	e.loom.raw[2] = flowsRaw(flowJSON(docPlan, "", "B", "run", stamp1))
	e.loom.docErrs[docSpec+"|spec"] = loom.ErrUnreachable
	if err := e.svc.SyncDocuments(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.loom.sessionCalls != 1 || len(e.loom.docCalls) != 1 {
		t.Errorf("sessionCalls = %d, docCalls = %v", e.loom.sessionCalls, e.loom.docCalls)
	}
}

func TestSyncDocuments_StopsAtItsBudget(t *testing.T) {
	e := newASEnv(t)
	e.seedRow(i64(1), e.now.Add(-2*time.Hour))
	e.seedRow(i64(2), e.now.Add(-time.Hour))
	e.loom.raw[1] = flowsRaw(flowJSON(docSpec, docSpec, "A", "design", stamp1))
	e.loom.raw[2] = flowsRaw(flowJSON(docPlan, "", "B", "run", stamp1))
	e.loom.docs[docSpec+"|spec"] = `{}`
	e.loom.docs[docPlan+"|plan"] = `{}`
	e.loom.onFlowDoc = func() { e.now = e.now.Add(agentDocumentsBudget + time.Second) }
	if err := e.svc.SyncDocuments(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.loom.sessionCalls != 1 || len(e.docs.rows) != 1 {
		t.Errorf("sessionCalls = %d, rows = %d; the second session should not be read", e.loom.sessionCalls, len(e.docs.rows))
	}
}

func TestSyncDocuments_ALoomErrorOtherThanNotFoundEndsTheRunQuietly(t *testing.T) {
	e := newASEnv(t)
	e.seedRow(i64(1), e.now)
	e.loom.sessionErr[1] = errors.New("boom")
	if err := e.svc.SyncDocuments(context.Background()); err != nil || e.loom.sessionCalls != 1 {
		t.Errorf("err = %v, sessionCalls = %d", err, e.loom.sessionCalls)
	}
}

func TestSyncDocuments_ForgetsRefusalsOfSessionsThatEnded(t *testing.T) {
	e := newASEnv(t)
	live := e.seedRow(i64(1), e.now.Add(-time.Hour))
	ended := uuid.New()
	e.svc.docSkips.remember(ended, "design", "x.md", "u", e.now)
	e.svc.docSkips.remember(live.ID, "design", "x.md", "u", e.now)
	if err := e.svc.SyncDocuments(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.svc.docSkips.skip(ended, "design", "x.md", "u", e.now) || !e.svc.docSkips.skip(live.ID, "design", "x.md", "u", e.now) {
		t.Error("SyncDocuments must keep the refusals of active rows only")
	}
}

func TestSyncDocuments_OffWithoutLoomOrStorage(t *testing.T) {
	e := newASEnv(t)
	e.seedRow(i64(1), e.now)
	e.loom.raw[1] = flowsRaw(flowJSON(docSpec, docSpec, "A", "design", stamp1))
	e.loom.docs[docSpec+"|spec"] = `{}`
	noLoom := e.deps(nil)
	noLoom.Loom = nil
	noStorage := e.deps(e.loom)
	noStorage.Storage = nil
	noDocuments := e.deps(e.loom)
	noDocuments.Documents = nil
	for name, d := range map[string]AgentSessionDeps{"loom": noLoom, "storage": noStorage, "documents": noDocuments} {
		if err := NewAgentSessionService(d).SyncDocuments(context.Background()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if e.loom.sessionCalls != 0 || len(e.loom.docCalls) != 0 || len(e.docs.rows) != 0 {
		t.Errorf("sessionCalls = %d, docCalls = %v", e.loom.sessionCalls, e.loom.docCalls)
	}
}

func TestCopyDocuments_ARowBeingCopiedIsSkippedByASecondCaller(t *testing.T) {
	e, row, deadline := docEnv(t)
	other := e.seedRow(i64(2), e.now)
	e.loom.docs[docSpec+"|spec"] = `{"text":"# Design"}`
	ctx := context.Background()

	var nested, nestedOther bool
	var reads int
	armed := true
	e.loom.onFlowDoc = func() {
		if !armed {
			return
		}
		armed = false
		before := len(e.loom.docCalls)
		nested = e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false)
		reads = len(e.loom.docCalls) - before
		nestedOther = e.svc.copyDocuments(ctx, other, designFlows(stamp1), deadline, false)
	}
	if !e.svc.copyDocuments(ctx, row, designFlows(stamp1), deadline, false) {
		t.Fatal("the outer call reported loom unreachable")
	}
	if !nested || reads != 0 {
		t.Errorf("nested call for the same row: result %v, loom reads %d; want true and none", nested, reads)
	}
	if !nestedOther {
		t.Error("nested call for another row reported loom unreachable")
	}
	// Reads: the other row's one, then the outer call's one.
	if len(e.loom.docCalls) != 2 {
		t.Errorf("docCalls = %v, want the outer call's read and the other row's", e.loom.docCalls)
	}
	if len(e.docs.rows) != 2 {
		t.Errorf("rows = %d, want one per row", len(e.docs.rows))
	}

	// The mark is released: a later call for the first row copies the changed document.
	e.loom.docs[docSpec+"|spec"] = `{"text":"# Design 2"}`
	before := len(e.loom.docCalls)
	if !e.svc.copyDocuments(ctx, row, designFlows(stamp2), deadline, false) {
		t.Fatal("later call reported loom unreachable")
	}
	if got := len(e.loom.docCalls) - before; got != 1 {
		t.Errorf("later call read %d documents, want 1", got)
	}
}
