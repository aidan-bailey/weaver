package middleware

import (
	"context"
	"io"
	"net/http"
)

type unlimitedBodyKey struct{}

// BodyLimit caps every request body at maxBytes, whatever its Content-Type:
// handlers decode JSON without checking the header, so exempting any type
// lets a client skip the cap by sending that header. Upload routes raise
// the cap for themselves with MaxBodySize.
func BodyLimit(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r = r.WithContext(context.WithValue(r.Context(), unlimitedBodyKey{}, r.Body))
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// MaxBodySize replaces BodyLimit's cap with maxBytes for the routes it
// wraps, higher or lower. MaxBytesReaders nest, so wrapping the already
// capped body could only lower the cap; MaxBodySize re-wraps the original
// body BodyLimit kept instead. Mount it on a route with r.With, before
// anything reads the body.
func MaxBodySize(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				body := r.Body
				if orig, ok := r.Context().Value(unlimitedBodyKey{}).(io.ReadCloser); ok {
					body = orig
				}
				r.Body = http.MaxBytesReader(w, body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}
