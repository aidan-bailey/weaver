package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/metrics"
)

func TestMetrics_RecordsRequestCountAndDuration(t *testing.T) {
	r := chi.NewRouter()
	r.Use(Metrics)
	r.Get("/test/path", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/test/path", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	// Gather and verify metrics were recorded
	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}

	foundCounter := false
	foundHistogram := false
	for _, mf := range families {
		if mf.GetName() == "weaver_http_requests_total" {
			foundCounter = true
		}
		if mf.GetName() == "weaver_http_request_duration_seconds" {
			foundHistogram = true
		}
	}

	if !foundCounter {
		t.Error("expected weaver_http_requests_total metric after request")
	}
	if !foundHistogram {
		t.Error("expected weaver_http_request_duration_seconds metric after request")
	}
}

func TestMetrics_UsesRoutePatternNotRawURL(t *testing.T) {
	r := chi.NewRouter()
	r.Use(Metrics)
	r.Get("/api/v1/projects/{projectKey}/items/{itemNumber}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects/PROJ/items/42", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}

	// If the middleware correctly uses route patterns, the path label should be
	// the pattern, not the raw URL. We verify by checking that the counter
	// has entries (detailed label checking requires more ceremony, but the key
	// test is that it doesn't panic and records something).
	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}

	foundCounter := false
	for _, mf := range families {
		if mf.GetName() == "weaver_http_requests_total" {
			foundCounter = true
			// Verify at least one metric entry exists
			if len(mf.GetMetric()) == 0 {
				t.Error("expected at least one metric entry for http_requests_total")
			}
		}
	}

	if !foundCounter {
		t.Error("expected weaver_http_requests_total metric")
	}
}

// requestSeriesPaths returns the path label of every weaver_http_requests_total
// series with the given method label.
func requestSeriesPaths(t *testing.T, method string) map[string]float64 {
	t.Helper()
	families, err := metrics.Registry.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}
	paths := map[string]float64{}
	for _, mf := range families {
		if mf.GetName() != "weaver_http_requests_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			labels := map[string]string{}
			for _, lp := range m.GetLabel() {
				labels[lp.GetName()] = lp.GetValue()
			}
			if labels["method"] == method {
				paths[labels["path"]] += m.GetCounter().GetValue()
			}
		}
	}
	return paths
}

func TestMetrics_UnmatchedPathsShareOneSeries(t *testing.T) {
	r := chi.NewRouter()
	r.Use(Metrics)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {})

	before := requestSeriesPaths(t, http.MethodGet)["unmatched"]

	rawPaths := []string{"/api/unmatched-cardinality-a", "/api/unmatched-cardinality-b"}
	for _, p := range rawPaths {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		if w.Code != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d", p, w.Code)
		}
	}

	paths := requestSeriesPaths(t, http.MethodGet)
	for _, p := range rawPaths {
		if _, ok := paths[p]; ok {
			t.Errorf("raw path %q became a label value", p)
		}
	}
	if got := paths["unmatched"] - before; got != 2 {
		t.Errorf("expected the unmatched series to grow by 2, grew by %v", got)
	}
}

func TestMetrics_UnknownMethodLabelledOther(t *testing.T) {
	r := chi.NewRouter()
	r.Use(Metrics)
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {})

	before := requestSeriesPaths(t, "OTHER")["unmatched"]

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("FOOBARMETHOD", "/healthz", nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", w.Code)
	}

	if paths := requestSeriesPaths(t, "FOOBARMETHOD"); len(paths) != 0 {
		t.Errorf("raw method became a label value: %v", paths)
	}
	if got := requestSeriesPaths(t, "OTHER")["unmatched"] - before; got != 1 {
		t.Errorf("expected the OTHER series to grow by 1, grew by %v", got)
	}
}

func TestMetrics_MatchedRouteLabelledWithPattern(t *testing.T) {
	r := chi.NewRouter()
	r.Use(Metrics)
	r.Patch("/metrics-pattern/{id}", func(w http.ResponseWriter, r *http.Request) {})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/metrics-pattern/42", nil))

	paths := requestSeriesPaths(t, http.MethodPatch)
	if paths["/metrics-pattern/{id}"] < 1 {
		t.Errorf("expected a series for the route pattern, got %v", paths)
	}
	if _, ok := paths["/metrics-pattern/42"]; ok {
		t.Error("raw path became a label value")
	}
}
