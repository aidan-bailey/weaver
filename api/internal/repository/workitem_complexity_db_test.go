package repository

// A TestDB_* test: `go test` skips it without WEAVER_TEST_DATABASE_URL, and
// `make test-db` runs it. It sends the complexity filter and sort through
// WorkItemRepository.List to a real Postgres, which no mock-based test does.

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/database/dbtest"
	"github.com/aidan-bailey/weaver/internal/model"
)

const complexityUnset = "unset"

// seedComplexityItems inserts one project with items at each level and three
// unset, and returns the project id.
func seedComplexityItems(t *testing.T, r *WorkItemRepository) uuid.UUID {
	t.Helper()
	var userID, projectID uuid.UUID
	if err := r.db.QueryRow(`INSERT INTO users (email, display_name) VALUES ('seed@example.com', 'Seed') RETURNING id`).Scan(&userID); err != nil {
		t.Fatalf("seeding user: %v", err)
	}
	if err := r.db.QueryRow(`INSERT INTO projects (name, key) VALUES ('CX', 'CX') RETURNING id`).Scan(&projectID); err != nil {
		t.Fatalf("seeding project: %v", err)
	}
	levels := []*string{
		levelPtr(model.ComplexityHigh), nil, levelPtr(model.ComplexityLow), nil,
		levelPtr(model.ComplexityXHigh), levelPtr(model.ComplexityMedium), nil,
	}
	for i, level := range levels {
		if _, err := r.db.Exec(`INSERT INTO work_items (project_id, item_number, display_id, type, title, reporter_id, complexity)
			VALUES ($1, $2, $3, 'task', 'seed', $4, $5)`,
			projectID, i+1, fmt.Sprintf("CX-%d", i+1), userID, level); err != nil {
			t.Fatalf("seeding item %d: %v", i+1, err)
		}
	}
	return projectID
}

func levelPtr(s string) *string { return &s }

func complexityOf(item model.WorkItem) string {
	if item.Complexity == nil {
		return complexityUnset
	}
	return *item.Complexity
}

// pageComplexities pages List two items at a time and returns the item ids and
// complexities in the order they came.
func pageComplexities(t *testing.T, r *WorkItemRepository, projectID uuid.UUID, order string) ([]uuid.UUID, []string) {
	t.Helper()
	var ids []uuid.UUID
	var levels []string
	filter := &model.WorkItemFilter{Sort: "complexity", Order: order, Limit: 2}
	for pages := 0; pages < 10; pages++ {
		list, err := r.List(context.Background(), projectID, filter)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		for _, item := range list.Items {
			ids = append(ids, item.ID)
			levels = append(levels, complexityOf(item))
		}
		if !list.HasMore {
			return ids, levels
		}
		last := list.Items[len(list.Items)-1].ID
		filter.Cursor = &last
	}
	t.Fatal("List kept reporting more pages")
	return nil, nil
}

func TestDB_WorkItemList_SortByComplexityPagesThroughUnset(t *testing.T) {
	r := NewWorkItemRepository(dbtest.Migrated(t))
	projectID := seedComplexityItems(t, r)

	for _, tc := range []struct {
		order string
		want  []string
	}{
		{"asc", []string{"low", "medium", "high", "xhigh", complexityUnset, complexityUnset, complexityUnset}},
		{"desc", []string{"xhigh", "high", "medium", "low", complexityUnset, complexityUnset, complexityUnset}},
	} {
		t.Run(tc.order, func(t *testing.T) {
			ids, levels := pageComplexities(t, r, projectID, tc.order)
			if !slices.Equal(levels, tc.want) {
				t.Errorf("complexities = %v, want %v", levels, tc.want)
			}
			seen := map[uuid.UUID]bool{}
			for _, id := range ids {
				if seen[id] {
					t.Errorf("item %s appeared twice", id)
				}
				seen[id] = true
			}
			if len(seen) != 7 {
				t.Errorf("saw %d distinct items, want 7", len(seen))
			}
		})
	}
}

func TestDB_WorkItemList_ComplexityFilter(t *testing.T) {
	r := NewWorkItemRepository(dbtest.Migrated(t))
	projectID := seedComplexityItems(t, r)

	for _, tc := range []struct {
		name   string
		filter model.WorkItemFilter
		want   []string
	}{
		{"levels and none", model.WorkItemFilter{Complexities: []string{"high"}, ComplexityNone: true},
			[]string{"high", complexityUnset, complexityUnset, complexityUnset}},
		{"levels only", model.WorkItemFilter{Complexities: []string{"low", "xhigh"}}, []string{"low", "xhigh"}},
		{"none only", model.WorkItemFilter{ComplexityNone: true}, []string{complexityUnset, complexityUnset, complexityUnset}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filter := tc.filter
			filter.Sort, filter.Order = "complexity", "asc"
			list, err := r.List(context.Background(), projectID, &filter)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			var got []string
			for _, item := range list.Items {
				got = append(got, complexityOf(item))
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("complexities = %v, want %v", got, tc.want)
			}
			if list.Total != len(tc.want) {
				t.Errorf("Total = %d, want %d", list.Total, len(tc.want))
			}
		})
	}
}
