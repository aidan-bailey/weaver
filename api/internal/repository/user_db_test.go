package repository

// The tests in this file need Postgres: they are TestDB_* tests, which
// `go test` skips without WEAVER_TEST_DATABASE_URL and `make test-db` runs.

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

// The user search names the namespaces a person belongs to: the ones they are
// a member of, and the ones they work on a project in, the latter only where
// the caller can see the namespace.
func TestDB_SearchUsers_NamespacesOfAPerson(t *testing.T) {
	db := dbtest.Migrated(t)
	ctx := context.Background()
	w := seedLabelWorld(t, db)

	user := func(name string) uuid.UUID {
		t.Helper()
		return insertPushUser(t, db, name+"@example.com")
	}
	join := func(project uuid.UUID, users ...uuid.UUID) {
		t.Helper()
		for _, u := range users {
			runSQL(t, db, `INSERT INTO project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, project, u)
		}
	}
	member := func(namespace uuid.UUID, u uuid.UUID) {
		t.Helper()
		runSQL(t, db, `INSERT INTO namespace_members (namespace_id, user_id, role) VALUES ($1, $2, 'member')`, namespace, u)
	}

	// P4, in no namespace, is what each caller shares with the people they look for.
	inN1, outsideN1, admin := user("caller-in-n1"), user("caller-outside-n1"), user("caller-admin")
	runSQL(t, db, `UPDATE users SET global_role = 'admin' WHERE id = $1`, admin)
	sibling, listed, both, gone, nobody := user("sibling"), user("listed"), user("both"), user("gone"), user("nobody")
	join(w.P4, inN1, outsideN1, admin, sibling, listed, both, gone, nobody)
	join(w.P1, inN1)
	join(w.P2, sibling, both) // another project of N1 than the caller's
	join(w.P3, both)          // in N2, which only the admin can see
	join(w.P5, gone)          // in N1, deleted
	member(w.N1, both)
	member(w.N2, listed)
	inactive, stranger := user("inactive"), user("stranger")
	join(w.P4, inactive)
	runSQL(t, db, `UPDATE users SET is_active = false WHERE id = $1`, inactive)
	join(w.P2, stranger) // shares no project with a caller

	repo := NewUserRepository(db)
	for _, tc := range []struct {
		caller string
		id     uuid.UUID
		want   map[uuid.UUID][]string
	}{
		{"in N1", inN1, map[uuid.UUID][]string{sibling: {"n1"}, listed: {"n2"}, both: {"n1"}, gone: {}, nobody: {}}},
		{"outside N1", outsideN1, map[uuid.UUID][]string{sibling: {}, listed: {"n2"}, both: {"n1"}, gone: {}, nobody: {}}},
		{"admin", admin, map[uuid.UUID][]string{sibling: {"n1"}, listed: {"n2"}, both: {"n1", "n2"}, gone: {}, nobody: {}}},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			found, err := repo.Search(ctx, tc.id, "")
			if err != nil {
				t.Fatal(err)
			}
			byID := make(map[uuid.UUID]model.UserWithNamespaces, len(found))
			for _, u := range found {
				byID[u.ID] = u
			}
			for id, want := range tc.want {
				u, ok := byID[id]
				if !ok {
					t.Errorf("person %s is not found", id)
					continue
				}
				if !slices.Equal(u.NamespaceSlugs, want) {
					t.Errorf("%s: namespaces %v, want %v", u.Email, u.NamespaceSlugs, want)
				}
			}
			for name, id := range map[string]uuid.UUID{"the caller": tc.id, "an inactive person": inactive, "someone who shares no project": stranger} {
				if _, ok := byID[id]; ok {
					t.Errorf("%s is found", name)
				}
			}
			if len(found) != 7 {
				t.Errorf("found %d people, want the 5 and the 2 other callers, each once", len(found))
			}
		})
	}

	t.Run("by name", func(t *testing.T) {
		found, err := repo.Search(ctx, inN1, "SIBL")
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 1 || found[0].ID != sibling {
			t.Errorf("found %v, want the sibling alone", found)
		}
	})
}
