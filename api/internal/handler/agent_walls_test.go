package handler

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// The acts a project keeps for people, asked for with an agent user's key.

// wallEnv sends requests with real API keys through middleware.Auth into the
// item handler, so an agent is known only by the key's user. The person owns
// project TEST; the agent is a member of it. The project runs on workflow, as an
// agent can't create an item in a project without one.
type wallEnv struct {
	*viaAgentEnv
	workflow  *model.Workflow
	agentID   uuid.UUID
	agentKey  string
	personKey string
}

func newWallEnv(t *testing.T) *wallEnv {
	t.Helper()
	ctx := context.Background()
	env := newWorkItemTestEnv(t, newMockWorkItemRepo())
	users, keys := newMockUserRepo(), newMockAPIKeyRepo()
	auth := service.NewAuthService(users, keys, newMockOAuthAccountRepo(), "test-secret-that-is-at-least-32!", time.Hour, nil)

	addUser := func(id uuid.UUID, kind, raw string) {
		if err := users.Create(ctx, &model.User{ID: id, Email: id.String() + "@test.com", GlobalRole: model.RoleUser, Kind: kind, IsActive: true}); err != nil {
			t.Fatal(err)
		}
		if err := keys.Create(ctx, &model.APIKey{ID: uuid.New(), UserID: &id, Type: model.KeyTypeUser, Name: "key",
			KeyHash: service.HashAPIKey(raw), KeyPrefix: raw[:8]}); err != nil {
			t.Fatal(err)
		}
	}
	e := &wallEnv{agentID: uuid.New(), agentKey: "wvk_agent-users-key", personKey: "wvk_persons-key",
		workflow: &model.Workflow{ID: uuid.New(), Name: "Default",
			Statuses: []model.WorkflowStatus{{Name: "open", Category: model.CategoryTodo, Position: 0}}}}
	if err := env.workflowRepo.Create(ctx, e.workflow); err != nil {
		t.Fatal(err)
	}
	env.projectRepo.projects[env.projectID].DefaultWorkflowID = &e.workflow.ID
	addUser(env.info.UserID, model.UserKindPerson, e.personKey)
	addUser(e.agentID, model.UserKindAgent, e.agentKey)

	h := env.handler
	r := chi.NewRouter()
	r.Use(middleware.Auth(auth, func(*http.Request) bool { return true }))
	r.Route("/api/v1/{namespace}/projects/{projectKey}/items", func(r chi.Router) {
		r.Post("/", h.Create)
		r.Route("/{itemNumber}", func(r chi.Router) {
			r.Patch("/", h.Update)
			r.Delete("/", h.Delete)
			r.Get("/events", h.ListEvents)
			r.Post("/comments", h.CreateComment)
			r.Patch("/comments/{commentId}", h.UpdateComment)
			r.Delete("/comments/{commentId}", h.DeleteComment)
			r.Post("/attachments", h.UploadAttachment)
			r.Delete("/attachments/{attachmentId}", h.DeleteAttachment)
		})
	})
	item := createTestWorkItem(t, h, env.info, env.projectKey)
	e.viaAgentEnv = &viaAgentEnv{t: t, env: env, router: r, jwt: e.personKey, itemNumber: int(item["item_number"].(float64))}
	return e
}

func (e *wallEnv) joinAgent() {
	e.t.Helper()
	if err := e.env.memberRepo.Add(context.Background(), &model.ProjectMember{
		ID: uuid.New(), ProjectID: e.env.projectID, UserID: e.agentID, Role: model.ProjectRoleMember}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *wallEnv) project() *model.Project { return e.env.projectRepo.projects[e.env.projectID] }

// upload attaches a file to the item with token and returns the attachment's id.
func (e *wallEnv) upload(token string) string {
	e.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "a.txt")
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := part.Write([]byte("hello")); err != nil {
		e.t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		e.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, e.itemPath("/attachments"), &body)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return e.data(w, http.StatusCreated)["id"].(string)
}

// wallDeletes are the deletes under an item. make has the agent create what is
// deleted, so only the wall can refuse the agent, and returns its path.
var wallDeletes = []struct {
	name string
	make func(e *wallEnv) string
}{
	{"an item", func(e *wallEnv) string {
		d := e.data(e.do(http.MethodPost, "/api/v1/default/projects/TEST/items/", e.agentKey, `{"type":"task","title":"Mine"}`), http.StatusCreated)
		return "/api/v1/default/projects/TEST/items/" + strconv.Itoa(int(d["item_number"].(float64))) + "/"
	}},
	{"a comment", func(e *wallEnv) string { return e.itemPath("/comments/" + e.comment(e.agentKey, "mine")) }},
	{"an inline comment", func(e *wallEnv) string {
		root, _ := e.inlineThread(e.agentKey)
		return e.itemPath("/comments/" + root["id"].(string))
	}},
	{"an attachment", func(e *wallEnv) string { return e.itemPath("/attachments/" + e.upload(e.agentKey)) }},
}

func TestAgentWalls_DeleteUnderAnItem(t *testing.T) {
	for _, tc := range wallDeletes {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("on", func(t *testing.T) {
				e := newWallEnv(t)
				e.joinAgent()
				e.project().AgentWalls = model.AgentWalls{Delete: true}
				path := tc.make(e)

				assertRefused(t, e.do(http.MethodDelete, path, e.agentKey, ""), http.StatusForbidden, "agent_delete_needs_person")

				// It is still there for a person to delete, whom no wall stops.
				if w := e.do(http.MethodDelete, path, e.personKey, ""); w.Code != http.StatusNoContent {
					t.Errorf("a person's delete: %d %s, want 204", w.Code, w.Body.String())
				}
			})
			t.Run("off", func(t *testing.T) {
				e := newWallEnv(t)
				e.joinAgent()
				e.project().AgentWalls = model.AgentWalls{Merge: true, Push: true, Done: true}
				path := tc.make(e)

				if w := e.do(http.MethodDelete, path, e.agentKey, ""); w.Code != http.StatusNoContent {
					t.Fatalf("the agent's delete: %d %s, want 204", w.Code, w.Body.String())
				}
				if w := e.do(http.MethodDelete, path, e.personKey, ""); w.Code != http.StatusNotFound {
					t.Errorf("deleting it again: %d, want 404", w.Code)
				}
			})
		})
	}
}

// An agent outside the project gets the 404 anyone outside it gets, not a
// refusal that says the project exists.
func TestAgentWalls_OutsiderLearnsNothing(t *testing.T) {
	e := newWallEnv(t)
	comment := e.itemPath("/comments/" + e.comment(e.personKey, "a person's"))
	attachment := e.itemPath("/attachments/" + e.upload(e.personKey))
	for _, path := range []string{e.itemPath("/"), comment, attachment} {
		if w := e.do(http.MethodDelete, path, e.agentKey, ""); w.Code != http.StatusNotFound {
			t.Errorf("DELETE %s: %d %s, want 404", path, w.Code, w.Body.String())
		}
	}
}

// commentInOtherProject makes a second project, whose switches are all on and
// which the agent is a member of and the person is not, and returns the id and
// path of the agent's own comment on an item there.
func (e *wallEnv) commentInOtherProject() (id, path string) {
	e.t.Helper()
	ctx := context.Background()
	other := &model.Project{ID: uuid.New(), Name: "Other", Key: "OTHER", DefaultWorkflowID: &e.workflow.ID}
	if err := e.env.projectRepo.Create(ctx, other); err != nil {
		e.t.Fatal(err)
	}
	e.env.itemRepo.projectKeys[other.ID] = other.Key
	if err := e.env.memberRepo.Add(ctx, &model.ProjectMember{
		ID: uuid.New(), ProjectID: other.ID, UserID: e.agentID, Role: model.ProjectRoleMember}); err != nil {
		e.t.Fatal(err)
	}
	items := "/api/v1/default/projects/OTHER/items/"
	item := e.data(e.do(http.MethodPost, items, e.agentKey, `{"type":"task","title":"Elsewhere"}`), http.StatusCreated)
	comments := items + strconv.Itoa(int(item["item_number"].(float64))) + "/comments"
	id = e.data(e.do(http.MethodPost, comments, e.agentKey, `{"body":"elsewhere"}`), http.StatusCreated)["id"].(string)
	return id, comments + "/" + id
}

// eventCount is the number of events on every item.
func (e *wallEnv) eventCount() int {
	n := 0
	for _, events := range e.env.eventRepo.events {
		n += len(events)
	}
	return n
}

// A comment is deleted only through its own item's URL. Through another's, the
// switch and the roles read would be the wrong project's.
func TestAgentWalls_DeleteCommentThroughAnotherProject(t *testing.T) {
	for _, who := range []string{"the agent who wrote it", "the owner of the project in the URL"} {
		t.Run(who, func(t *testing.T) {
			e := newWallEnv(t)
			e.joinAgent()
			e.project().AgentWalls = model.AgentWalls{}
			id, own := e.commentInOtherProject()
			token := e.agentKey
			if who != "the agent who wrote it" {
				token = e.personKey
			}
			before := e.eventCount()

			if w := e.do(http.MethodDelete, e.itemPath("/comments/"+id), token, ""); w.Code != http.StatusNotFound {
				t.Errorf("status %d: %s, want 404", w.Code, w.Body.String())
			}
			e.stored(id) // fails the test when the comment is gone
			if n := e.eventCount() - before; n != 0 {
				t.Errorf("the refused delete recorded %d events", n)
			}
			assertRefused(t, e.do(http.MethodDelete, own, e.agentKey, ""), http.StatusForbidden, "agent_delete_needs_person")
		})
	}
}

func TestAgentWalls_LandAndPush(t *testing.T) {
	for _, tc := range []struct {
		route, key string
		on, off    model.AgentWalls
		calls      func(l *ashLoom) int
	}{
		{"/land", "agent_merge_needs_person", model.AgentWalls{Merge: true}, model.AgentWalls{Push: true, Done: true, Delete: true},
			func(l *ashLoom) int { return len(l.landHeads) }},
		{"/push", "agent_push_needs_person", model.AgentWalls{Push: true}, model.AgentWalls{Merge: true, Done: true, Delete: true},
			func(l *ashLoom) int { return l.pushCalls }},
	} {
		t.Run(tc.route, func(t *testing.T) {
			e := newASHEnv(t, true)
			person := e.startAgent(t)
			agent := e.user(model.ProjectRoleMember)
			agent.Kind, agent.KeyType, agent.KeyID = model.UserKindAgent, model.KeyTypeUser, uuid.New()
			e.loom.landRaw, e.loom.pushRaw = ashLanded, ashPushed

			e.project.AgentWalls = tc.on
			assertRefused(t, e.serve(http.MethodPost, ashBase+tc.route, "", agent), http.StatusForbidden, tc.key)
			if n := tc.calls(e.loom); n != 0 {
				t.Fatalf("the refused request reached loom %d times", n)
			}
			if w := e.serve(http.MethodPost, ashBase+tc.route, "", person); w.Code != http.StatusOK || tc.calls(e.loom) != 1 {
				t.Errorf("a person with the switch on: %d %s, %d calls; want 200 and 1", w.Code, w.Body.String(), tc.calls(e.loom))
			}

			e.project.AgentWalls = tc.off
			if w := e.serve(http.MethodPost, ashBase+tc.route, "", agent); w.Code != http.StatusOK || tc.calls(e.loom) != 2 {
				t.Errorf("the agent with the switch off: %d %s, %d calls; want 200 and 2", w.Code, w.Body.String(), tc.calls(e.loom))
			}
		})
	}
}

func TestAgentWalls_DeletePullRequestComment(t *testing.T) {
	e := newPRHEnv(t)
	path := e.openedPullRequest(t)
	agent, owner := e.user(model.ProjectRoleMember), e.user(model.ProjectRoleOwner)
	agent.Kind, agent.KeyType, agent.KeyID = model.UserKindAgent, model.KeyTypeUser, uuid.New()
	comment := func() string {
		t.Helper()
		w := e.do(http.MethodPost, path+"/comments", map[string]any{"body": "mine"}, agent)
		if w.Code != http.StatusCreated {
			t.Fatalf("create: %d %s", w.Code, w.Body.String())
		}
		return path + "/comments/" + decodeData(t, w)["id"].(string)
	}

	e.project.AgentWalls = model.AgentWalls{Delete: true}
	refused := comment()
	assertRefused(t, e.do(http.MethodDelete, refused, nil, agent), http.StatusForbidden, "agent_delete_needs_person")
	if len(e.comments.deleted) != 0 {
		t.Fatal("the refused delete deleted the comment")
	}
	if w := e.do(http.MethodDelete, refused, nil, owner); w.Code != http.StatusNoContent {
		t.Errorf("a person with the switch on: %d %s, want 204", w.Code, w.Body.String())
	}

	e.project.AgentWalls = model.AgentWalls{Merge: true, Push: true, Done: true}
	if w := e.do(http.MethodDelete, comment(), nil, agent); w.Code != http.StatusNoContent {
		t.Errorf("the agent with the switch off: %d %s, want 204", w.Code, w.Body.String())
	}
}
