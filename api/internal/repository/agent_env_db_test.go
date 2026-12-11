package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.
// They run every query of agent_env.go, and the delete paths of label_reach.go
// and project.go that drop an owner's variables.
//
// Coverage: the queries in agent_env.go need a real database, so
// `make test-api` skips them and its figure for this package understates what
// is tested. Only `make test-db` runs them, and CI does not.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// seedEnvVar inserts a variable directly, as the schema allows it.
func seedEnvVar(t *testing.T, db *sql.DB, scope string, ownerID uuid.UUID, name string) {
	t.Helper()
	col, err := agentEnvOwnerColumn(scope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO agent_env_vars (scope, `+col+`, name, secret, value_enc) VALUES ($1, $2, $3, false, 'v')`,
		scope, ownerID, name); err != nil {
		t.Fatalf("seeding %s variable %q: %v", scope, name, err)
	}
}

func envNames(vars []model.AgentEnvVar) []string {
	out := []string{}
	for _, v := range vars {
		out = append(out, v.Scope+":"+v.Name)
	}
	return out
}

func TestDB_AgentEnv_Constraints(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)

	var pqErr *pq.Error
	_, err := db.Exec(`INSERT INTO agent_env_vars (scope, namespace_id, project_id, name, secret, value_enc) VALUES ('namespace', $1, $2, 'KEY', false, '')`, w.N1, w.P1)
	if !errors.As(err, &pqErr) || pqErr.Code != "23514" {
		t.Errorf("namespace scope with a project_id: err = %v, want check violation 23514", err)
	}
	_, err = db.Exec(`INSERT INTO agent_env_vars (scope, namespace_id, name, secret, value_enc) VALUES ('namespace', $1, '1A', false, '')`, w.N1)
	if !errors.As(err, &pqErr) || pqErr.Code != "23514" {
		t.Errorf("name 1A: err = %v, want check violation 23514", err)
	}

	seedEnvVar(t, db, model.AgentEnvScopeNamespace, w.N1, "KEY")
	_, err = db.Exec(`INSERT INTO agent_env_vars (scope, namespace_id, name, secret, value_enc) VALUES ('namespace', $1, 'KEY', false, '')`, w.N1)
	if !errors.As(err, &pqErr) || pqErr.Code != "23505" {
		t.Errorf("second KEY on N1: err = %v, want unique violation 23505", err)
	}
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P1, "KEY")   // the same name on another owner is fine
	seedEnvVar(t, db, model.AgentEnvScopeNamespace, w.N1, "key") // names are case-sensitive
}

func TestDB_AgentEnv_CRUD(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentEnvRepository(db)
	ctx := context.Background()

	create := func(name, value string) *model.AgentEnvVar {
		t.Helper()
		v := &model.AgentEnvVar{Scope: model.AgentEnvScopeProject, ProjectID: &w.P1, Name: name, Secret: true, ValueEnc: value, CreatedBy: &w.User, UpdatedBy: &w.User}
		if err := r.Create(ctx, v); err != nil {
			t.Fatalf("Create(%s): %v", name, err)
		}
		if v.ID == uuid.Nil || v.CreatedAt.IsZero() || v.UpdatedAt.IsZero() {
			t.Fatalf("Create(%s) left ID or times unset: %+v", name, v)
		}
		return v
	}
	create("B", "enc-b")
	create("A", "enc-a")

	got, err := r.ListByOwner(ctx, model.AgentEnvScopeProject, w.P1)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"project:A", "project:B"}; !slices.Equal(envNames(got), want) {
		t.Fatalf("ListByOwner = %v, want %v", envNames(got), want)
	}
	if got[0].ValueEnc != "enc-a" || !got[0].Secret || got[0].ProjectID == nil || *got[0].ProjectID != w.P1 || got[0].CreatedBy == nil {
		t.Errorf("ListByOwner[0] = %+v", got[0])
	}

	dup := &model.AgentEnvVar{Scope: model.AgentEnvScopeProject, ProjectID: &w.P1, Name: "A", ValueEnc: "x"}
	if err := r.Create(ctx, dup); !errors.Is(err, model.ErrConflict) {
		t.Errorf("Create of a taken name: err = %v, want ErrConflict", err)
	}

	upd := &model.AgentEnvVar{Name: "C", Secret: true, ValueEnc: "enc-b", UpdatedBy: &w.User}
	if err := r.Update(ctx, model.AgentEnvScopeProject, w.P1, "B", upd); err != nil {
		t.Fatalf("Update B->C: %v", err)
	}
	if upd.UpdatedAt.IsZero() {
		t.Error("Update left UpdatedAt unset")
	}
	got, _ = r.ListByOwner(ctx, model.AgentEnvScopeProject, w.P1)
	if want := []string{"project:A", "project:C"}; !slices.Equal(envNames(got), want) || got[1].ValueEnc != "enc-b" {
		t.Errorf("after rename = %v (%+v), want %v with the value kept", envNames(got), got, want)
	}

	if err := r.Update(ctx, model.AgentEnvScopeProject, w.P1, "C", &model.AgentEnvVar{Name: "A", ValueEnc: "x"}); !errors.Is(err, model.ErrConflict) {
		t.Errorf("Update to a taken name: err = %v, want ErrConflict", err)
	}
	if err := r.Update(ctx, model.AgentEnvScopeProject, w.P1, "NOPE", &model.AgentEnvVar{Name: "NOPE", ValueEnc: "x"}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update of an unknown name: err = %v, want ErrNotFound", err)
	}
	if err := r.Delete(ctx, model.AgentEnvScopeProject, w.P1, "NOPE"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete of an unknown name: err = %v, want ErrNotFound", err)
	}
	if err := r.Delete(ctx, model.AgentEnvScopeProject, w.P1, "A"); err != nil {
		t.Errorf("Delete A: %v", err)
	}
	if err := r.Delete(ctx, "bogus", w.P1, "C"); err == nil {
		t.Error("Delete with an unknown scope succeeded")
	}
}

func TestDB_AgentEnv_ListInReach(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentEnvRepository(db)
	ctx := context.Background()

	seedEnvVar(t, db, model.AgentEnvScopeNamespace, w.N1, "N1")
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P1, "P1")
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P2, "P2")
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P4, "P4")
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P5, "P5")
	seedEnvVar(t, db, model.AgentEnvScopeRepository, w.R1, "R1")
	seedEnvVar(t, db, model.AgentEnvScopeRepository, w.R3, "R3")

	tests := []struct {
		name string
		ns   *uuid.UUID
		proj uuid.UUID
		repo *uuid.UUID
		want []string
	}{
		{"namespace, project and repository", &w.N1, w.P1, &w.R1, []string{"namespace:N1", "project:P1", "repository:R1"}},
		{"deleted repository left out", &w.N1, w.P1, &w.R3, []string{"namespace:N1", "project:P1"}},
		{"no namespace, no repository", nil, w.P4, nil, []string{"project:P4"}},
		{"deleted project left out", &w.N1, w.P5, nil, []string{"namespace:N1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.ListInReach(ctx, tt.ns, tt.proj, tt.repo)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(envNames(got), tt.want) {
				t.Errorf("ListInReach = %v, want %v", envNames(got), tt.want)
			}
		})
	}
}

func TestDB_AgentEnv_Candidates(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentEnvRepository(db)

	seedEnvVar(t, db, model.AgentEnvScopeNamespace, w.N1, "A_NS")
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P1, "B_P1")
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P2, "C_P2") // R1 is not assigned to P2
	seedEnvVar(t, db, model.AgentEnvScopeRepository, w.R1, "D_R1")

	got, err := r.Candidates(context.Background(), w.R1, w.N1)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"namespace:A_NS", "project:B_P1"}; !slices.Equal(envNames(got), want) {
		t.Fatalf("Candidates = %v, want %v", envNames(got), want)
	}
	if got[0].ProjectKey != "" || got[1].ProjectKey != "P1" {
		t.Errorf("ProjectKey = %q, %q; want \"\", \"P1\"", got[0].ProjectKey, got[1].ProjectKey)
	}
}

func TestDB_AgentEnv_DefaultNames(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	r := NewAgentEnvRepository(db)
	ctx := context.Background()

	if err := r.ReplaceDefaultNames(ctx, w.R1, []string{"B", "A"}); err != nil {
		t.Fatal(err)
	}
	got, err := r.DefaultNames(ctx, w.R1)
	if err != nil || !slices.Equal(got, []string{"A", "B"}) {
		t.Fatalf("DefaultNames = %v, %v; want [A B]", got, err)
	}
	if err := r.ReplaceDefaultNames(ctx, w.R1, []string{"C"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.DefaultNames(ctx, w.R1); !slices.Equal(got, []string{"C"}) {
		t.Errorf("after replacing = %v, want [C]", got)
	}
	if err := r.ReplaceDefaultNames(ctx, w.R1, []string{}); err != nil {
		t.Fatal(err)
	}
	if got, err := r.DefaultNames(ctx, w.R1); err != nil || len(got) != 0 {
		t.Errorf("after replacing with [] = %v, %v; want empty", got, err)
	}
	if err := r.ReplaceDefaultNames(ctx, w.R1, nil); err != nil {
		t.Errorf("replacing with nil: %v", err)
	}
}

func TestDB_AgentEnv_OwnerDeletesDropVariables(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	env := NewAgentEnvRepository(db)
	ctx := context.Background()

	seedEnvVar(t, db, model.AgentEnvScopeNamespace, w.N1, "N1")
	seedEnvVar(t, db, model.AgentEnvScopeProject, w.P2, "P2")
	seedEnvVar(t, db, model.AgentEnvScopeRepository, w.R1, "R1")
	seedEnvVar(t, db, model.AgentEnvScopeRepository, w.R3, "R3")
	for _, repo := range []uuid.UUID{w.R1, w.R3} {
		if err := env.ReplaceDefaultNames(ctx, repo, []string{"X"}); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := NewLabelRepository(db).DeleteRepo(ctx, w.R1); err != nil {
		t.Fatalf("DeleteRepo(R1): %v", err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM agent_env_vars WHERE repository_id = $1`, w.R1); n != 0 {
		t.Errorf("R1 kept %d variables", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM agent_env_defaults WHERE repository_id = $1`, w.R1); n != 0 {
		t.Errorf("R1 kept %d default names", n)
	}

	if err := NewProjectRepository(db).Delete(ctx, w.P2); err != nil {
		t.Fatalf("Delete(P2): %v", err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM agent_env_vars WHERE project_id = $1`, w.P2); n != 0 {
		t.Errorf("P2 kept %d variables", n)
	}
	if err := NewProjectRepository(db).Delete(ctx, w.P2); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete of a deleted project: err = %v, want ErrNotFound", err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM agent_env_vars WHERE namespace_id = $1`, w.N1); n != 1 {
		t.Errorf("N1 has %d variables, want 1", n)
	}

	if _, err := NewLabelRepository(db).DeleteRepo(ctx, w.R3); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("DeleteRepo of a deleted repository: err = %v, want ErrNotFound", err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM agent_env_vars WHERE repository_id = $1`, w.R3); n != 1 {
		t.Errorf("R3 has %d variables after a refused delete, want 1", n)
	}
	if n := countRows(t, db, `SELECT count(*) FROM agent_env_defaults WHERE repository_id = $1`, w.R3); n != 1 {
		t.Errorf("R3 has %d default names after a refused delete, want 1", n)
	}
}

func TestDB_AgentEnv_SessionByAPIKey(t *testing.T) {
	db := dbtest.Migrated(t)
	w := seedLabelWorld(t, db)
	env := NewAgentEnvRepository(db)
	sessions := NewLoomSessionRepository(db)
	ctx := context.Background()

	var keyID uuid.UUID
	if err := db.QueryRow(`INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, 'agent', 'hash-1', 'wv_1') RETURNING id`, w.User).Scan(&keyID); err != nil {
		t.Fatal(err)
	}
	sess := &model.LoomSession{
		ID: uuid.New(), WorkItemID: w.I1, SourceRepositoryID: &w.R1, LoomWorkspace: "ws", Title: "t",
		Status: model.LoomSessionStarting, EnvNames: []string{"A", "B"},
	}
	if err := sessions.Create(ctx, sess); err != nil {
		t.Fatal(err)
	}
	if err := sessions.SetAPIKey(ctx, sess.ID, keyID); err != nil {
		t.Fatal(err)
	}

	got, err := env.SessionByAPIKey(ctx, keyID)
	if err != nil {
		t.Fatalf("SessionByAPIKey: %v", err)
	}
	if got.RowID != sess.ID || got.ProjectID != w.P1 || got.NamespaceID == nil || *got.NamespaceID != w.N1 ||
		got.RepositoryID == nil || *got.RepositoryID != w.R1 || !slices.Equal(got.EnvNames, []string{"A", "B"}) {
		t.Errorf("SessionByAPIKey = %+v, want row %s, project %s, N1, R1, names [A B]", got, sess.ID, w.P1)
	}

	if _, err := env.SessionByAPIKey(ctx, uuid.New()); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("unknown key: err = %v, want ErrNotFound", err)
	}

	if err := sessions.End(ctx, sess.ID, sess.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := env.SessionByAPIKey(ctx, keyID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("ended session: err = %v, want ErrNotFound", err)
	}

	// A session created with nil EnvNames stores an empty array.
	bare := &model.LoomSession{ID: uuid.New(), WorkItemID: w.I2, LoomWorkspace: "ws", Title: "t", Status: model.LoomSessionStarting}
	if err := sessions.Create(ctx, bare); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, `SELECT count(*) FROM loom_sessions WHERE id = $1 AND env_names = '{}'`, bare.ID); n != 1 {
		t.Errorf("nil EnvNames did not store {}")
	}

	// A session row with no source repository reads back RepositoryID nil.
	var bareKey uuid.UUID
	if err := db.QueryRow(`INSERT INTO api_keys (user_id, name, key_hash, key_prefix) VALUES ($1, 'agent', 'hash-2', 'wv_2') RETURNING id`, w.User).Scan(&bareKey); err != nil {
		t.Fatal(err)
	}
	if err := sessions.SetAPIKey(ctx, bare.ID, bareKey); err != nil {
		t.Fatal(err)
	}
	got, err = env.SessionByAPIKey(ctx, bareKey)
	if err != nil {
		t.Fatalf("SessionByAPIKey without a repository: %v", err)
	}
	if got.RowID != bare.ID || got.ProjectID != w.P2 || got.RepositoryID != nil || got.EnvNames == nil || len(got.EnvNames) != 0 {
		t.Errorf("SessionByAPIKey without a repository = %+v, want row %s, project %s, no repository, names []", got, bare.ID, w.P2)
	}

	// Once the item's project is soft-deleted, its live session's key finds nothing.
	if _, err := db.Exec(`UPDATE projects SET deleted_at = now() WHERE id = $1`, w.P2); err != nil {
		t.Fatal(err)
	}
	if _, err := env.SessionByAPIKey(ctx, bareKey); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("deleted project: err = %v, want ErrNotFound", err)
	}
}
