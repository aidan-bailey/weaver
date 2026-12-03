package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBodyLimit_EnforcesLimit(t *testing.T) {
	handler := BodyLimit(64)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	body := strings.Repeat("x", 128)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d", w.Code)
	}
}

func TestBodyLimit_AllowsWithinLimit(t *testing.T) {
	handler := BodyLimit(256)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	body := strings.Repeat("x", 64)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

// readAllHandler answers 413 when reading the body fails, 200 otherwise.
func readAllHandler(w http.ResponseWriter, r *http.Request) {
	if _, err := io.ReadAll(r.Body); err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func multipartRequest(size int) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", size)))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=abc123")
	return req
}

// TestBodyLimit_EnforcesLimitOnMultipart is ADEVT-51: a multipart
// Content-Type must not lift the cap, since JSON handlers decode the body
// whatever its Content-Type says.
func TestBodyLimit_EnforcesLimitOnMultipart(t *testing.T) {
	handler := BodyLimit(64)(http.HandlerFunc(readAllHandler))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, multipartRequest(128))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized multipart body, got %d", w.Code)
	}
}

func TestMaxBodySize_RaisesBodyLimit(t *testing.T) {
	handler := BodyLimit(64)(MaxBodySize(256)(http.HandlerFunc(readAllHandler)))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, multipartRequest(128))

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 under the raised limit, got %d", w.Code)
	}
}

func TestMaxBodySize_EnforcesItsOwnLimit(t *testing.T) {
	handler := BodyLimit(64)(MaxBodySize(256)(http.HandlerFunc(readAllHandler)))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, multipartRequest(512))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 over the raised limit, got %d", w.Code)
	}
}

func TestMaxBodySize_CanLowerBodyLimit(t *testing.T) {
	handler := BodyLimit(256)(MaxBodySize(64)(http.HandlerFunc(readAllHandler)))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, multipartRequest(128))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 over the lowered limit, got %d", w.Code)
	}
}

func TestMaxBodySize_WithoutBodyLimit(t *testing.T) {
	handler := MaxBodySize(64)(http.HandlerFunc(readAllHandler))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, multipartRequest(128))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 without an outer BodyLimit, got %d", w.Code)
	}
}

func TestMaxBodySize_NilBody(t *testing.T) {
	handler := BodyLimit(64)(MaxBodySize(256)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Body = nil
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}

func TestBodyLimit_NilBody(t *testing.T) {
	handler := BodyLimit(64)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
}
