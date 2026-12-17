package middleware

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// responseWriter wraps http.ResponseWriter to capture the status code.
type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the underlying writer's Flush and
// SetWriteDeadline, which streaming handlers (SSE) need.
func (rw *responseWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }

// Logging logs each HTTP request with method, path, status, and duration.
// It also injects the logger into the request context for downstream use via log.Ctx(ctx).
//
// When rec is not nil it records one server-log entry per request after the
// handler returns (a stream, one entry when it ends), except the routes
// skipActivity names. trustedProxies decides, as for the rate limiter, whose
// X-Real-IP the entry's address may come from. Recording changes neither the
// response nor the line written here.
func Logging(logger zerolog.Logger, rec ActivityRecorder, trustedProxies []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			requestID := GetRequestID(r.Context())
			reqLogger := logger.With().Str("request_id", requestID).Logger()
			ctx := reqLogger.WithContext(r.Context())
			var holder *activityHolder
			if rec != nil {
				ctx, holder = withActivityHolder(ctx)
			}

			wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}
			next.ServeHTTP(wrapped, r.WithContext(ctx))
			elapsed := time.Since(start)

			log.Ctx(ctx).Info().
				Str("method", r.Method).
				Str("path", r.URL.Path).
				Int("status", wrapped.statusCode).
				Int64("duration_ms", elapsed.Milliseconds()).
				Str("remote_addr", r.RemoteAddr).
				Msg("http request")

			if rec == nil {
				return
			}
			// chi fills the route context while routing, below this middleware.
			rctx := chi.RouteContext(r.Context())
			if rctx != nil && skipActivity(rctx.RoutePattern(), wrapped.statusCode) {
				return
			}
			rec.Record(ctx, requestEntry(r, rctx, holder.auth.Load(), wrapped.statusCode, elapsed, trustedProxies))
		})
	}
}
