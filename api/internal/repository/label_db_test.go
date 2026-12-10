package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.
// They cover the paths of label.go that no other test reaches.
//
// Coverage: the transaction bodies in label.go and label_reach.go (the rule
// lock, the clash check, the strips on unassign, unlink and move) need a real
// database, so `make test-api` skips them and its figure for this package
// understates what is tested. Only `make test-db` runs them, and CI does not.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// labelWorld holds the ids seedLabelWorld inserted.
type labelWorld struct {
	User           uuid.UUID
	N1, N2         uuid.UUID
	P1, P2, P3, P4 uuid.UUID // P1, P2 in N1; P3 in N2; P4 in no namespace
	P5             uuid.UUID // in N1, soft-deleted
	R1, R2, R3     uuid.UUID // all in N1; R1 assigned to P1, R2 unassigned, R3 soft-deleted and assigned to P1
	I1, I2, I3     uuid.UUID // the item of P1, P2, P3
	I4, I5         uuid.UUID // the item of P4, P5
}

func seedLabelWorld(t *testing.T, db *sql.DB) labelWorld {
	t.Helper()
	var w labelWorld
	insert := func(query string, args ...any) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := db.QueryRow(query, args...).Scan(&id); err != nil {
			t.Fatalf("seeding (%s): %v", query, err)
		}
		return id
	}
	w.User = insert(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`)
	namespace := func(slug string) uuid.UUID {
		return insert(`INSERT INTO namespaces (slug, display_name, created_by) VALUES ($1, $1, $2) RETURNING id`, slug, w.User)
	}
	w.N1, w.N2 = namespace("n1"), namespace("n2")
	project := func(key string, namespaceID *uuid.UUID, deleted bool) uuid.UUID {
		return insert(`INSERT INTO projects (name, key, namespace_id, deleted_at) VALUES ($1, $1, $2, CASE WHEN $3 THEN now() END) RETURNING id`,
			key, namespaceID, deleted)
	}
	w.P1, w.P2 = project("P1", &w.N1, false), project("P2", &w.N1, false)
	w.P3 = project("P3", &w.N2, false)
	w.P4 = project("P4", nil, false)
	w.P5 = project("P5", &w.N1, true)
	repo := func(name string, deleted bool) uuid.UUID {
		return insert(`INSERT INTO source_repositories (namespace_id, name, url, provider, created_by, deleted_at)
			VALUES ($1, $2, 'https://example.com/' || $2, 'generic', $3, CASE WHEN $4 THEN now() END) RETURNING id`,
			w.N1, name, w.User, deleted)
	}
	w.R1, w.R2, w.R3 = repo("r1", false), repo("r2", false), repo("r3", true)
	for _, r := range []uuid.UUID{w.R1, w.R3} {
		if _, err := db.Exec(`INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, w.P1, r); err != nil {
			t.Fatalf("assigning repository: %v", err)
		}
	}
	n := 0
	item := func(projectID uuid.UUID) uuid.UUID {
		n++
		return insert(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
			VALUES ($1, $2, $3, 'task', 'seed', $4) RETURNING id`, projectID, n, fmt.Sprintf("SEED-%d", n), w.User)
	}
	w.I1, w.I2, w.I3, w.I4, w.I5 = item(w.P1), item(w.P2), item(w.P3), item(w.P4), item(w.P5)
	return w
}

// label inserts a label of the given scope owned by ownerID (nil for global).
func (w labelWorld) label(t *testing.T, db *sql.DB, scope string, ownerID *uuid.UUID, name string) uuid.UUID {
	t.Helper()
	var ns, pr, rp *uuid.UUID
	switch scope {
	case model.LabelScopeNamespace:
		ns = ownerID
	case model.LabelScopeProject:
		pr = ownerID
	case model.LabelScopeRepository:
		rp = ownerID
	}
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO labels (scope, namespace_id, project_id, repository_id, name, color)
		VALUES ($1, $2, $3, $4, $5, '#64748b') RETURNING id`, scope, ns, pr, rp, name).Scan(&id); err != nil {
		t.Fatalf("seeding %s label %q: %v", scope, name, err)
	}
	return id
}

func attach(t *testing.T, db *sql.DB, itemID, labelID uuid.UUID) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO work_item_labels (work_item_id, label_id) VALUES ($1, $2)`, itemID, labelID); err != nil {
		t.Fatalf("attaching label: %v", err)
	}
}

func attachedLabels(t *testing.T, db *sql.DB, itemID uuid.UUID) []uuid.UUID {
	t.Helper()
	rows, err := db.Query(`SELECT label_id FROM work_item_labels WHERE work_item_id = $1`, itemID)
	if err != nil {
		t.Fatalf("querying attachments: %v", err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scanning attachment: %v", err)
		}
		out = append(out, id)
	}
	return out
}

func sortedIDs(ids []uuid.UUID) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	slices.Sort(out)
	return out
}

func labelIDs(ls []model.Label) []uuid.UUID {
	out := make([]uuid.UUID, len(ls))
	for i, l := range ls {
		out[i] = l.ID
	}
	return out
}

func requireIDSet(t *testing.T, what string, got, want []uuid.UUID) {
	t.Helper()
	if !slices.Equal(sortedIDs(got), sortedIDs(want)) {
		t.Errorf("%s = %v, want %v", what, sortedIDs(got), sortedIDs(want))
	}
}

func peers(t *testing.T, r *LabelRepository, name string, exclude *uuid.UUID) []model.LabelPeer {
	t.Helper()
	var out []model.LabelPeer
	err := r.WithRuleLock(context.Background(), func(tx model.LabelTx) error {
		var err error
		out, err = tx.Peers(context.Background(), name, exclude)
		return err
	})
	if err != nil {
		t.Fatalf("Peers(%q): %v", name, err)
	}
	return out
}

func TestDB_LabelPeers(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	g := w.label(t, db, model.LabelScopeGlobal, nil, "x")
	n1 := w.label(t, db, model.LabelScopeNamespace, &w.N1, "x")
	p1 := w.label(t, db, model.LabelScopeProject, &w.P1, "x")
	w.label(t, db, model.LabelScopeProject, &w.P5, "x")
	r1 := w.label(t, db, model.LabelScopeRepository, &w.R1, "x")
	w.label(t, db, model.LabelScopeRepository, &w.R3, "x")
	w.label(t, db, model.LabelScopeGlobal, nil, "other")

	got := peers(t, r, "X", nil)
	byID := map[uuid.UUID]model.LabelPeer{}
	var ids []uuid.UUID
	for _, p := range got {
		byID[p.ID] = p
		ids = append(ids, p.ID)
	}
	requireIDSet(t, "peers of X", ids, []uuid.UUID{g, n1, p1, r1})

	requireIDSet(t, "P1 label LinkedIDs", byID[p1].LinkedIDs, []uuid.UUID{w.R1})
	requireIDSet(t, "R1 label LinkedIDs", byID[r1].LinkedIDs, []uuid.UUID{w.P1})
	if len(byID[g].LinkedIDs) != 0 || len(byID[n1].LinkedIDs) != 0 {
		t.Errorf("global and namespace peers carry LinkedIDs: %v, %v", byID[g].LinkedIDs, byID[n1].LinkedIDs)
	}
	for name, id := range map[string]uuid.UUID{"P1 label": p1, "R1 label": r1} {
		if oid := byID[id].OwnerNamespaceID; oid == nil || *oid != w.N1 {
			t.Errorf("%s OwnerNamespaceID = %v, want %v", name, oid, w.N1)
		}
	}
	if pk := byID[p1].ProjectKey; pk != "P1" {
		t.Errorf("P1 label ProjectKey = %q", pk)
	}
	if rn := byID[r1].RepositoryName; rn != "r1" {
		t.Errorf("R1 label RepositoryName = %q", rn)
	}

	got = peers(t, r, "x", &p1)
	ids = nil
	for _, p := range got {
		ids = append(ids, p.ID)
	}
	requireIDSet(t, "peers of x excluding the P1 label", ids, []uuid.UUID{g, n1, r1})

	if got := peers(t, r, "nothing", nil); len(got) != 0 {
		t.Errorf("peers of an unused name = %d, want 0", len(got))
	}
}

func TestDB_LabelReach(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	g := w.label(t, db, model.LabelScopeGlobal, nil, "g")
	n1 := w.label(t, db, model.LabelScopeNamespace, &w.N1, "n1")
	w.label(t, db, model.LabelScopeNamespace, &w.N2, "n2")
	p1 := w.label(t, db, model.LabelScopeProject, &w.P1, "p1")
	w.label(t, db, model.LabelScopeProject, &w.P2, "p2")
	p4 := w.label(t, db, model.LabelScopeProject, &w.P4, "p4")
	r1 := w.label(t, db, model.LabelScopeRepository, &w.R1, "r1")
	w.label(t, db, model.LabelScopeRepository, &w.R2, "r2")
	w.label(t, db, model.LabelScopeRepository, &w.R3, "r3")

	// ItemCount counts live items: P1's item and one more, minus a deleted one.
	attach(t, db, w.I1, p1)
	var extra, gone uuid.UUID
	for i, dst := range []*uuid.UUID{&extra, &gone} {
		if err := db.QueryRow(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id, deleted_at)
			VALUES ($1, $2, $3, 'task', 'extra', $4, CASE WHEN $5 THEN now() END) RETURNING id`,
			w.P1, 100+i, fmt.Sprintf("EXTRA-%d", i), w.User, i == 1).Scan(dst); err != nil {
			t.Fatalf("seeding item: %v", err)
		}
	}
	attach(t, db, extra, p1)
	attach(t, db, gone, p1)

	got, err := r.ListReachingProject(ctx, w.P1)
	if err != nil {
		t.Fatalf("ListReachingProject(P1): %v", err)
	}
	// Project, namespace, global, repository.
	if want := []uuid.UUID{p1, n1, g, r1}; !slices.Equal(labelIDs(got), want) {
		t.Errorf("P1 reach = %v, want %v", labelIDs(got), want)
	}
	if got[0].ItemCount != 2 {
		t.Errorf("P1 label ItemCount = %d, want 2 (the deleted item does not count)", got[0].ItemCount)
	}
	if got[1].ItemCount != 0 {
		t.Errorf("namespace label ItemCount = %d, want 0", got[1].ItemCount)
	}

	got, err = r.ListReachingProject(ctx, w.P4)
	if err != nil {
		t.Fatalf("ListReachingProject(P4): %v", err)
	}
	if want := []uuid.UUID{p4, g}; !slices.Equal(labelIDs(got), want) {
		t.Errorf("P4 reach = %v, want %v", labelIDs(got), want)
	}

	// GetByID agrees on the item count, and hides a soft-deleted owner's labels.
	l, err := r.GetByID(ctx, p1)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if l.ItemCount != 2 || l.ProjectKey != "P1" || l.Scope != model.LabelScopeProject {
		t.Errorf("GetByID = %+v", l)
	}
	l, err = r.GetByID(ctx, r1)
	if err != nil || l.RepositoryName != "r1" || l.OwnerNamespaceID == nil || *l.OwnerNamespaceID != w.N1 {
		t.Errorf("GetByID(R1 label) = %+v, %v", l, err)
	}
	l, err = r.GetByID(ctx, n1)
	if err != nil || l.NamespaceSlug != "n1" {
		t.Errorf("GetByID(N1 label) = %+v, %v", l, err)
	}
	deletedProject := w.label(t, db, model.LabelScopeProject, &w.P5, "dp")
	deletedRepo := w.label(t, db, model.LabelScopeRepository, &w.R3, "dr")
	for name, id := range map[string]uuid.UUID{"soft-deleted project": deletedProject, "soft-deleted repository": deletedRepo, "unknown id": uuid.New()} {
		if _, err := r.GetByID(ctx, id); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("GetByID(%s) error = %v, want ErrNotFound", name, err)
		}
	}
}

func TestDB_LabelListByOwner(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	w.label(t, db, model.LabelScopeGlobal, nil, "g")
	b := w.label(t, db, model.LabelScopeProject, &w.P1, "beta")
	a := w.label(t, db, model.LabelScopeProject, &w.P1, "Alpha")
	w.label(t, db, model.LabelScopeProject, &w.P2, "elsewhere")
	n := w.label(t, db, model.LabelScopeNamespace, &w.N1, "n")
	rl := w.label(t, db, model.LabelScopeRepository, &w.R1, "rl")
	attach(t, db, w.I1, a)

	got, err := r.ListByOwner(ctx, model.LabelScopeProject, &w.P1)
	if err != nil {
		t.Fatalf("ListByOwner(project): %v", err)
	}
	if want := []uuid.UUID{a, b}; !slices.Equal(labelIDs(got), want) {
		t.Errorf("project labels = %v, want %v (by lower(name))", labelIDs(got), want)
	}
	if got[0].ItemCount != 1 {
		t.Errorf("ItemCount = %d, want 1", got[0].ItemCount)
	}
	for scope, want := range map[string]struct {
		owner *uuid.UUID
		id    uuid.UUID
	}{
		model.LabelScopeNamespace:  {&w.N1, n},
		model.LabelScopeRepository: {&w.R1, rl},
	} {
		got, err := r.ListByOwner(ctx, scope, want.owner)
		if err != nil || len(got) != 1 || got[0].ID != want.id {
			t.Errorf("ListByOwner(%s) = %v, %v", scope, labelIDs(got), err)
		}
	}
	got, err = r.ListByOwner(ctx, model.LabelScopeGlobal, nil)
	if err != nil || len(got) != 1 || got[0].Name != "g" {
		t.Errorf("ListByOwner(global) = %v, %v", got, err)
	}
	if got, err := r.ListByOwner(ctx, model.LabelScopeProject, &w.P3); err != nil || len(got) != 0 {
		t.Errorf("ListByOwner(empty project) = %v, %v; want an empty list", got, err)
	}
}

func TestDB_ChangeItemLabels(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	a := w.label(t, db, model.LabelScopeProject, &w.P1, "a")
	b := w.label(t, db, model.LabelScopeProject, &w.P1, "b")
	c := w.label(t, db, model.LabelScopeProject, &w.P1, "c")

	if err := r.ChangeItemLabels(ctx, w.I1, []uuid.UUID{a, b}, nil, nil); err != nil {
		t.Fatalf("adding two: %v", err)
	}
	requireIDSet(t, "after adding a, b", attachedLabels(t, db, w.I1), []uuid.UUID{a, b})

	if err := r.ChangeItemLabels(ctx, w.I1, nil, []uuid.UUID{a}, nil); err != nil {
		t.Fatalf("removing one: %v", err)
	}
	requireIDSet(t, "after removing a", attachedLabels(t, db, w.I1), []uuid.UUID{b})

	if err := r.ChangeItemLabels(ctx, w.I1, []uuid.UUID{b, c}, nil, &w.User); err != nil {
		t.Fatalf("adding an attached one: %v", err)
	}
	requireIDSet(t, "after adding b again and c", attachedLabels(t, db, w.I1), []uuid.UUID{b, c})

	// created_by: null for a nil by, kept for the existing row, set for the new one.
	for label, want := range map[uuid.UUID]*uuid.UUID{b: nil, c: &w.User} {
		var by *uuid.UUID
		if err := db.QueryRow(`SELECT created_by FROM work_item_labels WHERE work_item_id = $1 AND label_id = $2`, w.I1, label).Scan(&by); err != nil {
			t.Fatalf("reading created_by: %v", err)
		}
		if (by == nil) != (want == nil) || (by != nil && *by != *want) {
			t.Errorf("created_by of %v = %v, want %v", label, by, want)
		}
	}

	// Removing and adding in one call is one change; an unknown label fails it whole.
	err := r.ChangeItemLabels(ctx, w.I1, []uuid.UUID{a, uuid.New()}, []uuid.UUID{b}, nil)
	if err == nil {
		t.Fatal("adding an unknown label succeeded")
	}
	requireIDSet(t, "after the failed change", attachedLabels(t, db, w.I1), []uuid.UUID{b, c})
}

func TestDB_LabelDelete_ReturnsItemRefs(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	g := w.label(t, db, model.LabelScopeGlobal, nil, "g")
	attach(t, db, w.I1, g)
	attach(t, db, w.I2, g)
	var gone uuid.UUID
	if err := db.QueryRow(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id, deleted_at)
		VALUES ($1, 100, 'GONE-1', 'task', 'gone', $2, now()) RETURNING id`, w.P1, w.User).Scan(&gone); err != nil {
		t.Fatalf("seeding deleted item: %v", err)
	}
	attach(t, db, gone, g)

	refs, err := r.ItemRefs(ctx, g)
	if err != nil {
		t.Fatalf("ItemRefs: %v", err)
	}
	want := []model.ItemRef{{ID: w.I1, ProjectID: w.P1}, {ID: w.I2, ProjectID: w.P2}}
	if !slices.Equal(refs, want) {
		t.Errorf("ItemRefs = %v, want %v", refs, want)
	}

	refs, err = r.Delete(ctx, g)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if !slices.Equal(refs, want) {
		t.Errorf("Delete returned %v, want %v", refs, want)
	}
	var n int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM work_item_labels WHERE label_id = $1) + (SELECT count(*) FROM labels WHERE id = $1)`, g).Scan(&n); err != nil || n != 0 {
		t.Errorf("rows left after delete = %d, %v", n, err)
	}
	if _, err := r.Delete(ctx, g); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("second Delete error = %v, want ErrNotFound", err)
	}
}

func TestDB_LabelUniqueIndex_Backstop(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	insert := func(name string) (*model.Label, error) {
		l := &model.Label{Scope: model.LabelScopeProject, ProjectID: &w.P1, Name: name, Color: "#64748b"}
		return l, r.WithRuleLock(ctx, func(tx model.LabelTx) error { return tx.Insert(ctx, l) })
	}
	first, err := insert("Bug")
	if err != nil {
		t.Fatalf("first Insert: %v", err)
	}
	if first.ID == uuid.Nil || first.ID.Version() != 4 || first.CreatedAt.IsZero() || first.UpdatedAt.IsZero() {
		t.Errorf("Insert did not set ID (v4), CreatedAt and UpdatedAt: %+v", first)
	}
	if _, err := insert("bug"); !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("second Insert error = %v, want ErrAlreadyExists", err)
	}

	// Update: a rename onto an existing name clashes, a free one succeeds and
	// moves UpdatedAt, and a missing label is not found.
	other, err := insert("Other")
	if err != nil {
		t.Fatalf("Insert(Other): %v", err)
	}
	update := func(l *model.Label) error {
		return r.WithRuleLock(ctx, func(tx model.LabelTx) error { return tx.Update(ctx, l) })
	}
	other.Name = "BUG"
	if err := update(other); !errors.Is(err, model.ErrAlreadyExists) {
		t.Errorf("Update onto a taken name error = %v, want ErrAlreadyExists", err)
	}
	other.Name, other.Color, other.Description = "Renamed", "#dc2626", "a description"
	before := other.UpdatedAt
	if err := update(other); err != nil {
		t.Fatalf("Update: %v", err)
	}
	got, err := r.GetByID(ctx, other.ID)
	if err != nil || got.Name != "Renamed" || got.Color != "#dc2626" || got.Description != "a description" {
		t.Errorf("after Update: %+v, %v", got, err)
	}
	if !other.UpdatedAt.After(before) {
		t.Errorf("Update left UpdatedAt at %v (was %v)", other.UpdatedAt, before)
	}
	if err := update(&model.Label{ID: uuid.New(), Name: "x", Color: "#64748b"}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update of a missing label error = %v, want ErrNotFound", err)
	}

	// Get inside the lock reads the committed row with its owner names and
	// item count, and a missing label is not found.
	var inTx *model.Label
	if err := r.WithRuleLock(ctx, func(tx model.LabelTx) error {
		var err error
		inTx, err = tx.Get(ctx, other.ID)
		return err
	}); err != nil {
		t.Fatalf("tx.Get: %v", err)
	}
	if inTx.Name != "Renamed" || inTx.Color != "#dc2626" || inTx.Description != "a description" ||
		inTx.ProjectKey == "" || inTx.OwnerNamespaceID == nil || inTx.ItemCount != 0 {
		t.Errorf("tx.Get = %+v", inTx)
	}
	err = r.WithRuleLock(ctx, func(tx model.LabelTx) error {
		_, err := tx.Get(ctx, uuid.New())
		return err
	})
	if !errors.Is(err, model.ErrNotFound) {
		t.Errorf("tx.Get of a missing label error = %v, want ErrNotFound", err)
	}

	// An error from fn rolls the lock's transaction back.
	boom := errors.New("boom")
	err = r.WithRuleLock(ctx, func(tx model.LabelTx) error {
		l := &model.Label{Scope: model.LabelScopeProject, ProjectID: &w.P1, Name: "rolled-back", Color: "#64748b"}
		if err := tx.Insert(ctx, l); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Errorf("WithRuleLock error = %v, want the callback's", err)
	}
	if got := peers(t, r, "rolled-back", nil); len(got) != 0 {
		t.Errorf("a rolled-back Insert left %d labels", len(got))
	}
}

// TestDB_LabelRuleLock_SerialisesWriters pins that the rule lock makes a
// peer check and the write after it one step. A namespace label and a project
// label of the same name do not share a unique index, so only the lock stops
// both being created: without it every goroutine sees no peer and inserts.
func TestDB_LabelRuleLock_SerialisesWriters(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	db.SetMaxOpenConns(30)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	const writers = 20
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs <- r.WithRuleLock(ctx, func(tx model.LabelTx) error {
				found, err := tx.Peers(ctx, "race", nil)
				if err != nil {
					return err
				}
				// Widen the window between the check and the write.
				time.Sleep(5 * time.Millisecond)
				if len(found) > 0 {
					return nil
				}
				l := &model.Label{Scope: model.LabelScopeNamespace, NamespaceID: &w.N1, Name: "race", Color: "#64748b"}
				if i%2 == 0 {
					l = &model.Label{Scope: model.LabelScopeProject, ProjectID: &w.P1, Name: "race", Color: "#64748b"}
				}
				return tx.Insert(ctx, l)
			})
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("WithRuleLock: %v", err)
		}
	}

	var n int
	if err := db.QueryRow(`SELECT count(*) FROM labels WHERE lower(name) = 'race'`).Scan(&n); err != nil {
		t.Fatalf("counting: %v", err)
	}
	if n != 1 {
		t.Errorf("%d labels named race, want exactly 1", n)
	}
}

func TestDB_ItemLabelsJSON(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)

	zeta := w.label(t, db, model.LabelScopeGlobal, nil, "zeta")
	alpha := w.label(t, db, model.LabelScopeProject, &w.P1, "Alpha")
	bug := w.label(t, db, model.LabelScopeRepository, &w.R1, "bug")
	for _, l := range []uuid.UUID{bug, zeta, alpha} {
		attach(t, db, w.I1, l)
	}
	// A label of the soft-deleted repository R3 stays attached but is not shown.
	attach(t, db, w.I1, w.label(t, db, model.LabelScopeRepository, &w.R3, "ghost"))

	var raw []byte
	if err := db.QueryRow(`SELECT `+itemLabelsJSON+` FROM work_items wi WHERE wi.id = $1`, w.I1).Scan(&raw); err != nil {
		t.Fatalf("querying itemLabelsJSON: %v", err)
	}
	var got []model.ItemLabel
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshalling %s: %v", raw, err)
	}
	if len(got) != 3 || got[0].ID != alpha || got[1].ID != zeta || got[2].ID != bug {
		t.Fatalf("labels = %+v, want Alpha, zeta, then the repository label", got)
	}
	if got[2].RepositoryName != "r1" || got[2].RepositoryID == nil || *got[2].RepositoryID != w.R1 || got[2].Scope != model.LabelScopeRepository {
		t.Errorf("repository label = %+v", got[2])
	}
	if got[0].RepositoryName != "" || got[0].RepositoryID != nil || got[0].Color != "#64748b" {
		t.Errorf("project label = %+v", got[0])
	}

	var names pq.StringArray
	if err := db.QueryRow(`SELECT `+itemLabelNames+` FROM work_items wi WHERE wi.id = $1`, w.I1).Scan(&names); err != nil {
		t.Fatalf("querying itemLabelNames: %v", err)
	}
	if want := []string{"Alpha", "zeta", "r1/bug"}; !slices.Equal(names, want) {
		t.Errorf("itemLabelNames = %q, want %q", names, want)
	}

	if err := db.QueryRow(`SELECT `+itemLabelsJSON+` FROM work_items wi WHERE wi.id = $1`, w.I2).Scan(&raw); err != nil {
		t.Fatalf("querying itemLabelsJSON for a bare item: %v", err)
	}
	if string(raw) != "[]" {
		t.Errorf("an item with no labels yields %s, want []", raw)
	}
}

// newLabelledItem returns a minimal work item of project projectID.
func newLabelledItem(w labelWorld, projectID uuid.UUID, title string) *model.WorkItem {
	return &model.WorkItem{
		ID:           uuid.Must(uuid.NewV7()),
		ProjectID:    projectID,
		Type:         "task",
		Title:        title,
		Status:       "open",
		Priority:     "medium",
		ReporterID:   w.User,
		Visibility:   "internal",
		CustomFields: map[string]interface{}{},
	}
}

func TestDB_WorkItemGet_CarriesLabels(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewWorkItemRepository(db)
	ctx := context.Background()

	// Order: non-repository labels first by name, then repository labels by
	// repository name and label name.
	rb := w.label(t, db, model.LabelScopeRepository, &w.R1, "b")
	// A label of the soft-deleted repository R3 stays attached but is not shown.
	attach(t, db, w.I1, w.label(t, db, model.LabelScopeRepository, &w.R3, "ghost"))
	pz := w.label(t, db, model.LabelScopeProject, &w.P1, "zeta")
	ga := w.label(t, db, model.LabelScopeGlobal, nil, "Alpha")
	for _, id := range []uuid.UUID{rb, pz, ga} {
		attach(t, db, w.I1, id)
	}

	for name, get := range map[string]func() (*model.WorkItem, error){
		"GetByID":               func() (*model.WorkItem, error) { return r.GetByID(ctx, w.I1) },
		"GetByProjectAndNumber": func() (*model.WorkItem, error) { return r.GetByProjectAndNumber(ctx, w.P1, 1) },
	} {
		item, err := get()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var ids []uuid.UUID
		for _, l := range item.LabelDetails {
			ids = append(ids, l.ID)
		}
		if !slices.Equal(ids, []uuid.UUID{ga, pz, rb}) {
			t.Errorf("%s: LabelDetails ids = %v, want [%v %v %v]", name, ids, ga, pz, rb)
		}
		if want := []string{"Alpha", "zeta", "r1/b"}; !slices.Equal(item.Labels, want) {
			t.Errorf("%s: Labels = %v, want %v", name, item.Labels, want)
		}
		last := item.LabelDetails[2]
		if last.Scope != model.LabelScopeRepository || last.RepositoryName != "r1" || last.RepositoryID == nil || *last.RepositoryID != w.R1 || last.Color != "#64748b" {
			t.Errorf("%s: repository label detail = %+v", name, last)
		}
	}

	// Through the list path (scanWorkItems) too.
	page, err := r.List(ctx, w.P1, &model.WorkItemFilter{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(page.Items) != 1 || !slices.Equal(page.Items[0].Labels, []string{"Alpha", "zeta", "r1/b"}) {
		t.Errorf("List items = %+v", page.Items)
	}

	none, err := r.GetByID(ctx, w.I2)
	if err != nil {
		t.Fatalf("GetByID(unlabelled): %v", err)
	}
	if none.Labels == nil || len(none.Labels) != 0 || none.LabelDetails == nil || len(none.LabelDetails) != 0 {
		t.Errorf("unlabelled item: Labels = %#v, LabelDetails = %#v, want both non-nil and empty", none.Labels, none.LabelDetails)
	}
}

// skipSeededNumbers moves the project's item counter past the numbers
// seedLabelWorld gave its items directly.
func skipSeededNumbers(t *testing.T, db *sql.DB, projectID uuid.UUID) {
	t.Helper()
	if _, err := db.Exec(`UPDATE projects SET item_counter = 100 WHERE id = $1`, projectID); err != nil {
		t.Fatalf("moving the item counter: %v", err)
	}
}

func TestDB_WorkItemCreateAndUpdate(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	skipSeededNumbers(t, db, w.P1)
	r := NewWorkItemRepository(db)
	ctx := context.Background()

	item := newLabelledItem(w, w.P1, "created")
	// Labels on the model are not written: the label tables are the only store.
	item.Labels = []string{"ignored"}
	if err := r.Create(ctx, item); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := r.GetByID(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if got.Title != "created" || len(got.Labels) != 0 {
		t.Errorf("created item = %+v", got)
	}

	attach(t, db, item.ID, w.label(t, db, model.LabelScopeProject, &w.P1, "kept"))
	got.Title = "updated"
	got.Priority = "high"
	got.Labels = []string{"ignored"}
	if err := r.Update(ctx, got); err != nil {
		t.Fatalf("Update: %v", err)
	}
	again, err := r.GetByID(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetByID after Update: %v", err)
	}
	if again.Title != "updated" || again.Priority != "high" {
		t.Errorf("updated item = %+v", again)
	}
	if !slices.Equal(again.Labels, []string{"kept"}) {
		t.Errorf("Labels after Update = %v, want [kept] (Update must not touch the label tables)", again.Labels)
	}
}

func TestDB_MilestoneStats_ByLabel(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	skipSeededNumbers(t, db, w.P1)
	ctx := context.Background()

	if _, err := db.Exec(`UPDATE source_repositories SET name = 'weaver' WHERE id = $1`, w.R1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE source_repositories SET name = 'loom' WHERE id = $1`, w.R2); err != nil {
		t.Fatal(err)
	}
	var milestone uuid.UUID
	if err := db.QueryRow(`INSERT INTO milestones (project_id, name) VALUES ($1, 'm') RETURNING id`, w.P1).Scan(&milestone); err != nil {
		t.Fatalf("seeding milestone: %v", err)
	}
	if _, err := db.Exec(`UPDATE work_items SET milestone_id = $1 WHERE id = $2`, milestone, w.I1); err != nil {
		t.Fatal(err)
	}
	items := NewWorkItemRepository(db)
	second := newLabelledItem(w, w.P1, "second")
	second.MilestoneID = &milestone
	deleted := newLabelledItem(w, w.P1, "deleted")
	deleted.MilestoneID = &milestone
	for _, it := range []*model.WorkItem{second, deleted} {
		if err := items.Create(ctx, it); err != nil {
			t.Fatalf("Create: %v", err)
		}
	}
	if _, err := db.Exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted.ID); err != nil {
		t.Fatal(err)
	}

	weaverTests := w.label(t, db, model.LabelScopeRepository, &w.R1, "tests")
	loomTests := w.label(t, db, model.LabelScopeRepository, &w.R2, "tests")
	bug := w.label(t, db, model.LabelScopeProject, &w.P1, "bug")
	attach(t, db, w.I1, weaverTests)
	attach(t, db, second.ID, weaverTests)
	attach(t, db, w.I1, loomTests)
	attach(t, db, w.I1, bug)
	attach(t, db, deleted.ID, bug) // a deleted item does not count
	// Labelled but outside the milestone.
	attach(t, db, w.I2, w.label(t, db, model.LabelScopeGlobal, nil, "elsewhere"))

	stats, err := NewMilestoneRepository(db).Stats(ctx, milestone)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	want := map[string]int{"weaver/tests": 2, "loom/tests": 1, "bug": 1}
	if len(stats.ByLabel) != len(want) {
		t.Errorf("ByLabel = %v, want %v", stats.ByLabel, want)
	}
	for k, v := range want {
		if stats.ByLabel[k] != v {
			t.Errorf("ByLabel[%q] = %d, want %d (all: %v)", k, stats.ByLabel[k], v, stats.ByLabel)
		}
	}
	if len(stats.LabelCounts) != 3 {
		t.Fatalf("LabelCounts = %+v, want 3 entries", stats.LabelCounts)
	}
	first := stats.LabelCounts[0]
	if first.Count != 2 || first.Label.ID != weaverTests || first.Label.RepositoryName != "weaver" || first.Label.Color != "#64748b" {
		t.Errorf("LabelCounts[0] = %+v, want the weaver/tests label with count 2", first)
	}
	// Equal counts order by qualified name: "bug" before "loom/tests".
	if stats.LabelCounts[1].Label.Name != "bug" || stats.LabelCounts[2].Label.QualifiedName() != "loom/tests" {
		t.Errorf("LabelCounts tail = %+v", stats.LabelCounts[1:])
	}
}

func TestDB_SubItemQueries_AgainstLabelTables(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	skipSeededNumbers(t, db, w.P1)
	r := NewWorkItemRepository(db)
	ctx := context.Background()

	child := newLabelledItem(w, w.P1, "child")
	child.Labels = []string{"ignored"}
	if _, err := r.CreateWithParentDescriptionUpdate(ctx, child, w.I1, nil,
		func(displayID string) (string, error) { return "see " + displayID, nil }); err != nil {
		t.Fatalf("CreateWithParentDescriptionUpdate: %v", err)
	}
	if _, err := db.Exec(`UPDATE work_items SET parent_id = $1 WHERE id = $2`, w.I1, child.ID); err != nil {
		t.Fatal(err)
	}
	attach(t, db, child.ID, w.label(t, db, model.LabelScopeProject, &w.P1, "carried"))

	detached, err := r.DetachDirectChildren(ctx, w.I1)
	if err != nil {
		t.Fatalf("DetachDirectChildren: %v", err)
	}
	if len(detached) != 1 || detached[0].ID != child.ID || !slices.Equal(detached[0].Labels, []string{"carried"}) {
		t.Errorf("detached = %+v, want the child carrying [carried]", detached)
	}
}

// extraItem inserts another item of the project and returns its id.
func extraItem(t *testing.T, db *sql.DB, w labelWorld, projectID uuid.UUID, number int) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id)
		VALUES ($1, $2, $3, 'task', 'extra', $4) RETURNING id`,
		projectID, number, fmt.Sprintf("EXTRA-%d", number), w.User).Scan(&id); err != nil {
		t.Fatalf("seeding item: %v", err)
	}
	return id
}

func linkRepo(t *testing.T, db *sql.DB, w labelWorld, itemID, repoID uuid.UUID) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO work_item_source_repositories (work_item_id, source_repository_id, created_by)
		VALUES ($1, $2, $3)`, itemID, repoID, w.User); err != nil {
		t.Fatalf("linking repository: %v", err)
	}
}

func assignRepo(t *testing.T, db *sql.DB, projectID, repoID uuid.UUID) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO project_source_repositories (project_id, source_repository_id) VALUES ($1, $2)`, projectID, repoID); err != nil {
		t.Fatalf("assigning repository: %v", err)
	}
}

func countRows(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("counting (%s): %v", query, err)
	}
	return n
}

func TestDB_AssignRepo_Clash(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	w.label(t, db, model.LabelScopeRepository, &w.R2, "Docs")
	w.label(t, db, model.LabelScopeRepository, &w.R2, "api")
	projectDocs := w.label(t, db, model.LabelScopeProject, &w.P1, "docs")

	created, names, err := r.AssignRepo(ctx, w.P1, w.R2)
	if err != nil {
		t.Fatalf("AssignRepo: %v", err)
	}
	if created || !slices.Equal(names, []string{"Docs"}) {
		t.Errorf("AssignRepo = created %v, names %v; want false, [Docs]", created, names)
	}
	if n := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1 AND source_repository_id = $2`, w.P1, w.R2); n != 0 {
		t.Errorf("a clashing assign wrote %d assignment rows", n)
	}

	if _, err := db.Exec(`UPDATE labels SET name = 'documentation' WHERE id = $1`, projectDocs); err != nil {
		t.Fatal(err)
	}
	created, names, err = r.AssignRepo(ctx, w.P1, w.R2)
	if err != nil || !created || len(names) != 0 {
		t.Errorf("AssignRepo after the rename = %v, %v, %v; want created with no names", created, names, err)
	}
	created, names, err = r.AssignRepo(ctx, w.P1, w.R2)
	if err != nil || created || len(names) != 0 {
		t.Errorf("a second AssignRepo = %v, %v, %v; want not created, no names", created, names, err)
	}
}

func TestDB_AssignRepo_NamespaceLabelDoesNotBlock(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	// The rule keeps a same-named label out of the namespace, so a clash
	// can only come from the project's own labels.
	w.label(t, db, model.LabelScopeRepository, &w.R2, "docs")
	w.label(t, db, model.LabelScopeNamespace, &w.N1, "other")
	w.label(t, db, model.LabelScopeGlobal, nil, "shared")
	w.label(t, db, model.LabelScopeProject, &w.P2, "docs") // another project's label
	w.label(t, db, model.LabelScopeProject, &w.P5, "docs") // a soft-deleted project's label

	created, names, err := r.AssignRepo(ctx, w.P1, w.R2)
	if err != nil || !created || len(names) != 0 {
		t.Errorf("AssignRepo = %v, %v, %v; want created with no names", created, names, err)
	}
}

// TestDB_AssignRepo_RechecksNamespaceAndLiveness pins that AssignRepo checks,
// under the lock, what the service checked before it: the repository is live
// and in the project's namespace. Either failing is model.ErrNotFound, and
// nothing is written.
func TestDB_AssignRepo_RechecksNamespaceAndLiveness(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)
	assigned := func(p, repo uuid.UUID) bool {
		return countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1 AND source_repository_id = $2`, p, repo) > 0
	}

	for _, tc := range []struct {
		name          string
		project, repo uuid.UUID
	}{
		{"repository of another namespace", w.P3, w.R1},
		{"soft-deleted repository", w.P2, w.R3},
		{"project in no namespace", w.P4, w.R1},
		{"soft-deleted project", w.P5, w.R2},
		{"unknown repository", w.P1, uuid.New()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if created, _, err := r.AssignRepo(ctx, tc.project, tc.repo); !errors.Is(err, model.ErrNotFound) || created {
				t.Errorf("AssignRepo = %v, %v; want model.ErrNotFound", created, err)
			}
			if assigned(tc.project, tc.repo) {
				t.Error("the assignment was written")
			}
		})
	}

	t.Run("already assigned", func(t *testing.T) {
		if created, _, err := r.AssignRepo(ctx, w.P1, w.R1); err != nil || created {
			t.Errorf("AssignRepo = %v, %v; want not created, no error", created, err)
		}
	})

	t.Run("deleted while the assign waits", func(t *testing.T) {
		del, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer del.Rollback() //nolint:errcheck // a no-op after Commit
		if _, err := del.Exec(softDeleteSourceRepoQuery, w.R2); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() { _, _, err := r.AssignRepo(ctx, w.P2, w.R2); done <- err }()
		waitUntil(t, "the assign to wait on the repository", func() bool { return waitingLocks(t, db) == 1 || len(done) == 1 })
		if err := del.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-done; !errors.Is(err, model.ErrNotFound) {
			t.Errorf("AssignRepo = %v, want model.ErrNotFound", err)
		}
		if assigned(w.P2, w.R2) {
			t.Error("a deleted repository was assigned")
		}
	})
}

func TestDB_UnassignRepo_StripsEveryItem(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	assignRepo(t, db, w.P2, w.R1)
	i1b := extraItem(t, db, w, w.P1, 100)
	deleted := extraItem(t, db, w, w.P1, 101)
	if _, err := db.Exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	api := w.label(t, db, model.LabelScopeRepository, &w.R1, "api")
	keep := w.label(t, db, model.LabelScopeProject, &w.P1, "keep")
	for _, item := range []uuid.UUID{w.I1, i1b, w.I2, deleted} {
		attach(t, db, item, api)
	}
	attach(t, db, w.I1, keep)
	linkRepo(t, db, w, w.I1, w.R1)

	stripped, err := r.UnassignRepo(ctx, w.P1, w.R1)
	if err != nil {
		t.Fatalf("UnassignRepo: %v", err)
	}
	if len(stripped) != 2 {
		t.Fatalf("stripped = %+v, want the two live items of P1", stripped)
	}
	got := map[uuid.UUID]model.StrippedLabel{}
	for _, s := range stripped {
		got[s.WorkItemID] = s
	}
	for _, item := range []uuid.UUID{w.I1, i1b} {
		s, ok := got[item]
		if !ok || s.ProjectID != w.P1 {
			t.Errorf("no StrippedLabel of project P1 for item %v: %+v", item, stripped)
			continue
		}
		l := s.Label
		if l.ID != api || l.Name != "api" || l.Color != "#64748b" || l.Scope != model.LabelScopeRepository ||
			l.RepositoryID == nil || *l.RepositoryID != w.R1 || l.RepositoryName != "r1" {
			t.Errorf("stripped label = %+v, want the full repository label api of r1", l)
		}
	}
	requireIDSet(t, "labels of I1", attachedLabels(t, db, w.I1), []uuid.UUID{keep})
	requireIDSet(t, "labels of the second item", attachedLabels(t, db, i1b), nil)
	requireIDSet(t, "labels of the deleted item", attachedLabels(t, db, deleted), nil)
	requireIDSet(t, "labels of P2's item", attachedLabels(t, db, w.I2), []uuid.UUID{api})
	if n := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE source_repository_id = $1`, w.R1); n != 1 {
		t.Errorf("%d assignments of r1 remain, want only P2's", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM work_item_source_repositories WHERE work_item_id = $1`, w.I1); n != 1 {
		t.Errorf("the item-to-repository link was removed")
	}

	if _, err := r.UnassignRepo(ctx, w.P1, w.R1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a second UnassignRepo error = %v, want ErrNotFound", err)
	}
}

func TestDB_UnlinkRepo_StripsOneItem(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	i1b := extraItem(t, db, w, w.P1, 100)
	api := w.label(t, db, model.LabelScopeRepository, &w.R1, "api")
	other := w.label(t, db, model.LabelScopeRepository, &w.R2, "other")
	bug := w.label(t, db, model.LabelScopeProject, &w.P1, "bug")
	for _, l := range []uuid.UUID{api, other, bug} {
		attach(t, db, w.I1, l)
	}
	attach(t, db, i1b, api)
	linkRepo(t, db, w, w.I1, w.R1)
	linkRepo(t, db, w, w.I1, w.R2)
	linkRepo(t, db, w, i1b, w.R1)

	stripped, err := r.UnlinkRepo(ctx, w.I1, w.R1)
	if err != nil {
		t.Fatalf("UnlinkRepo: %v", err)
	}
	if len(stripped) != 1 || stripped[0].WorkItemID != w.I1 || stripped[0].ProjectID != w.P1 ||
		stripped[0].Label.ID != api || stripped[0].Label.RepositoryName != "r1" {
		t.Errorf("stripped = %+v, want the api label of r1 on I1 in P1", stripped)
	}
	requireIDSet(t, "labels of I1", attachedLabels(t, db, w.I1), []uuid.UUID{other, bug})
	requireIDSet(t, "labels of the other item", attachedLabels(t, db, i1b), []uuid.UUID{api})
	if n := countRows(t, db, `SELECT count(*) FROM work_item_source_repositories WHERE source_repository_id = $1`, w.R1); n != 1 {
		t.Errorf("%d links of r1 remain, want the other item's", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1 AND source_repository_id = $2`, w.P1, w.R1); n != 1 {
		t.Errorf("the assignment was removed")
	}

	stripped, err = r.UnlinkRepo(ctx, w.I1, w.R2)
	if err != nil || len(stripped) != 1 || stripped[0].Label.ID != other {
		t.Errorf("UnlinkRepo of r2 = %+v, %v", stripped, err)
	}
	if _, err := r.UnlinkRepo(ctx, w.I1, w.R1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a second UnlinkRepo error = %v, want ErrNotFound", err)
	}
}

func TestDB_UnlinkRepo_NoLabelsToStrip(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)
	linkRepo(t, db, w, w.I1, w.R1)

	stripped, err := r.UnlinkRepo(ctx, w.I1, w.R1)
	if err != nil || len(stripped) != 0 {
		t.Errorf("UnlinkRepo = %+v, %v; want nothing stripped", stripped, err)
	}
}

func TestDB_DeleteRepo(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	deleted := extraItem(t, db, w, w.P1, 100)
	if _, err := db.Exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	api := w.label(t, db, model.LabelScopeRepository, &w.R1, "api")
	docs := w.label(t, db, model.LabelScopeRepository, &w.R1, "docs")
	other := w.label(t, db, model.LabelScopeRepository, &w.R2, "other")
	bug := w.label(t, db, model.LabelScopeProject, &w.P1, "bug")
	attach(t, db, w.I1, api)
	attach(t, db, w.I1, docs) // one item carrying two labels is one ref
	attach(t, db, w.I1, bug)
	attach(t, db, w.I2, api)
	attach(t, db, w.I2, other)
	attach(t, db, deleted, api)

	refs, err := r.DeleteRepo(ctx, w.R1)
	if err != nil {
		t.Fatalf("DeleteRepo: %v", err)
	}
	want := []model.ItemRef{{ID: w.I1, ProjectID: w.P1}, {ID: w.I2, ProjectID: w.P2}}
	if !slices.Equal(refs, want) {
		t.Errorf("refs = %+v, want %+v", refs, want)
	}
	if n := countRows(t, db, `SELECT count(*) FROM source_repositories WHERE id = $1 AND deleted_at IS NOT NULL`, w.R1); n != 1 {
		t.Errorf("the repository is not soft-deleted")
	}
	if n := countRows(t, db, `SELECT count(*) FROM labels WHERE repository_id = $1`, w.R1); n != 0 {
		t.Errorf("%d labels of the repository remain", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM work_item_labels WHERE label_id = ANY($1)`, pq.Array([]uuid.UUID{api, docs})); n != 0 {
		t.Errorf("%d attachments of the repository's labels remain", n)
	}
	requireIDSet(t, "labels of I1", attachedLabels(t, db, w.I1), []uuid.UUID{bug})
	requireIDSet(t, "labels of I2", attachedLabels(t, db, w.I2), []uuid.UUID{other})
	if n := countRows(t, db, `SELECT count(*) FROM labels WHERE repository_id = $1`, w.R2); n != 1 {
		t.Errorf("another repository's label was deleted")
	}

	if _, err := r.DeleteRepo(ctx, w.R1); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("a second DeleteRepo error = %v, want ErrNotFound", err)
	}
}

func TestDB_DeleteRepo_NotFoundKeepsLabels(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	// R3 is already soft-deleted: the delete fails and must not take its
	// labels with it.
	w.label(t, db, model.LabelScopeRepository, &w.R3, "kept")
	if _, err := r.DeleteRepo(ctx, w.R3); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("DeleteRepo error = %v, want ErrNotFound", err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM labels WHERE repository_id = $1`, w.R3); n != 1 {
		t.Errorf("a failed DeleteRepo removed the label")
	}
}

// moveOf moves P1 from N1 to N2, the move most project move tests make.
func moveOf(t *testing.T, r *LabelRepository, w labelWorld) (clash []string, stripped []model.StrippedLabel, err error) {
	t.Helper()
	return r.MoveProject(context.Background(), w.P1, w.N2)
}

func projectNamespace(t *testing.T, db *sql.DB, projectID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`SELECT namespace_id FROM projects WHERE id = $1`, projectID).Scan(&id); err != nil {
		t.Fatalf("reading the project's namespace: %v", err)
	}
	return id
}

func TestDB_MoveProject_Clash(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	w.label(t, db, model.LabelScopeProject, &w.P1, "urgent")
	w.label(t, db, model.LabelScopeProject, &w.P1, "fine")
	w.label(t, db, model.LabelScopeNamespace, &w.N2, "Urgent")
	old := w.label(t, db, model.LabelScopeNamespace, &w.N1, "blocked")
	attach(t, db, w.I1, old)
	repoLabel := w.label(t, db, model.LabelScopeRepository, &w.R1, "api")
	attach(t, db, w.I1, repoLabel)

	clash, stripped, err := moveOf(t, r, w)
	if err != nil {
		t.Fatalf("MoveProject: %v", err)
	}
	if !slices.Equal(clash, []string{"urgent"}) || len(stripped) != 0 {
		t.Errorf("MoveProject = %v, %v; want the clash [urgent] and nothing stripped", clash, stripped)
	}
	if got := projectNamespace(t, db, w.P1); got != w.N1 {
		t.Errorf("a blocked move changed the namespace to %v", got)
	}
	if n := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1`, w.P1); n != 2 {
		t.Errorf("%d assignments remain after a blocked move, want 2", n)
	}
	requireIDSet(t, "labels of I1", attachedLabels(t, db, w.I1), []uuid.UUID{old, repoLabel})
	if n := countRows(t, db, `SELECT count(*) FROM labels WHERE project_id = $1`, w.P1); n != 2 {
		t.Errorf("a blocked move left %d project labels, want the 2 it had", n)
	}
}

func TestDB_MoveProject_ConvertsOldNamespaceLabels(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	i1b := extraItem(t, db, w, w.P1, 100)
	deleted := extraItem(t, db, w, w.P1, 101)
	if _, err := db.Exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	blocked := w.label(t, db, model.LabelScopeNamespace, &w.N1, "blocked")
	if _, err := db.Exec(`UPDATE labels SET color = '#ff0000', description = 'stuck' WHERE id = $1`, blocked); err != nil {
		t.Fatal(err)
	}
	triage := w.label(t, db, model.LabelScopeNamespace, &w.N1, "triage")
	unused := w.label(t, db, model.LabelScopeNamespace, &w.N1, "unused")
	target := w.label(t, db, model.LabelScopeNamespace, &w.N2, "Triage")
	global := w.label(t, db, model.LabelScopeGlobal, nil, "everywhere")
	own := w.label(t, db, model.LabelScopeProject, &w.P1, "own")
	for _, item := range []uuid.UUID{w.I1, i1b, w.I2, deleted} {
		attach(t, db, item, blocked)
	}
	attach(t, db, w.I1, triage)
	attach(t, db, w.I1, global)
	attach(t, db, w.I1, own)

	clash, stripped, err := moveOf(t, r, w)
	if err != nil || len(clash) != 0 || len(stripped) != 0 {
		t.Fatalf("MoveProject = %v, %v, %v; want a clean move", clash, stripped, err)
	}
	if got := projectNamespace(t, db, w.P1); got != w.N2 {
		t.Errorf("the project is in %v, want N2", got)
	}

	var converted uuid.UUID
	var color, description string
	if err := db.QueryRow(`SELECT id, color, description FROM labels WHERE scope = 'project' AND project_id = $1 AND name = 'blocked'`, w.P1).
		Scan(&converted, &color, &description); err != nil {
		t.Fatalf("no project label blocked after the move: %v", err)
	}
	if color != "#ff0000" || description != "stuck" {
		t.Errorf("converted label has colour %q and description %q, want N1's", color, description)
	}
	requireIDSet(t, "labels of I1", attachedLabels(t, db, w.I1), []uuid.UUID{converted, target, global, own})
	requireIDSet(t, "labels of the second P1 item", attachedLabels(t, db, i1b), []uuid.UUID{converted})
	requireIDSet(t, "labels of the soft-deleted P1 item", attachedLabels(t, db, deleted), []uuid.UUID{converted})
	requireIDSet(t, "labels of P2's item", attachedLabels(t, db, w.I2), []uuid.UUID{blocked})
	if n := countRows(t, db, `SELECT count(*) FROM labels WHERE id = ANY($1)`, pq.Array([]uuid.UUID{blocked, triage, unused, target})); n != 4 {
		t.Errorf("%d of N1's and N2's labels remain, want all 4", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM labels WHERE scope = 'project' AND project_id = $1`, w.P1); n != 2 {
		t.Errorf("P1 has %d project labels, want own and blocked", n)
	}
}

func TestDB_MoveProject_ClearsAssignmentsAndStripsRepoLabels(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	i1b := extraItem(t, db, w, w.P1, 100)
	deleted := extraItem(t, db, w, w.P1, 101)
	if _, err := db.Exec(`UPDATE work_items SET deleted_at = now() WHERE id = $1`, deleted); err != nil {
		t.Fatal(err)
	}
	api := w.label(t, db, model.LabelScopeRepository, &w.R1, "api")
	bug := w.label(t, db, model.LabelScopeProject, &w.P1, "bug")
	attach(t, db, w.I1, api)
	attach(t, db, w.I1, bug)
	attach(t, db, i1b, api)
	attach(t, db, deleted, api)
	assignRepo(t, db, w.P2, w.R1)
	attach(t, db, w.I2, api)
	linkRepo(t, db, w, w.I1, w.R1)

	clash, stripped, err := moveOf(t, r, w)
	if err != nil || len(clash) != 0 {
		t.Fatalf("MoveProject = %v, %v, %v", clash, stripped, err)
	}
	if len(stripped) != 2 {
		t.Fatalf("stripped = %+v, want the two live items of P1", stripped)
	}
	for _, s := range stripped {
		l := s.Label
		if (s.WorkItemID != w.I1 && s.WorkItemID != i1b) || s.ProjectID != w.P1 || l.ID != api || l.Name != "api" ||
			l.Scope != model.LabelScopeRepository || l.RepositoryID == nil || *l.RepositoryID != w.R1 || l.RepositoryName != "r1" {
			t.Errorf("stripped entry = %+v", s)
		}
	}
	requireIDSet(t, "labels of I1", attachedLabels(t, db, w.I1), []uuid.UUID{bug})
	requireIDSet(t, "labels of the second item", attachedLabels(t, db, i1b), nil)
	requireIDSet(t, "labels of the soft-deleted item", attachedLabels(t, db, deleted), nil)
	requireIDSet(t, "labels of P2's item", attachedLabels(t, db, w.I2), []uuid.UUID{api})
	if n := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1`, w.P1); n != 0 {
		t.Errorf("P1 still has %d assignments", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1`, w.P2); n != 1 {
		t.Errorf("P2's assignment was cleared")
	}
	if n := countRows(t, db, `SELECT count(*) FROM work_item_source_repositories WHERE work_item_id = $1`, w.I1); n != 1 {
		t.Errorf("the item-to-repository link was removed")
	}
}

func TestDB_MoveProject_SetsUpdatedAt(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)
	if _, err := db.Exec(`UPDATE projects SET updated_at = '2000-01-01T00:00:00Z' WHERE id = $1`, w.P1); err != nil {
		t.Fatal(err)
	}
	if _, _, err := moveOf(t, r, w); err != nil {
		t.Fatalf("moving: %v", err)
	}
	var updated time.Time
	if err := db.QueryRow(`SELECT updated_at FROM projects WHERE id = $1`, w.P1).Scan(&updated); err != nil {
		t.Fatal(err)
	}
	if updated.Year() == 2000 {
		t.Errorf("updated_at = %v, want the time of the move", updated)
	}
}

func TestDB_MoveProject_NotFound(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)
	ctx := context.Background()

	for name, id := range map[string]uuid.UUID{"unknown": uuid.New(), "soft-deleted": w.P5} {
		if _, _, err := r.MoveProject(ctx, id, w.N2); !errors.Is(err, model.ErrNotFound) {
			t.Errorf("MoveProject of a %s project: %v, want ErrNotFound", name, err)
		}
	}
	if _, _, err := r.MoveProject(ctx, w.P4, w.N2); err != nil {
		t.Errorf("MoveProject of a project in no namespace: %v", err)
	}
}

// TestDB_MoveProject_AllOrNothing makes the last statement of the move fail,
// after the namespace changed and the labels were converted and stripped, and
// pins that none of it stays.
func TestDB_MoveProject_AllOrNothing(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	old := w.label(t, db, model.LabelScopeNamespace, &w.N1, "blocked")
	api := w.label(t, db, model.LabelScopeRepository, &w.R1, "api")
	attach(t, db, w.I1, old)
	attach(t, db, w.I1, api)
	for _, stmt := range []string{
		`CREATE FUNCTION refuse_unassign() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'unassign refused'; END $$`,
		`CREATE TRIGGER refuse_unassign BEFORE DELETE ON project_source_repositories FOR EACH ROW EXECUTE FUNCTION refuse_unassign()`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("installing the failing trigger: %v", err)
		}
	}

	if _, _, err := moveOf(t, r, w); err == nil {
		t.Fatal("MoveProject succeeded though clearing the assignments failed")
	}
	if got := projectNamespace(t, db, w.P1); got != w.N1 {
		t.Errorf("the namespace is %v after a failed move, want N1", got)
	}
	if n := countRows(t, db, `SELECT count(*) FROM labels WHERE project_id = $1`, w.P1); n != 0 {
		t.Errorf("%d labels were converted by a failed move", n)
	}
	requireIDSet(t, "labels of I1", attachedLabels(t, db, w.I1), []uuid.UUID{old, api})
	if n := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1`, w.P1); n != 2 {
		t.Errorf("%d assignments remain after a failed move, want 2", n)
	}
}

// newRepo seeds a repository of N1.
func newRepo(t *testing.T, db *sql.DB, w labelWorld, name string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO source_repositories (namespace_id, name, url, provider, created_by)
		VALUES ($1, $2, 'https://example.com/' || $2, 'generic', $3) RETURNING id`, w.N1, name, w.User).Scan(&id); err != nil {
		t.Fatalf("seeding repository: %v", err)
	}
	return id
}

func newProject(t *testing.T, db *sql.DB, namespaceID uuid.UUID, key string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := db.QueryRow(`INSERT INTO projects (name, key, namespace_id) VALUES ($1, $1, $2) RETURNING id`, key, namespaceID).Scan(&id); err != nil {
		t.Fatalf("seeding project: %v", err)
	}
	return id
}

// raceCreate runs, in a rule-lock transaction, what a label service create
// does: it checks the peers, waits, and writes the label unless the rule
// forbids it. checked is closed once the check is done.
func raceCreate(ctx context.Context, r *LabelRepository, target service.LabelTarget, l model.Label, checked chan<- struct{}) error {
	return r.WithRuleLock(ctx, func(tx model.LabelTx) error {
		found, err := tx.Peers(ctx, l.Name, nil)
		if err != nil {
			return err
		}
		if checked != nil {
			close(checked)
		}
		// Widen the window between the check and the write.
		time.Sleep(10 * time.Millisecond)
		if len(service.LabelClashes(target, found)) > 0 {
			return nil
		}
		return tx.Insert(ctx, &l)
	})
}

// TestDB_AssignRepo_SerialisedWithRepoLabelCreate pins that AssignRepo and the
// creation of a repository label share the rule lock: whichever runs second
// sees the other's write, so the project never holds both the assignment and a
// label named like one of its own.
func TestDB_AssignRepo_SerialisedWithRepoLabelCreate(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	db.SetMaxOpenConns(40)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	const rounds = 12
	repos := make([]uuid.UUID, rounds)
	for i := range repos {
		repos[i] = newRepo(t, db, w, fmt.Sprintf("race-repo-%d", i))
		w.label(t, db, model.LabelScopeProject, &w.P1, fmt.Sprintf("race%d", i))
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2*rounds)
	for i := range repos {
		i := i
		name := fmt.Sprintf("race%d", i)
		checked := make(chan struct{})
		if i%2 == 1 { // let the assignment and the check start together
			close(checked)
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			var done chan<- struct{}
			if i%2 == 0 {
				done = checked
			}
			target := service.LabelTarget{Scope: model.LabelScopeRepository, NamespaceID: &w.N1, RepositoryID: &repos[i]}
			l := model.Label{Scope: model.LabelScopeRepository, RepositoryID: &repos[i], Name: name, Color: "#64748b"}
			errs <- raceCreate(ctx, r, target, l, done)
		}()
		go func() {
			defer wg.Done()
			<-checked
			_, _, err := r.AssignRepo(ctx, w.P1, repos[i])
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("racing writer: %v", err)
		}
	}

	for i, repo := range repos {
		assigned := countRows(t, db, `SELECT count(*) FROM project_source_repositories WHERE project_id = $1 AND source_repository_id = $2`, w.P1, repo) > 0
		labelled := countRows(t, db, `SELECT count(*) FROM labels WHERE repository_id = $1`, repo) > 0
		if assigned && labelled {
			t.Errorf("round %d: repository is assigned to P1 and has a label named like P1's own", i)
		}
	}
}

// TestDB_MoveProject_SerialisedWithNamespaceLabelCreate pins the same for a
// project move and the creation of a label of the target namespace.
func TestDB_MoveProject_SerialisedWithNamespaceLabelCreate(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	db.SetMaxOpenConns(40)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)

	const rounds = 12
	projects := make([]uuid.UUID, rounds)
	for i := range projects {
		projects[i] = newProject(t, db, w.N1, fmt.Sprintf("RACE%d", i))
		w.label(t, db, model.LabelScopeProject, &projects[i], fmt.Sprintf("race%d", i))
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2*rounds)
	for i := range projects {
		i := i
		name := fmt.Sprintf("race%d", i)
		checked := make(chan struct{})
		if i%2 == 1 {
			close(checked)
		}
		wg.Add(2)
		go func() {
			defer wg.Done()
			var done chan<- struct{}
			if i%2 == 0 {
				done = checked
			}
			target := service.LabelTarget{Scope: model.LabelScopeNamespace, NamespaceID: &w.N2}
			l := model.Label{Scope: model.LabelScopeNamespace, NamespaceID: &w.N2, Name: name, Color: "#64748b"}
			errs <- raceCreate(ctx, r, target, l, done)
		}()
		go func() {
			defer wg.Done()
			<-checked
			_, _, err := r.MoveProject(ctx, projects[i], w.N2)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("racing writer: %v", err)
		}
	}

	for i, p := range projects {
		moved := projectNamespace(t, db, p) == w.N2
		labelled := countRows(t, db, `SELECT count(*) FROM labels WHERE scope = 'namespace' AND namespace_id = $1 AND name = $2`, w.N2, fmt.Sprintf("race%d", i)) > 0
		if moved && labelled {
			t.Errorf("round %d: the project is in N2, which has a label named like one of its own", i)
		}
	}
}

// lockHookStore is the real label store with a hook that runs as WithRuleLock
// starts, before it takes the lock: where another request's write can commit
// between the service's earlier reads and its locked check.
type lockHookStore struct {
	*LabelRepository
	before func()
}

func (s lockHookStore) WithRuleLock(ctx context.Context, fn func(tx model.LabelTx) error) error {
	s.before()
	return s.LabelRepository.WithRuleLock(ctx, fn)
}

// TestDB_ProjectLabelCreate_SerialisedWithMove pins that the label service
// compares a new project label with the namespace its project is in once the
// rule lock is held: a move that commits after the service resolved the
// project, before it took the lock, is seen. Each round creates the label
// through the service while a move runs, once committed in that window and
// once racing freely; the project never ends up in N2 holding a label named
// like one of N2's.
func TestDB_ProjectLabelCreate_SerialisedWithMove(t *testing.T) {
	ctx := context.Background()
	db := dbtest.Migrated(t)
	db.SetMaxOpenConns(40)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)
	admin := &model.AuthInfo{UserID: w.User, GlobalRole: model.RoleAdmin}

	const rounds = 12
	var wg sync.WaitGroup
	errs := make(chan error, 2*rounds)
	projects := make([]uuid.UUID, rounds)
	for i := range projects {
		key := fmt.Sprintf("MOVE%d", i)
		projects[i] = newProject(t, db, w.N1, key)
		name := fmt.Sprintf("moved%d", i)
		w.label(t, db, model.LabelScopeNamespace, &w.N2, name)

		move := func() {
			if _, _, err := r.MoveProject(ctx, projects[i], w.N2); err != nil {
				errs <- fmt.Errorf("moving %s: %w", key, err)
			}
		}
		store := lockHookStore{LabelRepository: r, before: func() {}}
		if i%2 == 0 { // the move commits between the service's read and its lock
			store.before = move
		} else {
			wg.Add(1)
			go func() { defer wg.Done(); move() }()
		}
		svc := service.NewLabelService(service.LabelDeps{Store: store, Projects: NewProjectRepository(db)})
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.Create(ctx, admin, service.LabelScopeRef{Scope: model.LabelScopeProject, ProjectKey: key},
				service.LabelInput{Name: name, Color: "#64748b"})
			if err != nil && !errors.Is(err, model.ErrAlreadyExists) {
				errs <- fmt.Errorf("creating %s in %s: %w", name, key, err)
			}
			if i%2 == 0 && err == nil {
				errs <- fmt.Errorf("round %d: create succeeded after the move committed", i)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	for i, p := range projects {
		moved := projectNamespace(t, db, p) == w.N2
		labelled := countRows(t, db, `SELECT count(*) FROM labels WHERE scope = 'project' AND project_id = $1`, p) > 0
		if moved && labelled {
			t.Errorf("round %d: the project is in N2 and holds a label named like N2's", i)
		}
	}
}

// waitingLocks counts the backends of this test's database that wait for a lock.
func waitingLocks(t *testing.T, db *sql.DB) int {
	t.Helper()
	return countRows(t, db, `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid
		WHERE NOT l.granted AND a.datname = current_database()`)
}

// waitUntil polls cond for up to five seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// raceItemLabelAdd adds label to item with ChangeItemLabels while reach writes
// happen, in the two orders that matter:
//
//   - shrink commits first, then the add runs, as when the service resolved
//     reach before the shrink: the add must fail label_not_applicable.
//   - the add is under way (holding its reach locks, held up on the label row
//     by another transaction) when shrink starts: shrink must wait for it and
//     then strip the label.
//
// shrink makes the label stop reaching the item, leaked reports whether the
// item carries a label it may not, and reset restores the reach between the
// two orders.
func raceItemLabelAdd(t *testing.T, db *sql.DB, r *LabelRepository, item, label uuid.UUID,
	shrink func() error, leaked func() bool, reset func()) {
	t.Helper()
	ctx := context.Background()

	t.Run("shrink committed first", func(t *testing.T) {
		if err := shrink(); err != nil {
			t.Fatalf("shrinking reach: %v", err)
		}
		err := r.ChangeItemLabels(ctx, item, []uuid.UUID{label}, nil, nil)
		if ke := (*model.KeyedError)(nil); !errors.As(err, &ke) || ke.Key != "label_not_applicable" || ke.Params["label"] != label.String() {
			t.Errorf("add after the shrink: %v, want label_not_applicable naming the label", err)
		}
		if leaked() {
			t.Error("the item carries a label that no longer reaches it")
		}
	})

	reset()
	if _, err := db.Exec(`DELETE FROM work_item_labels WHERE work_item_id = $1`, item); err != nil {
		t.Fatal(err)
	}
	t.Run("add under way when shrink starts", func(t *testing.T) {
		hold, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer hold.Rollback() //nolint:errcheck // a no-op after Commit
		if _, err := hold.Exec(`SELECT 1 FROM labels WHERE id = $1 FOR UPDATE`, label); err != nil {
			t.Fatal(err)
		}
		added := make(chan error, 1)
		go func() { added <- r.ChangeItemLabels(ctx, item, []uuid.UUID{label}, nil, nil) }()
		waitUntil(t, "the add to wait on the label row", func() bool { return waitingLocks(t, db) == 1 })

		shrunk := make(chan error, 1)
		go func() { shrunk <- shrink() }()
		// The shrink waits on the add's reach locks (a second waiter); an add
		// without them lets it finish at once.
		waitUntil(t, "the shrink to wait or finish", func() bool { return waitingLocks(t, db) == 2 || len(shrunk) == 1 })
		if err := hold.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-added; err != nil {
			t.Errorf("add: %v", err)
		}
		if err := <-shrunk; err != nil {
			t.Errorf("shrink: %v", err)
		}
		if leaked() {
			t.Error("the item carries a label that no longer reaches it")
		}
	})
}

// TestDB_ChangeItemLabels_RacingUnlink pins that an add of a repository label
// and an unlink of its repository from the item never leave the label behind.
func TestDB_ChangeItemLabels_RacingUnlink(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)
	api := w.label(t, db, model.LabelScopeRepository, &w.R1, "api")
	linkRepo(t, db, w, w.I1, w.R1)

	raceItemLabelAdd(t, db, r, w.I1, api,
		func() error { _, err := r.UnlinkRepo(context.Background(), w.I1, w.R1); return err },
		func() bool {
			return countRows(t, db, `SELECT count(*) FROM work_item_labels WHERE work_item_id = $1 AND label_id = $2`, w.I1, api) > 0
		},
		func() { linkRepo(t, db, w, w.I1, w.R1) })
}

// TestDB_ChangeItemLabels_RacingMove pins the same for an add of a namespace
// label and a move of the item's project to another namespace: the item never
// carries a label of the namespace its project left.
func TestDB_ChangeItemLabels_RacingMove(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewLabelRepository(db)
	blocked := w.label(t, db, model.LabelScopeNamespace, &w.N1, "blocked")

	raceItemLabelAdd(t, db, r, w.I1, blocked,
		func() error {
			clash, _, err := r.MoveProject(context.Background(), w.P1, w.N2)
			if len(clash) > 0 {
				return fmt.Errorf("move refused: %v", clash)
			}
			return err
		},
		func() bool {
			return countRows(t, db, `SELECT count(*) FROM work_item_labels wil JOIN labels l ON l.id = wil.label_id
				JOIN work_items wi ON wi.id = wil.work_item_id JOIN projects p ON p.id = wi.project_id
				WHERE wi.id = $1 AND l.scope = 'namespace' AND l.namespace_id IS DISTINCT FROM p.namespace_id`, w.I1) > 0
		},
		func() {
			if _, _, err := r.MoveProject(context.Background(), w.P1, w.N1); err != nil {
				t.Fatalf("moving P1 back: %v", err)
			}
		})
	// The second order converts the label the add attached into a project copy.
	if n := countRows(t, db, `SELECT count(*) FROM work_item_labels wil JOIN labels l ON l.id = wil.label_id
		WHERE wil.work_item_id = $1 AND l.scope = 'project' AND l.name = 'blocked'`, w.I1); n != 1 {
		t.Errorf("the item carries %d project copies of blocked, want 1", n)
	}
}

// labelFilterWorld seeds the items of the TestDB_LabelFilter_* tests, all in P1:
// A {bug, weaver/tests}, B {bug, loom/tests}, C {wontfix}, D {}.
type labelFilterWorld struct {
	labelWorld
	db                      *sql.DB
	A, B, C, D              uuid.UUID
	bug, weaverTests, wontf uuid.UUID
}

func seedLabelFilterWorld(t *testing.T) labelFilterWorld {
	t.Helper()
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	if _, err := db.Exec(`UPDATE source_repositories SET name = 'weaver' WHERE id = $1`, w.R1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE source_repositories SET name = 'loom' WHERE id = $1`, w.R2); err != nil {
		t.Fatal(err)
	}
	f := labelFilterWorld{labelWorld: w, db: db}
	f.A = w.I1
	f.B, f.C, f.D = extraItem(t, db, w, w.P1, 11), extraItem(t, db, w, w.P1, 12), extraItem(t, db, w, w.P1, 13)
	f.bug = w.label(t, db, model.LabelScopeGlobal, nil, "bug")
	f.weaverTests = w.label(t, db, model.LabelScopeRepository, &w.R1, "tests")
	loomTests := w.label(t, db, model.LabelScopeRepository, &w.R2, "tests")
	f.wontf = w.label(t, db, model.LabelScopeProject, &w.P1, "wontfix")
	attach(t, db, f.A, f.bug)
	attach(t, db, f.A, f.weaverTests)
	attach(t, db, f.B, f.bug)
	attach(t, db, f.B, loomTests)
	attach(t, db, f.C, f.wontf)
	return f
}

// list returns the items of P1 matching the filter, as a set of ids.
func (f labelFilterWorld) list(t *testing.T, filter model.WorkItemFilter) []uuid.UUID {
	t.Helper()
	out, err := NewWorkItemRepository(f.db).List(context.Background(), f.P1, &filter)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	ids := make([]uuid.UUID, len(out.Items))
	for i, it := range out.Items {
		ids[i] = it.ID
	}
	if out.Total != len(ids) {
		t.Errorf("Total = %d for %d items", out.Total, len(ids))
	}
	return ids
}

func TestDB_LabelFilter_All(t *testing.T) {
	f := seedLabelFilterWorld(t)
	requireIDSet(t, "all bug+tests", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{"bug", "tests"}}}), []uuid.UUID{f.A, f.B})
	requireIDSet(t, "all weaver/tests", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{"weaver/tests"}}}), []uuid.UUID{f.A})
	// Names compare case-insensitively on both sides.
	requireIDSet(t, "all BUG (as the handler sends it, as typed)", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{"BUG"}}}), []uuid.UUID{f.A, f.B})
	requireIDSet(t, "any Weaver/TESTS", f.list(t, model.WorkItemFilter{LabelsAny: model.LabelFilterList{Names: []string{"Weaver/TESTS"}}}), []uuid.UUID{f.A})
	requireIDSet(t, "none WONTFIX", f.list(t, model.WorkItemFilter{LabelsNone: model.LabelFilterList{Names: []string{"WONTFIX"}}}), []uuid.UUID{f.A, f.B, f.D})
	if _, err := f.db.Exec(`UPDATE labels SET name = 'BUG' WHERE id = $1`, f.bug); err != nil {
		t.Fatal(err)
	}
	requireIDSet(t, "all bug against a stored BUG", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{"bug"}}}), []uuid.UUID{f.A, f.B})
}

func TestDB_LabelFilter_Any(t *testing.T) {
	f := seedLabelFilterWorld(t)
	requireIDSet(t, "any wontfix, loom/tests", f.list(t, model.WorkItemFilter{LabelsAny: model.LabelFilterList{Names: []string{"wontfix", "loom/tests"}}}), []uuid.UUID{f.B, f.C})
	requireIDSet(t, "any by id and by name", f.list(t, model.WorkItemFilter{LabelsAny: model.LabelFilterList{IDs: []uuid.UUID{f.wontf}, Names: []string{"weaver/tests"}}}), []uuid.UUID{f.A, f.C})
}

func TestDB_LabelFilter_None(t *testing.T) {
	f := seedLabelFilterWorld(t)
	requireIDSet(t, "none bug", f.list(t, model.WorkItemFilter{LabelsNone: model.LabelFilterList{Names: []string{"bug"}}}), []uuid.UUID{f.C, f.D})
	requireIDSet(t, "none by id", f.list(t, model.WorkItemFilter{LabelsNone: model.LabelFilterList{IDs: []uuid.UUID{f.bug}}}), []uuid.UUID{f.C, f.D})
}

func TestDB_LabelFilter_Combined(t *testing.T) {
	f := seedLabelFilterWorld(t)
	got := f.list(t, model.WorkItemFilter{
		LabelsAll:  model.LabelFilterList{Names: []string{"bug"}},
		LabelsNone: model.LabelFilterList{Names: []string{"loom/tests"}},
	})
	requireIDSet(t, "all bug, none loom/tests", got, []uuid.UUID{f.A})
}

func TestDB_LabelFilter_ByID(t *testing.T) {
	f := seedLabelFilterWorld(t)
	requireIDSet(t, "all weaver tests by id", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{IDs: []uuid.UUID{f.weaverTests}}}), []uuid.UUID{f.A})
}

func TestDB_LabelFilter_UnknownNameMatchesNothing(t *testing.T) {
	f := seedLabelFilterWorld(t)
	requireIDSet(t, "all nope", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{"nope"}}}), nil)
	requireIDSet(t, "any nope", f.list(t, model.WorkItemFilter{LabelsAny: model.LabelFilterList{Names: []string{"nope"}}}), nil)
	requireIDSet(t, "none nope keeps everything", f.list(t, model.WorkItemFilter{LabelsNone: model.LabelFilterList{Names: []string{"nope"}}}), []uuid.UUID{f.A, f.B, f.C, f.D})
	requireIDSet(t, "any unknown id", f.list(t, model.WorkItemFilter{LabelsAny: model.LabelFilterList{IDs: []uuid.UUID{uuid.New()}}}), nil)
}

// A name is compared as a whole string: % and _ are not wildcards.
func TestDB_LabelFilter_LiteralNames(t *testing.T) {
	f := seedLabelFilterWorld(t)
	pct := f.label(t, f.db, model.LabelScopeProject, &f.P1, "50%_off")
	other := f.label(t, f.db, model.LabelScopeProject, &f.P1, "50x_off")
	attach(t, f.db, f.C, pct)
	attach(t, f.db, f.D, other)
	requireIDSet(t, "any 50%_off", f.list(t, model.WorkItemFilter{LabelsAny: model.LabelFilterList{Names: []string{"50%_off"}}}), []uuid.UUID{f.C})
	requireIDSet(t, "all 50%_off", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{"50%_off"}}}), []uuid.UUID{f.C})
	requireIDSet(t, "none 50%_off", f.list(t, model.WorkItemFilter{LabelsNone: model.LabelFilterList{Names: []string{"50%_off"}}}), []uuid.UUID{f.A, f.B, f.D})
	requireIDSet(t, "all %", f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{"%"}}}), nil)
}

// A label of a soft-deleted repository is hidden on the item, so a filter agrees:
// it neither matches an include nor excludes the item.
func TestDB_LabelFilter_SoftDeletedRepositoryLabelIsHidden(t *testing.T) {
	f := seedLabelFilterWorld(t)
	ghost := f.label(t, f.db, model.LabelScopeRepository, &f.R3, "ghost")
	attach(t, f.db, f.D, ghost)
	for name, list := range map[string]model.LabelFilterList{
		"by name":      {Names: []string{"ghost"}},
		"by qualified": {Names: []string{"r3/ghost"}},
		"by id":        {IDs: []uuid.UUID{ghost}},
	} {
		requireIDSet(t, "all ghost "+name, f.list(t, model.WorkItemFilter{LabelsAll: list}), nil)
		requireIDSet(t, "any ghost "+name, f.list(t, model.WorkItemFilter{LabelsAny: list}), nil)
		requireIDSet(t, "none ghost "+name, f.list(t, model.WorkItemFilter{LabelsNone: list}), []uuid.UUID{f.A, f.B, f.C, f.D})
	}
}

// Names go to the query as typed and Postgres lower-cases both sides, so a
// non-ASCII name matches in any case whatever Go's case folding would say.
func TestDB_LabelFilter_NonASCIIName(t *testing.T) {
	f := seedLabelFilterWorld(t)
	attach(t, f.db, f.D, f.label(t, f.db, model.LabelScopeProject, &f.P1, "Ünïcode"))
	var pgLower, collate string
	if err := f.db.QueryRow(`SELECT lower('Ünïcode'), datcollate FROM pg_database WHERE datname = current_database()`).Scan(&pgLower, &collate); err != nil {
		t.Fatal(err)
	}
	goLower := strings.ToLower("Ünïcode")
	t.Logf("Go lower = %q, Postgres lower = %q, datcollate = %q", goLower, pgLower, collate)
	requireIDSet(t, "all "+goLower, f.list(t, model.WorkItemFilter{LabelsAll: model.LabelFilterList{Names: []string{goLower}}}), []uuid.UUID{f.D})
	requireIDSet(t, "any ÜNÏCODE", f.list(t, model.WorkItemFilter{LabelsAny: model.LabelFilterList{Names: []string{"ÜNÏCODE"}}}), []uuid.UUID{f.D})
}
