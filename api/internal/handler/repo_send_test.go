package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// The doubles below stand in for the repositories and the hosted copy behind
// the real service.RepoSendService, so each test drives the handler and the
// service together, as a request does.

type rshRepos struct{ repo *model.SourceRepo }

func (f *rshRepos) GetByID(_ context.Context, id uuid.UUID) (*model.SourceRepo, error) {
	if f.repo == nil || f.repo.ID != id {
		return nil, model.ErrNotFound
	}
	return f.repo, nil
}

type rshMembers struct{ member *model.NamespaceMember }

func (f *rshMembers) GetByNamespaceAndUser(context.Context, uuid.UUID, uuid.UUID) (*model.NamespaceMember, error) {
	if f.member == nil {
		return nil, model.ErrNotFound
	}
	return f.member, nil
}

type rshAccess struct{ ok bool }

func (f *rshAccess) UserHasProjectAccess(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return f.ok, nil
}

type rshMirrors struct {
	status map[uuid.UUID]model.SourceRepoMirror
}

func (f *rshMirrors) Statuses(context.Context, []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) {
	return f.status, nil
}

type rshReader struct {
	local, upstream string
	ahead, behind   int
	commits         model.CodeCommitList
	newCommits      model.CodeCommitList
	newCount        int
}

func (f *rshReader) Exists(uuid.UUID) bool    { return true }
func (f *rshReader) HasLayout(uuid.UUID) bool { return true }
func (f *rshReader) BranchTips(_ context.Context, _ uuid.UUID, branch string) (string, string, error) {
	if branch == "gone" {
		return "", "", nil
	}
	return f.local, f.upstream, nil
}
func (f *rshReader) AheadBehind(context.Context, uuid.UUID, string, string) (int, int, error) {
	return f.ahead, f.behind, nil
}
func (f *rshReader) Commits(context.Context, uuid.UUID, string, string) (model.CodeCommitList, error) {
	return f.commits, nil
}
func (f *rshReader) NewBranchCommits(context.Context, uuid.UUID, string) (model.CodeCommitList, int, error) {
	return f.newCommits, f.newCount, nil
}

// rshStore keeps the sends Create is given, and reads the newest back as the
// real store does, with the requester's display name joined in.
type rshStore struct {
	latest  *model.RepoSend // a send from before the test
	created []*model.RepoSend
	name    string
}

func (f *rshStore) Create(_ context.Context, s *model.RepoSend) error {
	s.ID = uuid.New()
	s.RequestedAt = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	f.created = append(f.created, s)
	return nil
}

func (f *rshStore) Latest(context.Context, uuid.UUID, string) (*model.RepoSend, error) {
	if n := len(f.created); n > 0 {
		row := *f.created[n-1]
		row.RequestedByName = f.name
		return &row, nil
	}
	if f.latest == nil {
		return nil, model.ErrNotFound
	}
	return f.latest, nil
}

// rshFixture is a synced GitHub repository with a token whose branch "main" is
// three commits ahead of GitHub's, and an owner of its namespace.
type rshFixture struct {
	repo    *model.SourceRepo
	members *rshMembers
	access  *rshAccess
	mirrors *rshMirrors
	reader  *rshReader
	store   *rshStore
	hosting bool // false: mirroring is off, and the service's Reader is a nil interface
	user    uuid.UUID
}

func rshHash(c string) string { return strings.Repeat(c, 40) }

func newRSHFixture() *rshFixture {
	enc := "enc"
	repo := &model.SourceRepo{
		ID: uuid.New(), NamespaceID: uuid.New(), Provider: model.SourceRepoProviderGitHub,
		URL: "https://github.com/acme/api", TokenEnc: &enc,
	}
	synced := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	authored := time.Date(2026, 12, 16, 8, 0, 0, 0, time.FixedZone("x", 2*3600))
	return &rshFixture{
		repo:    repo,
		members: &rshMembers{member: &model.NamespaceMember{Role: model.NamespaceRoleOwner}},
		access:  &rshAccess{},
		mirrors: &rshMirrors{status: map[uuid.UUID]model.SourceRepoMirror{
			repo.ID: {Status: model.MirrorStatusOK, LastSyncedAt: &synced},
		}},
		reader: &rshReader{
			local: rshHash("a"), upstream: rshHash("b"), ahead: 2,
			commits: model.CodeCommitList{Commits: []model.CodeCommit{
				{Hash: rshHash("a"), Author: "Ada", AuthoredAt: authored, Subject: "third"},
				{Hash: rshHash("c"), Author: "Ada", AuthoredAt: authored, Subject: "second"},
			}},
		},
		store:   &rshStore{name: "Ada Lovelace"},
		hosting: true,
		user:    uuid.New(),
	}
}

// admin is the owner's browser session; key is the same user holding a wvk_ key.
func (f *rshFixture) admin() *model.AuthInfo {
	return &model.AuthInfo{UserID: f.user, GlobalRole: model.RoleUser}
}

func (f *rshFixture) key() *model.AuthInfo {
	return &model.AuthInfo{UserID: f.user, GlobalRole: model.RoleUser, KeyType: model.KeyTypeUser}
}

// do sends a request through a chi router wired like main.go.
func (f *rshFixture) do(info *model.AuthInfo, method, target, body string) *httptest.ResponseRecorder {
	deps := service.RepoSendDeps{
		Repos: &rshRepos{repo: f.repo}, NamespaceMembers: f.members, ProjectAccess: f.access,
		Mirrors: f.mirrors, Sends: f.store,
	}
	if f.hosting {
		deps.Reader = f.reader
	}
	h := NewRepoSendHandler(service.NewRepoSendService(deps))
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if info != nil {
				req = req.WithContext(model.ContextWithAuthInfo(req.Context(), info))
			}
			next.ServeHTTP(w, req)
		})
	})
	r.Route("/api/v1/"+PathRepositories+"/{repoId}", func(r chi.Router) {
		r.Get("/send", h.State)
		r.Post("/send", h.Send)
	})
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func (f *rshFixture) url(query string) string {
	u := "/api/v1/" + PathRepositories + "/" + f.repo.ID.String() + "/send"
	if query != "" {
		u += "?" + query
	}
	return u
}

func (f *rshFixture) get(info *model.AuthInfo, branch string) *httptest.ResponseRecorder {
	return f.do(info, http.MethodGet, f.url("branch="+branch), "")
}

// post sends a request body of the three fields, taking the state the fixture
// has now as what the caller saw.
func (f *rshFixture) post(info *model.AuthInfo, body string) *httptest.ResponseRecorder {
	return f.do(info, http.MethodPost, f.url(""), body)
}

func (f *rshFixture) seen() string {
	up := "null"
	if f.reader.upstream != "" {
		up = `"` + f.reader.upstream + `"`
	}
	return fmt.Sprintf(`{"branch":"main","commit":%q,"upstream_commit":%s}`, f.reader.local, up)
}

func rshData(t *testing.T, w *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d; body %s", w.Code, status, w.Body)
	}
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %s: %v", w.Body, err)
	}
	return resp.Data
}

// rshError reads an error answer: its code, error_key and message.
func rshError(t *testing.T, w *httptest.ResponseRecorder, status int) (code, key, message string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d; body %s", w.Code, status, w.Body)
	}
	var resp struct {
		Error struct {
			Code     string `json:"code"`
			ErrorKey string `json:"error_key"`
			Message  string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decoding %s: %v", w.Body, err)
	}
	return resp.Error.Code, resp.Error.ErrorKey, resp.Error.Message
}

func rshWantKey(t *testing.T, w *httptest.ResponseRecorder, status int, wantKey string) {
	t.Helper()
	if _, key, _ := rshError(t, w, status); key != wantKey {
		t.Errorf("error_key = %q, want %q", key, wantKey)
	}
}

func TestRepoSend_GetState(t *testing.T) {
	t.Run("ahead has every field of the spec's example", func(t *testing.T) {
		f := newRSHFixture()
		data := rshData(t, f.get(f.admin(), "main"), http.StatusOK)
		want := map[string]any{
			"branch": "main", "commit": rshHash("a"), "upstream_commit": rshHash("b"),
			"relation": "ahead", "ahead": float64(2), "behind": float64(0),
			"commits_truncated": false, "synced_at": "2026-12-17T09:00:00Z",
			"may_send": true, "blocked": nil, "send": nil,
		}
		for k, v := range want {
			got, present := data[k]
			if !present {
				t.Errorf("%s is missing", k)
			} else if got != v {
				t.Errorf("%s = %v, want %v", k, got, v)
			}
		}
		if len(data) != len(want)+1 { // and commits
			t.Errorf("data has %d fields: %v", len(data), data)
		}
		commits, _ := data["commits"].([]any)
		if len(commits) != 2 {
			t.Fatalf("commits = %v, want 2", data["commits"])
		}
		wantCommit := map[string]any{
			"hash": rshHash("a"), "author": "Ada", "authored_at": "2026-12-16T06:00:00Z", "subject": "third",
		}
		first, _ := commits[0].(map[string]any)
		if len(first) != len(wantCommit) {
			t.Errorf("commit has %d fields: %v", len(first), first)
		}
		for k, v := range wantCommit {
			if first[k] != v {
				t.Errorf("commits[0].%s = %v, want %v", k, first[k], v)
			}
		}
	})

	t.Run("a new branch has a null upstream_commit", func(t *testing.T) {
		f := newRSHFixture()
		f.reader.upstream = ""
		f.reader.newCommits, f.reader.newCount = f.reader.commits, 2
		data := rshData(t, f.get(f.admin(), "main"), http.StatusOK)
		if v, present := data["upstream_commit"]; !present || v != nil {
			t.Errorf("upstream_commit = %v (present %v), want null", v, present)
		}
		if data["relation"] != "new" || data["ahead"] != float64(2) {
			t.Errorf("relation = %v, ahead = %v", data["relation"], data["ahead"])
		}
	})

	t.Run("a repository from another provider is blocked with nothing about the branch", func(t *testing.T) {
		f := newRSHFixture()
		f.repo.Provider = model.SourceRepoProviderGeneric
		data := rshData(t, f.get(f.admin(), "main"), http.StatusOK)
		for _, k := range []string{"commit", "upstream_commit", "relation", "synced_at", "send"} {
			if v, present := data[k]; !present || v != nil {
				t.Errorf("%s = %v (present %v), want null", k, v, present)
			}
		}
		if data["blocked"] != model.SendErrProviderUnsupported {
			t.Errorf("blocked = %v", data["blocked"])
		}
		if commits, ok := data["commits"].([]any); !ok || len(commits) != 0 {
			t.Errorf("commits = %v, want []", data["commits"])
		}
		if data["ahead"] != float64(0) || data["behind"] != float64(0) {
			t.Errorf("ahead = %v, behind = %v", data["ahead"], data["behind"])
		}
	})

	t.Run("a diverged branch says why it is blocked", func(t *testing.T) {
		f := newRSHFixture()
		f.reader.ahead, f.reader.behind = 1, 1
		data := rshData(t, f.get(f.admin(), "main"), http.StatusOK)
		if data["blocked"] != model.SendErrDiverged || data["relation"] != "diverged" {
			t.Errorf("blocked = %v, relation = %v", data["blocked"], data["relation"])
		}
	})

	t.Run("the branch's latest send", func(t *testing.T) {
		f := newRSHFixture()
		other := uuid.New()
		key, detail := model.SendErrRefused, "remote: GH013: Repository rule violations found"
		finished := time.Date(2026, 12, 17, 9, 30, 0, 0, time.FixedZone("x", 3600))
		f.store.latest = &model.RepoSend{
			ID: uuid.New(), State: model.RepoSendFailed, Commit: rshHash("d"),
			ErrorKey: &key, Detail: detail, RequestedBy: &other, RequestedByName: "Grace",
			RequestedAt: time.Date(2026, 12, 17, 9, 20, 0, 0, time.UTC), FinishedAt: &finished,
		}

		data := rshData(t, f.get(f.admin(), "main"), http.StatusOK)
		send, _ := data["send"].(map[string]any)
		if send == nil {
			t.Fatalf("send = %v", data["send"])
		}
		want := map[string]any{
			"id": f.store.latest.ID.String(), "state": "failed", "commit": rshHash("d"),
			"error_key": key, "detail": detail,
			"requested_by": map[string]any{"id": other.String(), "display_name": "Grace"},
			"requested_at": "2026-12-17T09:20:00Z", "finished_at": "2026-12-17T08:30:00Z",
		}
		if len(send) != len(want) {
			t.Errorf("send has %d fields: %v", len(send), send)
		}
		for k, v := range want {
			if fmt.Sprint(send[k]) != fmt.Sprint(v) {
				t.Errorf("send.%s = %v, want %v", k, send[k], v)
			}
		}

		// A plain namespace member may read the state, and gets no detail.
		f.members.member = &model.NamespaceMember{Role: model.NamespaceRoleMember}
		data = rshData(t, f.get(f.admin(), "main"), http.StatusOK)
		send, _ = data["send"].(map[string]any)
		if send == nil || send["error_key"] != key {
			t.Fatalf("send = %v, want the send without its detail", data["send"])
		}
		if _, present := send["detail"]; present {
			t.Errorf("a caller who may not send saw detail %v", send["detail"])
		}
		if data["may_send"] != false {
			t.Errorf("may_send = %v", data["may_send"])
		}
	})

	t.Run("a send with no detail and no requester", func(t *testing.T) {
		f := newRSHFixture()
		f.store.latest = &model.RepoSend{
			ID: uuid.New(), State: model.RepoSendSent, Commit: rshHash("d"),
			RequestedAt: time.Date(2026, 12, 17, 9, 20, 0, 0, time.UTC),
		}
		send, _ := rshData(t, f.get(f.admin(), "main"), http.StatusOK)["send"].(map[string]any)
		if send == nil {
			t.Fatal("no send")
		}
		if _, present := send["detail"]; present {
			t.Errorf("an empty detail was sent: %v", send["detail"])
		}
		for _, k := range []string{"requested_by", "error_key", "finished_at"} {
			if v, present := send[k]; !present || v != nil {
				t.Errorf("%s = %v (present %v), want null", k, v, present)
			}
		}
	})

	t.Run("a user key reads the state and may not send", func(t *testing.T) {
		f := newRSHFixture()
		data := rshData(t, f.get(f.key(), "main"), http.StatusOK)
		if data["may_send"] != false {
			t.Errorf("may_send = %v, want false", data["may_send"])
		}
	})

	t.Run("a project member reads it", func(t *testing.T) {
		f := newRSHFixture()
		f.members.member, f.access.ok = nil, true
		data := rshData(t, f.get(f.admin(), "main"), http.StatusOK)
		if data["may_send"] != false {
			t.Errorf("may_send = %v, want false", data["may_send"])
		}
	})

	t.Run("refusals", func(t *testing.T) {
		f := newRSHFixture()
		if code, key, _ := rshError(t, f.do(f.admin(), http.MethodGet, f.url(""), ""), http.StatusBadRequest); code != CodeValidationError || key != "invalid_ref" {
			t.Errorf("a missing branch: code %q, key %q", code, key)
		}
		rshWantKey(t, f.get(f.admin(), "+main"), http.StatusBadRequest, "invalid_ref")

		_, _, msg := rshError(t, f.do(f.admin(), http.MethodGet, "/api/v1/"+PathRepositories+"/"+uuid.NewString()+"/send?branch=main", ""), http.StatusNotFound)
		if msg != "repository not found" {
			t.Errorf("an unknown repository: message %q", msg)
		}
		_, _, msg = rshError(t, f.do(f.admin(), http.MethodGet, "/api/v1/"+PathRepositories+"/not-a-uuid/send?branch=main", ""), http.StatusNotFound)
		if msg != "repository not found" {
			t.Errorf("a malformed id: message %q", msg)
		}
		f.members.member = nil
		_, _, msg = rshError(t, f.get(f.admin(), "main"), http.StatusNotFound)
		if msg != "repository not found" {
			t.Errorf("a stranger: message %q", msg)
		}
		rshError(t, f.get(nil, "main"), http.StatusUnauthorized)
	})

	t.Run("a branch Weaver lacks", func(t *testing.T) {
		f := newRSHFixture()
		rshWantKey(t, f.get(f.admin(), "gone"), http.StatusNotFound, model.SendErrBranchNotFound)
	})

	t.Run("hosting off", func(t *testing.T) {
		f := newRSHFixture()
		f.hosting = false
		rshWantKey(t, f.get(f.admin(), "main"), http.StatusServiceUnavailable, "mirror_unavailable")
	})
}

func TestRepoSend_Post(t *testing.T) {
	t.Run("a namespace admin's request is accepted", func(t *testing.T) {
		f := newRSHFixture()
		f.members.member.Role = model.NamespaceRoleAdmin
		data := rshData(t, f.post(f.admin(), f.seen()), http.StatusAccepted)
		if len(f.store.created) != 1 {
			t.Fatalf("Create called %d times", len(f.store.created))
		}
		made := f.store.created[0]
		if made.Branch != "main" || made.Commit != rshHash("a") || made.ExpectedUpstream == nil || *made.ExpectedUpstream != rshHash("b") {
			t.Errorf("created %+v", made)
		}
		want := map[string]any{
			"id": made.ID.String(), "state": "pending", "commit": rshHash("a"),
			"error_key": nil, "finished_at": nil, "requested_at": "2026-12-17T10:00:00Z",
			"requested_by": map[string]any{"id": f.user.String(), "display_name": "Ada Lovelace"},
		}
		if len(data) != len(want) {
			t.Errorf("data has %d fields: %v", len(data), data)
		}
		for k, v := range want {
			if fmt.Sprint(data[k]) != fmt.Sprint(v) {
				t.Errorf("%s = %v, want %v", k, data[k], v)
			}
		}
	})

	t.Run("a new branch is sent with a null upstream_commit", func(t *testing.T) {
		f := newRSHFixture()
		f.reader.upstream = ""
		f.reader.newCommits, f.reader.newCount = f.reader.commits, 2
		rshData(t, f.post(f.admin(), f.seen()), http.StatusAccepted)
		if len(f.store.created) != 1 || f.store.created[0].ExpectedUpstream != nil {
			t.Errorf("created %+v", f.store.created)
		}
	})

	t.Run("a second request while the first is pending", func(t *testing.T) {
		f := newRSHFixture()
		rshData(t, f.post(f.admin(), f.seen()), http.StatusAccepted)
		rshWantKey(t, f.post(f.admin(), f.seen()), http.StatusConflict, model.SendErrInProgress)
		if len(f.store.created) != 1 {
			t.Errorf("Create called %d times", len(f.store.created))
		}
	})

	t.Run("a user key of the same admin", func(t *testing.T) {
		f := newRSHFixture()
		rshWantKey(t, f.post(f.key(), f.seen()), http.StatusForbidden, model.SendErrRequiresSignIn)
		if len(f.store.created) != 0 {
			t.Errorf("Create called %d times", len(f.store.created))
		}
	})

	t.Run("a project member who is not an owner or admin", func(t *testing.T) {
		f := newRSHFixture()
		f.members.member, f.access.ok = nil, true
		code, key, _ := rshError(t, f.post(f.admin(), f.seen()), http.StatusForbidden)
		if code != CodeForbidden || key != "" {
			t.Errorf("code %q, key %q", code, key)
		}
		f.members.member = &model.NamespaceMember{Role: model.NamespaceRoleMember}
		rshError(t, f.post(f.admin(), f.seen()), http.StatusForbidden)
		if len(f.store.created) != 0 {
			t.Errorf("Create called %d times", len(f.store.created))
		}
	})

	t.Run("a stranger", func(t *testing.T) {
		f := newRSHFixture()
		f.members.member = nil
		_, _, msg := rshError(t, f.post(f.admin(), f.seen()), http.StatusNotFound)
		if msg != "repository not found" {
			t.Errorf("message %q", msg)
		}
	})

	t.Run("the 409s", func(t *testing.T) {
		tests := []struct {
			name  string
			setup func(f *rshFixture)
			body  func(f *rshFixture) string
			key   string
		}{
			{"stale commit", nil, func(f *rshFixture) string {
				return fmt.Sprintf(`{"branch":"main","commit":%q,"upstream_commit":%q}`, rshHash("e"), f.reader.upstream)
			}, model.SendErrBranchMoved},
			{"stale upstream_commit", nil, func(f *rshFixture) string {
				return fmt.Sprintf(`{"branch":"main","commit":%q,"upstream_commit":%q}`, f.reader.local, rshHash("e"))
			}, model.SendErrUpstreamMoved},
			{"upstream_commit null but GitHub has the branch", nil, func(f *rshFixture) string {
				return fmt.Sprintf(`{"branch":"main","commit":%q,"upstream_commit":null}`, f.reader.local)
			}, model.SendErrUpstreamMoved},
			{"diverged", func(f *rshFixture) { f.reader.ahead, f.reader.behind = 1, 1 }, nil, model.SendErrDiverged},
			{"same", func(f *rshFixture) { f.reader.upstream = f.reader.local }, nil, model.SendErrNothingToSend},
			{"behind", func(f *rshFixture) { f.reader.ahead, f.reader.behind = 0, 2 }, nil, model.SendErrNothingToSend},
			{"another provider", func(f *rshFixture) { f.repo.Provider = model.SourceRepoProviderGeneric }, nil, model.SendErrProviderUnsupported},
			{"no credential", func(f *rshFixture) { f.repo.TokenEnc = nil }, nil, model.SendErrNoCredential},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				f := newRSHFixture()
				if tc.setup != nil {
					tc.setup(f)
				}
				body := f.seen()
				if tc.body != nil {
					body = tc.body(f)
				}
				rshWantKey(t, f.post(f.admin(), body), http.StatusConflict, tc.key)
				if len(f.store.created) != 0 {
					t.Errorf("Create called %d times", len(f.store.created))
				}
			})
		}
	})

	t.Run("malformed requests", func(t *testing.T) {
		f := newRSHFixture()
		rshWantKey(t, f.post(f.admin(), `{"branch":"+main","commit":"abc"}`), http.StatusBadRequest, "invalid_ref")

		// A malformed commit has no key; it is a plain validation error.
		code, key, msg := rshError(t, f.post(f.admin(), `{"branch":"main","commit":"abc"}`), http.StatusBadRequest)
		if code != CodeValidationError || key != "" || !strings.Contains(msg, "commit") {
			t.Errorf("a malformed commit: code %q, key %q, message %q", code, key, msg)
		}
		code, _, _ = rshError(t, f.post(f.admin(), `{"branch":"main","commit":"`+rshHash("a")+`","upstream_commit":"abc"}`), http.StatusBadRequest)
		if code != CodeValidationError {
			t.Errorf("a malformed upstream_commit: code %q", code)
		}
		for _, body := range []string{`not json`, ``, `[]`} {
			if code, _, _ := rshError(t, f.post(f.admin(), body), http.StatusBadRequest); code != CodeValidationError {
				t.Errorf("body %q: code %q", body, code)
			}
		}
		if len(f.store.created) != 0 {
			t.Errorf("Create called %d times", len(f.store.created))
		}
	})

	t.Run("hosting off", func(t *testing.T) {
		f := newRSHFixture()
		f.hosting = false
		rshWantKey(t, f.post(f.admin(), f.seen()), http.StatusServiceUnavailable, "mirror_unavailable")
	})
}

// failingSend is a RepoSendServicer whose calls fail with err, to reach the
// answers a real service gives only on a fault.
type failingSend struct{ err error }

func (f failingSend) State(context.Context, *model.AuthInfo, uuid.UUID, string) (*service.RepoSendState, error) {
	return nil, f.err
}

func (f failingSend) Request(context.Context, *model.AuthInfo, uuid.UUID, service.RepoSendInput) (*model.RepoSend, error) {
	return nil, f.err
}

func TestRepoSend_UnexpectedErrorIsA500WithoutItsText(t *testing.T) {
	h := NewRepoSendHandler(failingSend{err: errors.New("pq: password=hunter2")})
	r := chi.NewRouter()
	r.Post("/send/{repoId}", func(w http.ResponseWriter, req *http.Request) {
		h.Send(w, req.WithContext(model.ContextWithAuthInfo(req.Context(), &model.AuthInfo{UserID: uuid.New()})))
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/send/"+uuid.NewString(), strings.NewReader(`{"branch":"main"}`)))
	if _, _, msg := rshError(t, w, http.StatusInternalServerError); strings.Contains(msg, "hunter2") {
		t.Errorf("message %q leaks the error", msg)
	}
}
