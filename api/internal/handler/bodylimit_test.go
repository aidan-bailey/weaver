package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
)

// bodyLimitRouter mounts Login and UploadAvatar behind the same body-size
// middleware that api/cmd/server/main.go uses: a global 1 MB BodyLimit, with
// MaxBodySize raising the cap on the avatar route only.
func bodyLimitRouter(t *testing.T) http.Handler {
	t.Helper()
	h, authSvc, token := testSetup(t)
	info, err := authSvc.ValidateJWT(token)
	if err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	r.Use(middleware.BodyLimit(DefaultMaxBodySize))
	r.Post("/api/v1/auth/login", h.Login)
	r.With(
		func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(model.ContextWithAuthInfo(r.Context(), info)))
			})
		},
		middleware.MaxBodySize(AvatarMaxBodySize),
	).Post("/api/v1/user/avatar", h.UploadAvatar)
	return r
}

// TestLogin_MultipartContentTypeDoesNotLiftBodyLimit is ADEVT-51: a JSON
// login padded past 1 MB and labelled multipart/form-data used to skip the
// cap and decode in full; it must now fail before the handler reads it all.
func TestLogin_MultipartContentTypeDoesNotLiftBodyLimit(t *testing.T) {
	router := bodyLimitRouter(t)

	body := fmt.Sprintf(`{"email":"admin@test.com","password":"adminpass","pad":%q}`,
		strings.Repeat("x", 2<<20))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for an oversized login body, got %d: %s", w.Code, w.Body.String())
	}
}

func TestLogin_SmallBodyStillWorksBehindBodyLimit(t *testing.T) {
	router := bodyLimitRouter(t)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"email":"admin@test.com","password":"adminpass"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// avatarRequest builds a multipart avatar upload holding size bytes as the
// "file" part, sent with the given part Content-Type.
func avatarRequest(t *testing.T, size int, contentType string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hdr := textproto.MIMEHeader{}
	hdr.Set("Content-Disposition", `form-data; name="file"; filename="avatar"`)
	hdr.Set("Content-Type", contentType)
	part, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte("x"), size)); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/avatar", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

// TestUploadAvatar_AboveGlobalLimitReachesHandler shows MaxBodySize lifts
// the 1 MB global cap on the avatar route: a 1.5 MB part parses, and the
// handler gets as far as checking its type.
func TestUploadAvatar_AboveGlobalLimitReachesHandler(t *testing.T) {
	router := bodyLimitRouter(t)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, avatarRequest(t, 3<<19, "text/plain"))

	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "only JPEG and PNG") {
		t.Fatalf("expected the type check's 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestUploadAvatar_OversizedBodyIs413(t *testing.T) {
	router := bodyLimitRouter(t)

	w := httptest.NewRecorder()
	router.ServeHTTP(w, avatarRequest(t, int(AvatarMaxBodySize)+1, "image/png"))

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(resp.Error.Message, "2 MB") {
		t.Fatalf("expected the 2 MB message, got %q", resp.Error.Message)
	}
}
