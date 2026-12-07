package graphiti

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

const testToken = "s3cret"

func str(s string) *string { return &s }

// serve starts a server running h and returns a Client for it.
func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", testToken)
}

// answer is a handler that always answers status with body.
func answer(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func TestGroupID_RoundTrip(t *testing.T) {
	id := uuid.New()
	group := GroupID(id)
	if !regexp.MustCompile(`^repo_[0-9a-f]{32}$`).MatchString(group) {
		t.Fatalf("GroupID(%s) = %q, want repo_ and 32 lowercase hex", id, group)
	}
	got, ok := RepoIDFromGroup(group)
	if !ok || got != id {
		t.Fatalf("RepoIDFromGroup(%q) = %s, %v; want %s, true", group, got, ok, id)
	}
	for _, bad := range []string{"other", "", "repo_", "repo_" + strings.ToUpper(strings.ReplaceAll(id.String(), "-", "")), "repo_" + id.String(), group + "0"} {
		if _, ok := RepoIDFromGroup(bad); ok {
			t.Errorf("RepoIDFromGroup(%q) = true, want false", bad)
		}
	}
}

func TestIngest_SendsBodyAndToken(t *testing.T) {
	group := GroupID(uuid.New())
	ref := time.Date(2026, 12, 7, 15, 4, 5, 0, time.FixedZone("SAST", 2*3600))
	var gotBody map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/groups/"+group+"/episodes" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decoding body: %v", err)
		}
		answer(200, `{"episode_id":"ep-1","edges":[{"uuid":"e1","fact":"Uses Go","name":"USES",
			"source":{"uuid":"n1","name":"Weaver"},"target":{"uuid":"n2","name":"Go"},
			"valid_at":"2026-12-01T10:00:00Z","invalid_at":null,"expired_at":"2026-12-05T08:30:00Z",
			"episodes":["ep-0","ep-1"]}]}`)(w, r)
	})

	res, err := c.Ingest(context.Background(), group, IngestRequest{
		VersionID: "v1", Path: "memory/a.md", Content: "hello", Author: "alice",
		Agent: str("claude"), ReferenceTime: ref, PreviousEpisodeID: str("ep-0"),
	})
	if err != nil {
		t.Fatalf("Ingest: %v", err)
	}

	want := map[string]any{
		"version_id": "v1", "path": "memory/a.md", "content": "hello", "author": "alice",
		"agent": "claude", "loom_session": nil, "reference_time": "2026-12-07T13:04:05Z",
		"previous_episode_id": "ep-0",
	}
	if len(gotBody) != len(want) {
		t.Errorf("body keys = %v, want %v", gotBody, want)
	}
	for k, v := range want {
		if gotBody[k] != v {
			t.Errorf("body[%q] = %#v, want %#v", k, gotBody[k], v)
		}
	}

	if res.EpisodeID != "ep-1" || len(res.Edges) != 1 {
		t.Fatalf("result = %+v", res)
	}
	e := res.Edges[0]
	if e.UUID != "e1" || e.Fact != "Uses Go" || e.Name != "USES" || e.Source != (Entity{UUID: "n1", Name: "Weaver"}) || e.Target != (Entity{UUID: "n2", Name: "Go"}) {
		t.Errorf("edge = %+v", e)
	}
	if e.ValidAt == nil || !e.ValidAt.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Errorf("ValidAt = %v", e.ValidAt)
	}
	if e.InvalidAt != nil {
		t.Errorf("InvalidAt = %v, want nil", e.InvalidAt)
	}
	if e.ExpiredAt == nil || !e.ExpiredAt.Equal(time.Date(2026, 12, 5, 8, 30, 0, 0, time.UTC)) {
		t.Errorf("ExpiredAt = %v", e.ExpiredAt)
	}
	if len(e.Episodes) != 2 || e.Episodes[1] != "ep-1" {
		t.Errorf("Episodes = %v", e.Episodes)
	}
}

func TestIngest_StatusMapping(t *testing.T) {
	group := GroupID(uuid.New())
	req := IngestRequest{VersionID: "v", Path: "p", Content: "c", Author: "a", ReferenceTime: time.Now()}

	tests := []struct {
		name   string
		status int
		body   string
		check  func(error) bool
	}{
		{"too large", 413, `{"error":"episode_too_large"}`, func(err error) bool { return errors.Is(err, ErrTooLarge) }},
		{"bad gateway", 502, `{"error":"upstream_failed"}`, func(err error) bool { return errors.Is(err, ErrUnavailable) }},
		{"service unavailable", 503, ``, func(err error) bool { return errors.Is(err, ErrUnavailable) }},
		{"invalid request", 400, `{"error":"invalid_request"}`, rejected(400, "invalid_request")},
		{"invalid group", 400, `{"error":"invalid_group"}`, rejected(400, "invalid_group")},
		{"unauthorized is a config error", 401, `{"error":"unauthorized"}`, rejected(401, "unauthorized")},
		{"unknown route", 404, `{"error":"not_found"}`, rejected(404, "not_found")},
		{"non-JSON 4xx body", 422, `<html>nope</html>`, rejected(422, "unknown")},
		{"JSON 4xx body without a key", 418, `{"detail":"x"}`, rejected(418, "unknown")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := serve(t, answer(tc.status, tc.body))
			_, err := c.Ingest(context.Background(), group, req)
			if err == nil || !tc.check(err) {
				t.Fatalf("err = %v", err)
			}
			if tc.status == 401 && errors.Is(err, ErrUnavailable) {
				t.Error("a 401 must not be ErrUnavailable")
			}
		})
	}

	t.Run("closed server", func(t *testing.T) {
		srv := httptest.NewServer(answer(200, `{}`))
		c := New(srv.URL, testToken)
		srv.Close()
		if _, err := c.Ingest(context.Background(), group, req); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})

	t.Run("canceled context", func(t *testing.T) {
		c := serve(t, answer(200, `{}`))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := c.Ingest(ctx, group, req); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want ErrUnavailable", err)
		}
	})

	t.Run("undecodable success body", func(t *testing.T) {
		c := serve(t, answer(200, `not json`))
		_, err := c.Ingest(context.Background(), group, req)
		if err == nil || errors.Is(err, ErrUnavailable) {
			t.Fatalf("err = %v, want a decode error", err)
		}
	})
}

func rejected(status int, key string) func(error) bool {
	return func(err error) bool {
		var re *RejectedError
		return errors.As(err, &re) && re.Status == status && re.Key == key && strings.Contains(err.Error(), key)
	}
}

func TestRejectedError_MessageHasBoth(t *testing.T) {
	msg := (&RejectedError{Status: 400, Key: "invalid_request"}).Error()
	if !strings.Contains(msg, "400") || !strings.Contains(msg, "invalid_request") {
		t.Errorf("Error() = %q", msg)
	}
}

func TestRemoveEpisode_NotFound(t *testing.T) {
	group := GroupID(uuid.New())
	c := serve(t, answer(404, `{"error":"episode_not_found"}`))
	if _, err := c.RemoveEpisode(context.Background(), group, "ep-1"); !errors.Is(err, ErrEpisodeNotFound) {
		t.Fatalf("err = %v, want ErrEpisodeNotFound", err)
	}
}

func TestRemoveEpisode_Result(t *testing.T) {
	group := GroupID(uuid.New())
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.EscapedPath() != "/groups/"+group+"/episodes/ep%201" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		answer(200, `{"deleted_edges":["e1","e2"],"updated_edges":[{"uuid":"e3","episodes":["ep-2"]}]}`)(w, r)
	})
	res, err := c.RemoveEpisode(context.Background(), group, "ep 1")
	if err != nil {
		t.Fatalf("RemoveEpisode: %v", err)
	}
	if len(res.DeletedEdges) != 2 || res.DeletedEdges[1] != "e2" {
		t.Errorf("DeletedEdges = %v", res.DeletedEdges)
	}
	if len(res.UpdatedEdges) != 1 || res.UpdatedEdges[0].UUID != "e3" || res.UpdatedEdges[0].Episodes[0] != "ep-2" {
		t.Errorf("UpdatedEdges = %+v", res.UpdatedEdges)
	}
}

func TestDraft_RoundTrip(t *testing.T) {
	var gotBody map[string]any
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/proposals/draft" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		answer(200, `{"files":[{"path":"memory/a.md","content":"fixed"}],"reason":"dropped a stale fact"}`)(w, r)
	})
	res, err := c.Draft(context.Background(), DraftRequest{
		Files:  []DraftFile{{Path: "memory/a.md", Content: "old"}},
		Issues: []DraftIssue{{Kind: "invalid", Facts: []DraftFact{{Fact: "Uses Go 1.20", ReplacedBy: []string{"Uses Go 1.25"}}}}},
	})
	if err != nil {
		t.Fatalf("Draft: %v", err)
	}
	if res.Reason != "dropped a stale fact" || len(res.Files) != 1 || res.Files[0] != (DraftFile{Path: "memory/a.md", Content: "fixed"}) {
		t.Errorf("result = %+v", res)
	}
	raw, _ := json.Marshal(gotBody)
	const want = `{"files":[{"content":"old","path":"memory/a.md"}],"issues":[{"facts":[{"fact":"Uses Go 1.20","replaced_by":["Uses Go 1.25"]}],"kind":"invalid"}]}`
	if string(raw) != want {
		t.Errorf("body = %s\nwant   %s", raw, want)
	}
}

func TestDraft_UpstreamFailure(t *testing.T) {
	c := serve(t, answer(502, `{"error":"upstream_failed"}`))
	if _, err := c.Draft(context.Background(), DraftRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestListGroups(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/groups" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("Authorization = %q", got)
		}
		answer(200, `{"groups":["repo_a","repo_b"]}`)(w, r)
	})
	groups, err := c.ListGroups(context.Background())
	if err != nil {
		t.Fatalf("ListGroups: %v", err)
	}
	if len(groups) != 2 || groups[0] != "repo_a" || groups[1] != "repo_b" {
		t.Errorf("groups = %v", groups)
	}
}

func TestDropGroup_204(t *testing.T) {
	group := GroupID(uuid.New())
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/groups/"+group {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.DropGroup(context.Background(), group); err != nil {
		t.Fatalf("DropGroup: %v", err)
	}
}

func TestDropGroup_InvalidGroup(t *testing.T) {
	c := serve(t, answer(400, `{"error":"invalid_group"}`))
	if err := c.DropGroup(context.Background(), "nope"); !rejected(400, "invalid_group")(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestHealth_ParsesFlags(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/health" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		answer(200, `{"ok":false,"falkordb":true,"embedder":false,"llm":true}`)(w, r)
	})
	h, err := c.Health(context.Background())
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if want := (Health{OK: false, FalkorDB: true, Embedder: false, LLM: true}); h != want {
		t.Errorf("health = %+v, want %+v", h, want)
	}
}

func TestHealth_Unreachable(t *testing.T) {
	srv := httptest.NewServer(answer(200, `{}`))
	c := New(srv.URL, testToken)
	srv.Close()
	if _, err := c.Health(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestDraft_NilListsSendAsEmptyArrays(t *testing.T) {
	var raw []byte
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		answer(200, `{"files":[],"reason":""}`)(w, r)
	})
	_, err := c.Draft(context.Background(), DraftRequest{Issues: []DraftIssue{{Kind: "duplicate", Facts: []DraftFact{{Fact: "x"}}}, {Kind: "invalid"}}})
	if err != nil {
		t.Fatalf("Draft: %v", err)
	}
	const want = `{"files":[],"issues":[{"kind":"duplicate","facts":[{"fact":"x","replaced_by":[]}]},{"kind":"invalid","facts":[]}]}`
	if string(raw) != want {
		t.Errorf("body = %s\nwant   %s", raw, want)
	}
}
