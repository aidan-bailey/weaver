package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/metrics"
)

// Label values used in place of client-controlled input. Every label value
// creates a Prometheus series that lives until the process exits, so a label
// taken from the request must come from a bounded set.
const (
	unmatchedPathLabel = "unmatched"
	otherMethodLabel   = "OTHER"
)

// Metrics records HTTP request metrics (total count and duration).
// The path label is the chi route pattern, or "unmatched" when no route
// matched (chi records no pattern then, and the raw URL would let any
// unauthenticated client mint unlimited series). The method label is one of
// net/http's standard methods, or "OTHER".
func Metrics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(wrapped, r)

		path := unmatchedPathLabel
		if pattern := chi.RouteContext(r.Context()).RoutePattern(); pattern != "" {
			path = pattern
		}
		method := methodLabel(r.Method)

		status := strconv.Itoa(wrapped.statusCode)
		metrics.HTTPRequestsTotal.WithLabelValues(method, path, status).Inc()
		metrics.HTTPRequestDuration.WithLabelValues(method, path).Observe(time.Since(start).Seconds())
	})
}

// methodLabel maps a request method onto a bounded label value.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodConnect,
		http.MethodOptions, http.MethodTrace:
		return method
	default:
		return otherMethodLabel
	}
}
