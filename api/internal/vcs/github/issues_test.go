package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

const testRepoURL = "https://github.com/acme/api"

func newTestIssueClient(t *testing.T, h http.HandlerFunc) *IssueClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewIssueClient(srv.URL, srv.Client())
}

func issueJSON(number int, updated string, extra string) string {
	n := strconv.Itoa(number)
	s := `{"id":` + n + `00,"number":` + n + `,"title":"T","body":"B","state":"open",
		"state_reason":null,"user":{"login":"octo","avatar_url":"https://a/1"},
		"labels":[{"name":"bug","color":"d73a4a"}],"assignees":[{"login":"hub","avatar_url":"https://a/2"}],
		"milestone":{"title":"v1"},"comments":3,"html_url":"https://github.com/acme/api/issues/1",
		"created_at":"2026-11-01T08:00:00Z","updated_at":"` + updated + `","closed_at":null`
	if extra != "" {
		s += "," + extra
	}
	return s + "}"
}

func TestListIssues_SendsQueryAndHeaders(t *testing.T) {
	var path string
	var query map[string][]string
	var hdr http.Header
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		path, query, hdr = r.URL.Path, r.URL.Query(), r.Header.Clone()
		writeJSON(w, `[]`)
	})
	since := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if _, err := c.ListIssues(context.Background(), testRepoURL, "t", PageQuery{Since: since, Page: 2, ETag: `"abc"`}); err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if path != "/repos/acme/api/issues" {
		t.Errorf("path = %q", path)
	}
	want := map[string]string{
		"state": "all", "sort": "updated", "direction": "asc", "per_page": "100",
		"since": "2026-12-01T10:00:00Z", "page": "2",
	}
	for k, v := range want {
		if got := query[k]; len(got) != 1 || got[0] != v {
			t.Errorf("query %s = %v, want %q", k, got, v)
		}
	}
	if hdr.Get("If-None-Match") != `"abc"` || hdr.Get("Authorization") != "Bearer t" ||
		hdr.Get("X-GitHub-Api-Version") != apiVersion || hdr.Get("Accept") != "application/vnd.github+json" {
		t.Errorf("headers = %v", hdr)
	}

	// A zero Since, a first page and no ETag/token send none of the optional parts.
	if _, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{Page: 1}); err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if _, ok := query["since"]; ok {
		t.Error("since sent for a zero Since")
	}
	if _, ok := query["page"]; ok {
		t.Error("page sent for the first page")
	}
	if hdr.Get("If-None-Match") != "" || hdr.Get("Authorization") != "" {
		t.Errorf("optional headers sent: %v", hdr)
	}
}

func TestListIssues_MapsFields(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `W/"e1"`)
		w.Header().Set("X-RateLimit-Remaining", "4999")
		w.Header().Set("X-RateLimit-Reset", "1765000000")
		writeJSON(w, `[{"id":9001,"number":12,"title":"T","body":"B","state":"closed","state_reason":"completed",
			"user":{"login":"octo","avatar_url":"https://a/1"},
			"labels":[{"name":"bug","color":"d73a4a"}],"assignees":[{"login":"hub","avatar_url":"https://a/2"}],
			"milestone":{"title":"v1"},"comments":3,"html_url":"https://github.com/acme/api/issues/12",
			"created_at":"2026-11-01T08:00:00Z","updated_at":"2026-12-02T09:30:00Z","closed_at":"2026-12-02T11:00:00+02:00"}]`)
	})
	page, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(page.Issues) != 1 || page.Rows != 1 || page.ETag != `W/"e1"` || page.NotModified {
		t.Fatalf("page = %+v", page)
	}
	is := page.Issues[0]
	if is.GitHubID != 9001 || is.Number != 12 || is.Title != "T" || is.Body != "B" || is.State != "closed" ||
		is.CommentCount != 3 || is.HTMLURL != "https://github.com/acme/api/issues/12" {
		t.Errorf("issue = %+v", is)
	}
	if is.StateReason == nil || *is.StateReason != "completed" || is.MilestoneTitle == nil || *is.MilestoneTitle != "v1" {
		t.Errorf("state reason / milestone = %v / %v", is.StateReason, is.MilestoneTitle)
	}
	if is.Author.Login != "octo" || is.Author.AvatarURL != "https://a/1" ||
		len(is.Labels) != 1 || is.Labels[0].Name != "bug" || is.Labels[0].Color != "d73a4a" ||
		len(is.Assignees) != 1 || is.Assignees[0].Login != "hub" {
		t.Errorf("author / labels / assignees = %+v", is)
	}
	wantUpdated := time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)
	if !is.GitHubUpdatedAt.Equal(wantUpdated) || is.GitHubUpdatedAt.Location() != time.UTC || !page.MaxUpdated.Equal(wantUpdated) {
		t.Errorf("updated = %v, max = %v", is.GitHubUpdatedAt, page.MaxUpdated)
	}
	if is.ClosedAt == nil || !is.ClosedAt.Equal(time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)) || is.ClosedAt.Location() != time.UTC {
		t.Errorf("closed_at = %v", is.ClosedAt)
	}
	if is.GitHubCreatedAt.Location() != time.UTC {
		t.Errorf("created_at not UTC: %v", is.GitHubCreatedAt.Location())
	}
	if want := (RateInfo{Known: true, Remaining: 4999, Reset: time.Unix(1765000000, 0)}); page.Rate != want {
		t.Errorf("rate = %+v", page.Rate)
	}
}

func TestListIssues_FiltersPullRequestsButCountsThem(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `[`+issueJSON(1, "2026-12-01T10:00:00Z", "")+`,`+
			issueJSON(2, "2026-12-03T10:00:00Z", `"pull_request":{}`)+`]`)
	})
	page, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if len(page.Issues) != 1 || page.Issues[0].Number != 1 || page.Rows != 2 {
		t.Fatalf("issues = %d, rows = %d", len(page.Issues), page.Rows)
	}
	if want := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC); !page.MaxUpdated.Equal(want) {
		t.Errorf("MaxUpdated = %v, want %v", page.MaxUpdated, want)
	}
}

func TestListIssues_EmptyPage(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, `[]`) })
	page, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	if page.Rows != 0 || len(page.Issues) != 0 || !page.MaxUpdated.IsZero() || page.Rate.Known {
		t.Errorf("page = %+v", page)
	}
}

func TestListIssues_NullFieldsAndNUL(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `[{"id":1,"number":1,"title":"a\u0000b","body":null,"state":"open","state_reason":null,
			"user":null,"labels":[{"name":"l\u0000x","color":"c\u0000"}],
			"assignees":[{"login":"u\u0000v","avatar_url":"h\u0000"}],"milestone":null,"comments":0,
			"html_url":"h\u0000ttp","created_at":"2026-11-01T08:00:00Z","updated_at":"2026-11-01T08:00:00Z","closed_at":null}]`)
	})
	page, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	is := page.Issues[0]
	if is.Author.Login != "" || is.Body != "" || is.MilestoneTitle != nil || is.StateReason != nil || is.ClosedAt != nil {
		t.Errorf("null fields not empty: %+v", is)
	}
	if is.Title != "ab" || is.HTMLURL != "http" || is.Labels[0].Name != "lx" || is.Labels[0].Color != "c" ||
		is.Assignees[0].Login != "uv" || is.Assignees[0].AvatarURL != "h" {
		t.Errorf("NUL not stripped: %+v", is)
	}
}

func TestListIssues_NullMilestoneTitleStripsNUL(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `[{"id":1,"number":1,"title":"t","state":"closed","state_reason":"no\u0000t","milestone":{"title":"v\u00001"},
			"created_at":"2026-11-01T08:00:00Z","updated_at":"2026-11-01T08:00:00Z"}]`)
	})
	page, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	is := page.Issues[0]
	if *is.MilestoneTitle != "v1" || *is.StateReason != "not" {
		t.Errorf("milestone / reason = %q / %q", *is.MilestoneTitle, *is.StateReason)
	}
}

func TestListIssues_NotModified(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "41")
		w.Header().Set("X-RateLimit-Reset", "1765000000")
		w.WriteHeader(http.StatusNotModified)
	})
	page, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{ETag: `"x"`})
	if err != nil {
		t.Fatalf("ListIssues: %v", err)
	}
	want := RateInfo{Known: true, Remaining: 41, Reset: time.Unix(1765000000, 0)}
	if !page.NotModified || page.Rows != 0 || page.Rate != want {
		t.Errorf("page = %+v", page)
	}
}

func TestListIssues_RateInfoUnknownWhenHeadersMissingOrBad(t *testing.T) {
	for name, h := range map[string]map[string]string{
		"missing":  {},
		"one only": {"X-RateLimit-Remaining": "5"},
		"bad":      {"X-RateLimit-Remaining": "x", "X-RateLimit-Reset": "y"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range h {
					w.Header().Set(k, v)
				}
				writeJSON(w, `[]`)
			})
			page, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{})
			if err != nil {
				t.Fatalf("ListIssues: %v", err)
			}
			if page.Rate.Known {
				t.Errorf("Rate = %+v, want unknown", page.Rate)
			}
		})
	}
}

func TestListIssues_MalformedBody(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) { writeJSON(w, `{not json`) })
	if _, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{}); err == nil {
		t.Fatal("expected a decode error")
	}
}

func TestIssueClient_StatusMapping(t *testing.T) {
	cases := []struct {
		name    string
		status  int
		headers map[string]string
		want    error // nil: no sentinel may match
	}{
		{"404", 404, nil, vcs.ErrNotFound},
		{"410", 410, nil, vcs.ErrIssuesDisabled},
		{"429", 429, nil, vcs.ErrRateLimited},
		{"403 rate limited", 403, map[string]string{"X-RateLimit-Remaining": "0"}, vcs.ErrRateLimited},
		{"403", 403, nil, vcs.ErrIssuesForbidden},
		{"401", 401, nil, vcs.ErrAuth},
		{"500", 500, nil, nil},
	}
	sentinels := []error{vcs.ErrNotFound, vcs.ErrIssuesDisabled, vcs.ErrRateLimited, vcs.ErrIssuesForbidden, vcs.ErrAuth}
	calls := map[string]func(*IssueClient) error{
		"ListIssues": func(c *IssueClient) error {
			_, err := c.ListIssues(context.Background(), testRepoURL, "t", PageQuery{})
			return err
		},
		"ListRepoComments": func(c *IssueClient) error {
			_, err := c.ListRepoComments(context.Background(), testRepoURL, "t", PageQuery{})
			return err
		},
		"ListIssueComments": func(c *IssueClient) error {
			_, err := c.ListIssueComments(context.Background(), testRepoURL, "t", 7, 1)
			return err
		},
	}
	for method, call := range calls {
		for _, tc := range cases {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
					for k, v := range tc.headers {
						w.Header().Set(k, v)
					}
					w.WriteHeader(tc.status)
				})
				err := call(c)
				if err == nil {
					t.Fatal("expected an error")
				}
				for _, s := range sentinels {
					if got, want := errors.Is(err, s), s == tc.want; got != want {
						t.Errorf("errors.Is(err, %v) = %v, want %v (err: %v)", s, got, want, err)
					}
				}
				if strings.Contains(err.Error(), "Bearer") {
					t.Errorf("error mentions the credential: %v", err)
				}
			})
		}
	}
}

func TestListRepoComments_ParsesIssueNumber(t *testing.T) {
	var path string
	var query map[string][]string
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.Query()
		w.Header().Set("ETag", `"c1"`)
		writeJSON(w, `[
			{"id":1,"user":{"login":"octo","avatar_url":"a"},"body":"hi\u0000","html_url":"u1",
			 "issue_url":"https://api.github.com/repos/acme/api/issues/214",
			 "created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"},
			{"id":2,"user":null,"body":null,"html_url":"u2",
			 "issue_url":"https://api.github.com/repos/acme/api/issues/x",
			 "created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-02T11:00:00Z"},
			{"id":3,"user":null,"body":"","html_url":"u3",
			 "issue_url":"https://api.github.com/repos/acme/api/issues/0",
			 "created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T12:00:00Z"}]`)
	})
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	page, err := c.ListRepoComments(context.Background(), testRepoURL, "", PageQuery{Since: since, Page: 3})
	if err != nil {
		t.Fatalf("ListRepoComments: %v", err)
	}
	if path != "/repos/acme/api/issues/comments" {
		t.Errorf("path = %q", path)
	}
	for k, v := range map[string]string{"sort": "updated", "direction": "asc", "per_page": "100",
		"since": "2026-12-01T00:00:00Z", "page": "3"} {
		if got := query[k]; len(got) != 1 || got[0] != v {
			t.Errorf("query %s = %v, want %q", k, got, v)
		}
	}
	if page.Rows != 3 || len(page.Comments) != 1 || page.ETag != `"c1"` {
		t.Fatalf("rows = %d, comments = %d, etag = %q", page.Rows, len(page.Comments), page.ETag)
	}
	cm := page.Comments[0]
	if cm.IssueNumber != 214 || cm.GitHubID != 1 || cm.Author.Login != "octo" || cm.Body != "hi" || cm.HTMLURL != "u1" {
		t.Errorf("comment = %+v", cm)
	}
	if want := time.Date(2026, 12, 2, 11, 0, 0, 0, time.UTC); !page.MaxUpdated.Equal(want) {
		t.Errorf("MaxUpdated = %v, want %v", page.MaxUpdated, want)
	}
}

func TestListRepoComments_NotModified(t *testing.T) {
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotModified) })
	page, err := c.ListRepoComments(context.Background(), testRepoURL, "", PageQuery{ETag: `"c"`})
	if err != nil || !page.NotModified || page.Rows != 0 {
		t.Errorf("page = %+v, err = %v", page, err)
	}
}

func TestListIssueComments_SetsIssueNumberAndPage(t *testing.T) {
	var path string
	var query map[string][]string
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		path, query = r.URL.Path, r.URL.Query()
		writeJSON(w, `[
			{"id":1,"user":{"login":"a","avatar_url":""},"body":"x","html_url":"u","issue_url":"https://api.github.com/repos/acme/api/issues/7",
			 "created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:00:00Z"},
			{"id":2,"user":null,"body":"y","html_url":"u","issue_url":"",
			 "created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-01T11:30:00Z"}]`)
	})
	page, err := c.ListIssueComments(context.Background(), testRepoURL, "", 7, 2)
	if err != nil {
		t.Fatalf("ListIssueComments: %v", err)
	}
	if path != "/repos/acme/api/issues/7/comments" {
		t.Errorf("path = %q", path)
	}
	if query["page"][0] != "2" || query["per_page"][0] != "100" {
		t.Errorf("query = %v", query)
	}
	if len(page.Comments) != 2 || page.Rows != 2 {
		t.Fatalf("comments = %d, rows = %d", len(page.Comments), page.Rows)
	}
	for _, cm := range page.Comments {
		if cm.IssueNumber != 7 {
			t.Errorf("IssueNumber = %d, want 7", cm.IssueNumber)
		}
	}
}

func TestListIssueComments_FirstPageSendsPageOne(t *testing.T) {
	var query map[string][]string
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query()
		writeJSON(w, `[]`)
	})
	if _, err := c.ListIssueComments(context.Background(), testRepoURL, "", 7, 0); err != nil {
		t.Fatalf("ListIssueComments: %v", err)
	}
	if got := query["page"]; len(got) != 1 || got[0] != "1" {
		t.Errorf("page = %v, want 1", got)
	}
}

func TestIssueClient_OnlySendsGET(t *testing.T) {
	var mu sync.Mutex
	var methods []string
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		methods = append(methods, r.Method)
		mu.Unlock()
		writeJSON(w, `[]`)
	})
	ctx := context.Background()
	if _, err := c.ListIssues(ctx, testRepoURL, "t", PageQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListRepoComments(ctx, testRepoURL, "t", PageQuery{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListIssueComments(ctx, testRepoURL, "t", 1, 1); err != nil {
		t.Fatal(err)
	}
	if len(methods) != 3 {
		t.Fatalf("requests = %v", methods)
	}
	for _, m := range methods {
		if m != http.MethodGet {
			t.Errorf("method = %s, want GET", m)
		}
	}
}

func TestIssueClient_InvalidURLMakesNoRequest(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	c := newTestIssueClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		writeJSON(w, `[]`)
	})
	ctx := context.Background()
	for name, err := range map[string]error{
		"ListIssues": func() error { _, e := c.ListIssues(ctx, "https://github.com/acme", "", PageQuery{}); return e }(),
		"ListRepoComments": func() error {
			_, e := c.ListRepoComments(ctx, "https://github.com/a/b/c", "", PageQuery{})
			return e
		}(),
		"ListIssueComments": func() error { _, e := c.ListIssueComments(ctx, "%zz", "", 1, 1); return e }(),
	} {
		if !errors.Is(err, vcs.ErrInvalidURL) {
			t.Errorf("%s: err = %v, want ErrInvalidURL", name, err)
		}
	}
	if hits != 0 {
		t.Errorf("%d requests made for invalid URLs", hits)
	}
}

func TestIssueClient_TransportError(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := NewIssueClient(srv.URL, srv.Client())
	srv.Close()
	_, err := c.ListIssues(context.Background(), testRepoURL, "", PageQuery{})
	if err == nil || errors.Is(err, vcs.ErrNotFound) {
		t.Errorf("err = %v, want a plain transport error", err)
	}
}

func TestNewIssueClient_NilClientAndTrailingSlash(t *testing.T) {
	c := NewIssueClient("http://example.test/", nil)
	if c.baseURL != "http://example.test" || c.client == nil {
		t.Errorf("client = %+v", c)
	}
}
