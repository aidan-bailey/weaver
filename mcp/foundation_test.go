package main

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestResolveItem_BareKeyInOneNamespace(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF", "default/OPS")
	c, err := apiClient()
	if err != nil {
		t.Fatal(err)
	}
	loc, err := resolveItem(c, "TF-141")
	if err != nil {
		t.Fatalf("resolveItem: %v", err)
	}
	if loc.Namespace != "acme" || loc.Key != "TF" || loc.Number != 141 {
		t.Errorf("got %+v", loc)
	}
	// The directory is cached: a second reference costs no request.
	if _, err := resolveItem(c, "ops-3"); err != nil {
		t.Fatalf("resolveItem (case-insensitive key): %v", err)
	}
	if n := len(api.sent("GET /api/v1/projects")); n != 1 {
		t.Errorf("project list requested %d times, want 1", n)
	}
}

func TestResolveItem_KeyInTwoNamespaces(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("acme/TF", "beta/TF")
	c, _ := apiClient()

	_, err := resolveItem(c, "TF-1")
	if err == nil || !strings.Contains(err.Error(), "acme/TF") || !strings.Contains(err.Error(), "beta/TF") {
		t.Fatalf("want an error naming both qualified candidates, got %v", err)
	}

	loc, err := resolveItem(c, "beta/TF-1")
	if err != nil || loc.Namespace != "beta" {
		t.Fatalf("qualified reference: loc %+v err %v", loc, err)
	}
	if got := showItem(c, loc); got != "beta/TF-1" {
		t.Errorf("showItem = %q, want the qualified form for an ambiguous key", got)
	}

	// The home namespace breaks the tie.
	t.Setenv("WEAVER_NAMESPACE", "acme")
	loc, err = resolveItem(c, "TF-1")
	if err != nil || loc.Namespace != "acme" {
		t.Fatalf("with WEAVER_NAMESPACE: loc %+v err %v", loc, err)
	}
}

func TestResolveItem_Errors(t *testing.T) {
	api := newFakeAPI(t)
	api.projects("default/TF")
	c, _ := apiClient()
	for _, ref := range []string{"", "TF", "TF-", "TF-x", "-3", "TF-0"} {
		if _, err := resolveItem(c, ref); err == nil {
			t.Errorf("resolveItem(%q): want an error", ref)
		}
	}
	if _, err := resolveItem(c, "NOPE-1"); err == nil || !strings.Contains(err.Error(), "get_projects") {
		t.Errorf("unknown key: want an error pointing at get_projects, got %v", err)
	}
	// A qualified reference the directory does not list goes to the API.
	loc, err := resolveItem(c, "d/NEW-2")
	if err != nil || loc.Namespace != "default" || loc.Key != "NEW" {
		t.Errorf("qualified unknown: loc %+v err %v", loc, err)
	}
}

func TestResolveUser(t *testing.T) {
	api := newFakeAPI(t)
	api.data("GET /api/v1/auth/me", map[string]any{"id": "me-id", "email": "me@x.io", "display_name": "Mel Ho"})
	// The API's search never returns the caller.
	api.data("GET /api/v1/users", []map[string]any{
		{"id": "u1", "email": "ann@x.io", "display_name": "Ann Lee"},
		{"id": "u2", "email": "annette@x.io", "display_name": "Annette"},
	})
	c, _ := apiClient()
	cases := map[string]string{
		"me":                                   "me-id",
		"ME@x.io":                              "me-id",
		"mel ho":                               "me-id",
		"ann@x.io":                             "u1",
		"ANNETTE":                              "u2",
		"11111111-2222-3333-4444-555555555555": "11111111-2222-3333-4444-555555555555",
	}
	for ref, want := range cases {
		got, err := resolveUser(c, ref)
		if err != nil || got != want {
			t.Errorf("resolveUser(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	if _, err := resolveUser(c, "ann"); err == nil || !strings.Contains(err.Error(), "Ann Lee") {
		t.Errorf("a fragment must fail with the candidates, got %v", err)
	}

	const agentEmail = "agent-22222222-3333-4444-5555-666666666666@agents.weaver.local"
	me := map[string]any{"id": "me-id", "email": "me@x.io", "display_name": "Mel Ho", "kind": "person"}
	agent := func(name string) map[string]any {
		return map[string]any{"id": "a1", "email": agentEmail, "display_name": name, "kind": "agent"}
	}
	// ambiguous resolves ref and fails unless it is refused with every address.
	ambiguous := func(t *testing.T, ref string, emails ...string) {
		t.Helper()
		c, _ := apiClient()
		id, err := resolveUser(c, ref)
		if err == nil {
			t.Fatalf("resolveUser(%q) = %q, want an error with the candidates", ref, id)
		}
		for _, email := range emails {
			if strings.Count(err.Error(), "<"+email+">") != 1 {
				t.Errorf("the error must list %s once, got %v", email, err)
			}
		}
	}
	t.Run("an agent by the address find_users prints", func(t *testing.T) {
		api := newFakeAPI(t)
		api.data("GET /api/v1/auth/me", me)
		api.data("GET /api/v1/users", []map[string]any{agent("Implementer")})
		c, _ := apiClient()
		if text, _ := runTool(t, handleFindUsers, map[string]any{"query": "impl"}); !strings.Contains(text, "<"+agentEmail+">") {
			t.Fatalf("find_users does not print the address: %s", text)
		}
		for _, ref := range []string{agentEmail, strings.ToUpper(agentEmail), "implementer"} {
			if id, err := resolveUser(c, ref); err != nil || id != "a1" {
				t.Errorf("resolveUser(%q) = %q, %v; want a1", ref, id, err)
			}
		}
	})
	t.Run("a person and an agent with one name", func(t *testing.T) {
		api := newFakeAPI(t)
		api.data("GET /api/v1/auth/me", me)
		api.data("GET /api/v1/users", []map[string]any{
			{"id": "u1", "email": "ann@x.io", "display_name": "Ann Lee", "kind": "person"}, agent("Ann Lee"),
		})
		ambiguous(t, "ann lee", "ann@x.io", agentEmail)
	})
	t.Run("the caller and an agent with one name", func(t *testing.T) {
		api := newFakeAPI(t)
		api.data("GET /api/v1/auth/me", me)
		api.data("GET /api/v1/users", []map[string]any{agent("Mel Ho")})
		ambiguous(t, "mel ho", "me@x.io", agentEmail)
	})
	t.Run("a name that can't be compared with the caller's", func(t *testing.T) {
		api := newFakeAPI(t)
		api.fails("GET /api/v1/auth/me", http.StatusInternalServerError, "boom")
		api.data("GET /api/v1/users", []map[string]any{agent("Mel Ho")})
		c, _ := apiClient()
		if id, err := resolveUser(c, "mel ho"); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Errorf("resolveUser = %q, %v; want the failed lookup", id, err)
		}
		if id, err := resolveUser(c, agentEmail); err != nil || id != "a1" {
			t.Errorf("by address = %q, %v; want a1", id, err)
		}
	})
}

func TestResolveMilestone_RefetchesOnMiss(t *testing.T) {
	api := newFakeAPI(t)
	list := []map[string]any{{"id": "m1", "name": "v1"}}
	api.on("GET /api/v1/default/projects/TF/milestones", func(w http.ResponseWriter, _ *http.Request) {
		writeAPIData(w, list, nil)
	})
	c, _ := apiClient()
	nc := c.in("default")
	if m, err := resolveMilestone(nc, "TF", "V1"); err != nil || m.ID != "m1" {
		t.Fatalf("by name: %+v %v", m, err)
	}
	// A milestone created after the list was cached is found by a refetch.
	list = append(list, map[string]any{"id": "m2", "name": "v2"})
	if m, err := resolveMilestone(nc, "TF", "v2"); err != nil || m.ID != "m2" {
		t.Fatalf("new name: %+v %v", m, err)
	}
	if _, err := resolveMilestone(nc, "TF", "v9"); err == nil || !strings.Contains(err.Error(), "v1, v2") {
		t.Errorf("unknown name: want the candidates, got %v", err)
	}
}

func TestResolveRepository_ByNameAcrossPages(t *testing.T) {
	api := newFakeAPI(t)
	api.on("GET /api/v1/repositories", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cursor") == "" {
			writeAPIData(w, []map[string]any{{"id": "r1", "name": "weaver", "full_name": "acme/weaver"}},
				map[string]any{"has_more": true, "cursor": "r1"})
			return
		}
		writeAPIData(w, []map[string]any{{"id": "r2", "name": "loom"}}, map[string]any{"has_more": false})
	})
	c, _ := apiClient()
	if r, err := resolveRepository(c, "acme/weaver"); err != nil || r.ID != "r1" {
		t.Errorf("full name: %+v %v", r, err)
	}
	if r, err := resolveRepository(c, "LOOM"); err != nil || r.ID != "r2" {
		t.Errorf("name on the second page: %+v %v", r, err)
	}
	if _, err := resolveRepository(c, "nope"); err == nil {
		t.Error("unknown repository: want an error")
	}
}

func TestCheckTargets(t *testing.T) {
	if err := checkTargets(0, "items"); err == nil {
		t.Error("an empty batch must be refused")
	}
	if err := checkTargets(maxTargets, "items"); err != nil {
		t.Errorf("the limit itself is allowed: %v", err)
	}
	if err := checkTargets(maxTargets+1, "items"); err == nil || !strings.Contains(err.Error(), "Split") {
		t.Errorf("over the limit: want a split message, got %v", err)
	}
}

func TestReport_ErrorOnlyWhenNothingSucceeded(t *testing.T) {
	var mixed report
	mixed.ok("TF-1: status → done")
	mixed.fail("TF-2", errors.New("no such status"))
	res := mixed.result()
	if res.IsError {
		t.Error("a batch with one success is not an error result")
	}

	var none report
	none.fail("TF-2", errors.New("no such status"))
	none.skip("TF-3", "its parent was not created")
	if !none.result().IsError {
		t.Error("a batch where nothing succeeded is an error result")
	}
}

func TestParallelMap_KeepsOrder(t *testing.T) {
	got := parallelMap(50, func(i int) int { return i * 2 })
	for i, v := range got {
		if v != i*2 {
			t.Fatalf("got[%d] = %d", i, v)
		}
	}
}

func TestCutToLines(t *testing.T) {
	if s, cut := cutToLines("abc\ndef\n", 100); cut || s != "abc\ndef\n" {
		t.Errorf("short text must pass through, got %q %v", s, cut)
	}
	if s, cut := cutToLines("abc\ndef\nghi", 9); !cut || s != "abc\ndef" {
		t.Errorf("cut on a line boundary, got %q %v", s, cut)
	}
	// One long line of two-byte characters is cut between characters.
	s, cut := cutToLines(strings.Repeat("é", 10), 5)
	if !cut || s != "éé" {
		t.Errorf("multi-byte cut, got %q %v", s, cut)
	}
}

func TestOutput_StaysUnderTheLimit(t *testing.T) {
	var out output
	block := strings.Repeat("x", 999) + "\n"
	added := 0
	for out.add(block) {
		added++
	}
	out.left("the rest: call again with cursor abc")
	text := out.text()
	if len(text) > maxResultChars {
		t.Errorf("result is %d bytes, over the %d limit", len(text), maxResultChars)
	}
	if added == 0 || !strings.Contains(text, "cursor abc") {
		t.Errorf("want content and the left-out trailer; added %d", added)
	}
}

func TestToolSpecs_Consistent(t *testing.T) {
	specs, err := loadToolSpecs()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range specs {
		if seen[s.Name] {
			t.Errorf("%s is listed twice", s.Name)
		}
		seen[s.Name] = true
		isReadName := false
		for _, p := range readPrefixes {
			isReadName = isReadName || strings.HasPrefix(s.Name, p)
		}
		if isReadName != (s.Kind == kindRead) {
			t.Errorf("%s: kind %q does not match its name prefix (read tools, and only they, start with %v)", s.Name, s.Kind, readPrefixes)
		}
		if s.NoAsk && s.Kind != kindWrite {
			t.Errorf("%s: no_ask is for write tools, and its kind is %q", s.Name, s.Kind)
		}
		for _, set := range s.Sets {
			if !slices.Contains(toolSets, set) {
				t.Errorf("%s: unknown tool set %q", s.Name, set)
			}
		}
	}
}

func TestResolveToolSet(t *testing.T) {
	env := func(v string) func(string) string { return func(string) string { return v } }
	if set, err := resolveToolSet(env("")); err != nil || set != setFull {
		t.Errorf("unset: %q %v", set, err)
	}
	if set, err := resolveToolSet(env("agent")); err != nil || set != setAgent {
		t.Errorf("agent: %q %v", set, err)
	}
	if set, err := resolveToolSet(env("reader")); err != nil || set != setReader {
		t.Errorf("reader: %q %v", set, err)
	}
	if set, err := resolveToolSet(env("author")); err != nil || set != setAuthor {
		t.Errorf("author: %q %v", set, err)
	}
	if _, err := resolveToolSet(env("everything")); err == nil {
		t.Error("an unknown tool set must be refused")
	}
}
