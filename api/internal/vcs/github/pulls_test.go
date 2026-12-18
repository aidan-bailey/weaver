package github

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/vcs"
)

const pullFixture = `{"number":7,"html_url":"https://github.com/acme/api/pull/7","title":"Fix it","state":"open",
	"merged":false,"merged_at":null,"merge_commit_sha":null,"mergeable":null,"mergeable_state":"unknown",
	"head":{"sha":"abc123","ref":"feat/x"},"base":{"ref":"main"},"updated_at":"2026-12-01T10:30:00+02:00"}`

func newTestPullsClient(t *testing.T, h http.HandlerFunc) *PullsClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewPullsClient(srv.URL, srv.Client())
}

func strPtr(s string) *string { return &s }

// pullCalls is every method of PullsClient, each called with a token that
// would be accepted, so a test can run them all against one server.
var pullCalls = map[string]func(c *PullsClient, token string) error{
	"list": func(c *PullsClient, token string) error {
		_, err := c.List(context.Background(), testRepoURL, token, PullListQuery{})
		return err
	},
	"get": func(c *PullsClient, token string) error {
		_, _, err := c.Get(context.Background(), testRepoURL, token, 7)
		return err
	},
	"create": func(c *PullsClient, token string) error {
		_, _, err := c.Create(context.Background(), testRepoURL, token, PullCreate{Title: "t", Head: "b", Base: "main"})
		return err
	},
	"patch": func(c *PullsClient, token string) error {
		_, _, err := c.Patch(context.Background(), testRepoURL, token, 7, model.GitHubPullPatch{State: strPtr("closed")})
		return err
	},
	"merge": func(c *PullsClient, token string) error {
		_, _, err := c.Merge(context.Background(), testRepoURL, token, 7, PullMerge{SHA: "abc123"})
		return err
	},
}

func TestPullsClient_SendsOnlyListedRequests(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.Path)
		mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/api/pulls":
			writeJSON(w, `[`+pullFixture+`]`)
		case r.Method == http.MethodPut:
			writeJSON(w, `{"sha":"m","merged":true}`)
		default:
			writeJSON(w, pullFixture)
		}
	})
	for _, name := range []string{"list", "get", "create", "patch", "merge"} {
		if err := pullCalls[name](c, "tok"); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	want := []string{
		"GET /repos/acme/api/pulls",
		"GET /repos/acme/api/pulls/7",
		"POST /repos/acme/api/pulls",
		"PATCH /repos/acme/api/pulls/7",
		"PUT /repos/acme/api/pulls/7/merge",
	}
	if strings.Join(requests, "\n") != strings.Join(want, "\n") {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
}

func TestPullsClient_SendsHeadersAndBodies(t *testing.T) {
	type seen struct {
		hdr  http.Header
		body string
	}
	var mu sync.Mutex
	got := map[string]seen{}
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got[r.Method] = seen{hdr: r.Header.Clone(), body: string(b)}
		mu.Unlock()
		writeJSON(w, pullFixture)
	})
	if err := pullCalls["create"](c, "tok"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Create(context.Background(), testRepoURL, "tok", PullCreate{Title: "T", Head: "h", Base: "main", Body: "B"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Patch(context.Background(), testRepoURL, "tok", 7, model.GitHubPullPatch{Title: strPtr("New")}); err != nil {
		t.Fatal(err)
	}

	post := got[http.MethodPost]
	if post.body != `{"title":"T","head":"h","base":"main","body":"B"}` {
		t.Errorf("create body = %s", post.body)
	}
	for k, want := range map[string]string{
		"Authorization":        "Bearer tok",
		"Accept":               "application/vnd.github+json",
		"X-GitHub-Api-Version": apiVersion,
		"User-Agent":           "Weaver",
		"Content-Type":         "application/json",
	} {
		if v := post.hdr.Get(k); v != want {
			t.Errorf("%s = %q, want %q", k, v, want)
		}
	}
	if body := got[http.MethodPatch].body; body != `{"title":"New"}` {
		t.Errorf("patch body = %s, want only the field that is set", body)
	}
}

func TestPullsClient_EmptyTokenSendsNothing(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		writeJSON(w, `{}`)
	})
	for name, call := range pullCalls {
		if err := call(c, ""); !errors.Is(err, vcs.ErrNoToken) {
			t.Errorf("%s: err = %v, want ErrNoToken", name, err)
		}
	}
	if hits != 0 {
		t.Fatalf("server saw %d requests, want none", hits)
	}
}

func TestPullsClient_InvalidURLSendsNothing(t *testing.T) {
	hits := 0
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) { hits++ })
	_, _, err := c.Get(context.Background(), "https://github.com/acme", "tok", 7)
	if !errors.Is(err, vcs.ErrInvalidURL) || hits != 0 {
		t.Fatalf("err = %v, hits = %d", err, hits)
	}
}

func TestPullsClient_MergeBody(t *testing.T) {
	var mu sync.Mutex
	var body string
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		body = string(b)
		mu.Unlock()
		writeJSON(w, `{"sha":"m","merged":true}`)
	})
	sha, _, err := c.Merge(context.Background(), testRepoURL, "tok", 7, PullMerge{SHA: "abc123", CommitTitle: "[P-1] Merge branch 'b'"})
	if err != nil {
		t.Fatal(err)
	}
	if sha != "m" {
		t.Errorf("sha = %q, want m", sha)
	}
	if want := `{"sha":"abc123","merge_method":"merge","commit_title":"[P-1] Merge branch 'b'"}`; body != want {
		t.Errorf("body = %s, want %s", body, want)
	}
}

func TestPullsClient_MergeNeedsTheHeadSHA(t *testing.T) {
	hits := 0
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) { hits++ })
	if _, _, err := c.Merge(context.Background(), testRepoURL, "tok", 7, PullMerge{}); err == nil || hits != 0 {
		t.Fatalf("err = %v, hits = %d, want an error and no request", err, hits)
	}
}

func TestPullsClient_ListQuery(t *testing.T) {
	var mu sync.Mutex
	var query map[string][]string
	var inm string
	status := http.StatusOK
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		query, inm = r.URL.Query(), r.Header.Get("If-None-Match")
		st := status
		mu.Unlock()
		w.Header().Set("ETag", `"e2"`)
		w.Header().Set("X-RateLimit-Remaining", "4000")
		w.Header().Set("X-RateLimit-Reset", "1790000000")
		if st == http.StatusNotModified {
			w.WriteHeader(st)
			return
		}
		writeJSON(w, `[`+pullFixture+`]`)
	})
	ctx := context.Background()
	head := "acme:feat/x #1'y"

	page, err := c.List(ctx, testRepoURL, "tok", PullListQuery{Head: head, Base: "main", State: "all", UpdatedDesc: true, PerPage: 100, ETag: `"e1"`})
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"head": head, "base": "main", "state": "all", "sort": "updated", "direction": "desc", "per_page": "100"} {
		if got := query[k]; len(got) != 1 || got[0] != want {
			t.Errorf("query %s = %q, want %q", k, got, want)
		}
	}
	if inm != `"e1"` {
		t.Errorf("If-None-Match = %q", inm)
	}
	if len(page.Pulls) != 1 || page.Pulls[0].Number != 7 || page.ETag != `"e2"` || page.NotModified {
		t.Errorf("page = %+v", page)
	}
	if !page.Rate.Known || page.Rate.Remaining != 4000 {
		t.Errorf("rate = %+v", page.Rate)
	}

	if _, err := c.List(ctx, testRepoURL, "tok", PullListQuery{}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"head", "base", "state", "sort", "direction", "per_page"} {
		if _, ok := query[k]; ok {
			t.Errorf("an empty query still sent %s", k)
		}
	}

	mu.Lock()
	status = http.StatusNotModified
	mu.Unlock()
	page, err = c.List(ctx, testRepoURL, "tok", PullListQuery{ETag: `"e2"`})
	if err != nil || !page.NotModified || len(page.Pulls) != 0 {
		t.Fatalf("page = %+v, err = %v, want NotModified", page, err)
	}
}

// A failed list still reports the rate GitHub sent with the failure, as Get
// and Create do, so a caller keeping a reserve sees a quota run low.
func TestPullsClient_ListFailureKeepsTheRate(t *testing.T) {
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", "1790000000")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"API rate limit exceeded"}`)
	})
	page, err := c.List(context.Background(), testRepoURL, "tok", PullListQuery{State: "all"})
	if !errors.Is(err, vcs.ErrRateLimited) {
		t.Fatalf("err = %v, want a rate limit", err)
	}
	if !page.Rate.Known || page.Rate.Remaining != 0 || len(page.Pulls) != 0 || page.ETag != "" {
		t.Errorf("page = %+v, want only the rate", page)
	}
}

func TestPullsClient_StatusMapping(t *testing.T) {
	tests := []struct {
		name    string
		call    string
		status  int
		headers map[string]string
		want    error
		message string
	}{
		{"401", "get", 401, nil, vcs.ErrAuth, ""},
		{"404", "get", 404, nil, vcs.ErrNotFound, ""},
		{"410", "patch", 410, nil, vcs.ErrNotFound, ""},
		{"429", "list", 429, nil, vcs.ErrRateLimited, ""},
		{"403 rate limit", "get", 403, map[string]string{"X-RateLimit-Remaining": "0"}, vcs.ErrRateLimited, ""},
		{"403 forbidden", "patch", 403, map[string]string{"X-Accepted-GitHub-Permissions": "pull_requests=write"}, vcs.ErrPullsForbidden, "pull_requests=write"},
		{"merge 405", "merge", 405, nil, vcs.ErrPullNotMergeable, "Pull Request is not mergeable"},
		{"merge 422", "merge", 422, nil, vcs.ErrPullNotMergeable, "Pull Request is not mergeable"},
		{"merge 409", "merge", 409, nil, vcs.ErrPullHeadMoved, "Head branch was modified"},
		{"create 422", "create", 422, nil, vcs.ErrPullRefused, "Pull Request is not mergeable"},
		{"patch 422", "patch", 422, nil, vcs.ErrPullRefused, "Pull Request is not mergeable"},
		{"500", "get", 500, nil, nil, ""},
	}
	sentinels := []error{vcs.ErrNotFound, vcs.ErrAuth, vcs.ErrRateLimited, vcs.ErrPullsForbidden, vcs.ErrPullHeadMoved, vcs.ErrPullNotMergeable, vcs.ErrPullRefused, vcs.ErrNoToken}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				msg := "Pull Request is not mergeable"
				if tc.status == 409 {
					msg = "Head branch was modified"
				}
				_, _ = io.WriteString(w, `{"message":"`+msg+`"}`)
			})
			err := pullCalls[tc.call](c, "tok")
			if err == nil {
				t.Fatal("err = nil")
			}
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			for _, s := range sentinels {
				if s != tc.want && errors.Is(err, s) {
					t.Errorf("err = %v also matches %v", err, s)
				}
			}
			if got := PullMessage(err); got != tc.message {
				t.Errorf("PullMessage = %q, want %q", got, tc.message)
			}
		})
	}
}

func TestPullsClient_ReadsTheFirstErrorMessage(t *testing.T) {
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(422)
		_, _ = io.WriteString(w, `{"message":"Validation Failed","errors":[{"resource":"PullRequest","code":"custom","message":"A pull request already exists for acme:b."},{"message":"second"}]}`)
	})
	err := pullCalls["create"](c, "tok")
	if got, want := PullMessage(err), "Validation Failed: A pull request already exists for acme:b."; got != want {
		t.Errorf("PullMessage = %q, want %q", got, want)
	}
	if got := PullRefusal(err); got != "exists" {
		t.Errorf("PullRefusal = %q, want exists", got)
	}
}

func TestPullsClient_MessageIsBoundedAndScrubbed(t *testing.T) {
	const token = "ghs_secret1234567890"
	long := "<script>alert(1)</script> " + strings.Repeat("x", 460) + token + strings.Repeat("y", 1500)
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(405)
		b, _ := json.Marshal(map[string]string{"message": long})
		_, _ = w.Write(b)
	})
	_, _, err := c.Merge(context.Background(), testRepoURL, token, 7, PullMerge{SHA: "abc"})
	if !errors.Is(err, vcs.ErrPullNotMergeable) {
		t.Fatalf("err = %v", err)
	}
	msg := PullMessage(err)
	if n := len([]rune(msg)); n == 0 || n > 500 {
		t.Errorf("message has %d characters, want 1 to 500", n)
	}
	if strings.Contains(msg, token[:8]) || strings.Contains(err.Error(), token[:8]) {
		t.Errorf("token reached the message: %q", msg)
	}
	if !strings.HasPrefix(msg, "<script>alert(1)</script> ") {
		t.Errorf("message = %.40q, want the markup kept as plain text", msg)
	}
}

func TestPullsClient_ForbiddenHeaderIsScrubbedToo(t *testing.T) {
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Accepted-GitHub-Permissions", "tok "+strings.Repeat("p", 800))
		w.WriteHeader(403)
	})
	err := pullCalls["get"](c, "tok")
	msg := PullMessage(err)
	if !errors.Is(err, vcs.ErrPullsForbidden) || strings.Contains(msg, "tok") || len([]rune(msg)) > 500 {
		t.Errorf("err = %v, message = %q", err, msg)
	}
}

func TestPullMessage_NoPullError(t *testing.T) {
	if got := PullMessage(errors.New("plain")); got != "" {
		t.Errorf("PullMessage = %q", got)
	}
	wrapped := errors.Join(errors.New("outer"), &PullError{Kind: vcs.ErrPullRefused, Message: "why"})
	if got := PullMessage(wrapped); got != "why" {
		t.Errorf("PullMessage = %q, want why", got)
	}
}

func TestPullsClient_DecodesAPull(t *testing.T) {
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, pullFixture)
	})
	p, _, err := c.Get(context.Background(), testRepoURL, "tok", 7)
	if err != nil {
		t.Fatal(err)
	}
	want := model.GitHubPull{
		Number: 7, URL: "https://github.com/acme/api/pull/7", Title: "Fix it", State: "open",
		HeadSHA: "abc123", HeadRef: "feat/x", BaseRef: "main", MergeableState: "unknown",
		UpdatedAt: time.Date(2026, 12, 1, 8, 30, 0, 0, time.UTC),
	}
	if p.Mergeable != nil || p.MergedAt != nil || p.MergeCommitSHA != "" || p.Merged {
		t.Errorf("pull = %+v, want null fields left empty", p)
	}
	if p != want {
		t.Errorf("pull = %+v, want %+v", p, want)
	}
	if p.UpdatedAt.Location() != time.UTC {
		t.Errorf("UpdatedAt zone = %v, want UTC", p.UpdatedAt.Location())
	}
}

func TestPullsClient_DecodesAMergedRow(t *testing.T) {
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) {
		// A list row has merged_at but no merged field.
		writeJSON(w, `[{"number":8,"html_url":"u","title":"t","state":"closed","merged_at":"2026-12-02T09:00:00Z",
			"merge_commit_sha":"mc","mergeable":true,"mergeable_state":"clean",
			"head":{"sha":"h","ref":"b"},"base":{"ref":"main"},"updated_at":"2026-12-02T09:00:01Z"}]`)
	})
	page, err := c.List(context.Background(), testRepoURL, "tok", PullListQuery{})
	if err != nil || len(page.Pulls) != 1 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	p := page.Pulls[0]
	if !p.Merged || p.MergedAt == nil || !p.MergedAt.Equal(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("merged = %v, merged_at = %v", p.Merged, p.MergedAt)
	}
	if p.MergeCommitSHA != "mc" || p.Mergeable == nil || !*p.Mergeable {
		t.Errorf("pull = %+v", p)
	}
}

func TestPullsClient_BadJSONIsAnError(t *testing.T) {
	c := newTestPullsClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, `{`) })
	for name, call := range pullCalls {
		if err := call(c, "tok"); err == nil {
			t.Errorf("%s: err = nil on a truncated body", name)
		}
	}
}

func TestPullRefusal(t *testing.T) {
	refused := func(msg string) error { return &PullError{Kind: vcs.ErrPullRefused, Message: msg} }
	tests := []struct {
		err  error
		want string
	}{
		{refused("A pull request already exists for acme:b."), "exists"},
		{refused("Validation Failed: No commits between main and b"), "no_commits"},
		{refused("something else"), ""},
		{&PullError{Kind: vcs.ErrPullNotMergeable, Message: "A pull request already exists"}, ""},
		{errors.New("plain"), ""},
		{nil, ""},
	}
	for _, tc := range tests {
		if got := PullRefusal(tc.err); got != tc.want {
			t.Errorf("PullRefusal(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestPullsClient_WritesNeverFollowARedirect(t *testing.T) {
	var mu sync.Mutex
	var targetHits []string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		targetHits = append(targetHits, r.Method+" "+r.URL.Path)
		mu.Unlock()
		writeJSON(w, pullFixture)
	}))
	t.Cleanup(target.Close)
	// A renamed repository: GitHub answers 301 with the new location, and a
	// followed redirect would turn the write into a GET that answers 200.
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusMovedPermanently)
	}))
	t.Cleanup(source.Close)
	c := NewPullsClient(source.URL, source.Client())

	for _, name := range []string{"create", "patch", "merge"} {
		err := pullCalls[name](c, "tok")
		if err == nil {
			t.Errorf("%s: err = nil, want an error for a redirect", name)
			continue
		}
		for _, s := range []error{vcs.ErrNotFound, vcs.ErrAuth, vcs.ErrRateLimited, vcs.ErrPullsForbidden, vcs.ErrPullHeadMoved, vcs.ErrPullNotMergeable, vcs.ErrPullRefused} {
			if errors.Is(err, s) {
				t.Errorf("%s: err = %v matches %v", name, err, s)
			}
		}
		if !strings.Contains(err.Error(), "301") {
			t.Errorf("%s: err = %v, want the status named", name, err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(targetHits) != 0 {
		t.Errorf("the redirect target saw %v, want no request", targetHits)
	}
}
