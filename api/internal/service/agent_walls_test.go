package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

func TestRequirePerson(t *testing.T) {
	agent := &model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser, Kind: model.UserKindAgent}
	people := map[string]*model.AuthInfo{
		"a person signed in": {UserID: uuid.New(), GlobalRole: model.RoleUser, Kind: model.UserKindPerson},
		// Loom Agent's user is of the person kind.
		"Loom Agent's key": {UserID: uuid.New(), GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser, Kind: model.UserKindPerson},
	}
	allOn := model.AgentWalls{Merge: true, Push: true, Done: true, Delete: true}

	for _, tc := range []struct {
		act AgentAct
		key string
		// off is every switch on but the act's own; only is the reverse.
		off, only model.AgentWalls
	}{
		{AgentActMerge, "agent_merge_needs_person", model.AgentWalls{Push: true, Done: true, Delete: true}, model.AgentWalls{Merge: true}},
		{AgentActPush, "agent_push_needs_person", model.AgentWalls{Merge: true, Done: true, Delete: true}, model.AgentWalls{Push: true}},
		{AgentActDone, "agent_done_needs_person", model.AgentWalls{Merge: true, Push: true, Delete: true}, model.AgentWalls{Done: true}},
		{AgentActDelete, "agent_delete_needs_person", model.AgentWalls{Merge: true, Push: true, Done: true}, model.AgentWalls{Delete: true}},
	} {
		t.Run(string(tc.act), func(t *testing.T) {
			loaded := func(w model.AgentWalls) *model.Project {
				return &model.Project{ID: uuid.New(), AgentWalls: w, AgentWallsLoaded: true}
			}
			for name, project := range map[string]*model.Project{
				"every switch on":            loaded(allOn),
				"only its own switch on":     loaded(tc.only),
				"no project":                 nil,
				"switches that weren't read": {ID: uuid.New()},
			} {
				err := requirePerson(agent, project, tc.act)
				if key, _ := model.ErrorKey(err); key != tc.key || !errors.Is(err, model.ErrForbidden) {
					t.Errorf("an agent, %s: %v, want a forbidden %s", name, err, tc.key)
				}
				for who, info := range people {
					if err := requirePerson(info, project, tc.act); err != nil {
						t.Errorf("%s, %s: %v, want nil", who, name, err)
					}
				}
			}
			if err := requirePerson(agent, loaded(tc.off), tc.act); err != nil {
				t.Errorf("an agent with the act's switch off: %v, want nil", err)
			}
		})
	}

	t.Run("an unknown act", func(t *testing.T) {
		open := &model.Project{ID: uuid.New(), AgentWallsLoaded: true}
		if err := requirePerson(agent, open, "archive"); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("an agent: %v, want forbidden", err)
		}
	})
}

// A split undoes what it made even when the caller could not delete it by
// asking: the undo is Weaver's, not the agent's.
func TestSplit_AgentKey_UndoRunsWithDeleteWallOn(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(e *splitTestEnv)
	}{
		{"the second create fails", func(e *splitTestEnv) { e.s.itemRepo.createErrOn = e.s.itemRepo.creates + 2 }},
		{"an unlink fails after the relations are made", func(e *splitTestEnv) { e.links.unlinkErrOn = e.links.unlinks + 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := newSplitEnv(t, 2)
			agent := e.user(model.ProjectRoleMember)
			agent.Kind, agent.KeyType = model.UserKindAgent, model.KeyTypeUser
			if err := e.s.svc.Delete(ctx, agent, "TEST", e.original.ItemNumber); splitKey(err) != "agent_delete_needs_person" {
				t.Fatalf("the agent's own delete: %v, want agent_delete_needs_person", err)
			}
			before := e.liveItems()
			tc.fail(e)

			_, err := e.s.svc.Split(ctx, agent, "TEST", e.original.ItemNumber, e.entries())
			if err == nil || splitKey(err) == "work_item_split_incomplete" {
				t.Fatalf("split: %v, want the failure itself, undone", err)
			}
			assertUndone(t, e, before)
		})
	}
}
