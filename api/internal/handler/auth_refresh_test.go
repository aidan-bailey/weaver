package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
)

// doRefresh sends POST /api/v1/auth/refresh through r and returns the status
// and the body's token ("" when none).
func doRefresh(t *testing.T, r http.Handler, bearer string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/refresh", nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var resp struct {
		Data struct {
			Token string `json:"token"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if w.Code != http.StatusOK && strings.Contains(w.Body.String(), `"token"`) {
		t.Fatalf("a refused refresh must not carry a token: %s", w.Body.String())
	}
	return w.Code, resp.Data.Token
}

// A key must not become a session: the send guard (KeyType == "") would
// otherwise pass the session this route mints, so an agent's key could send.
func TestRefresh_AnAPIKeyCannotBecomeASession(t *testing.T) {
	h, authSvc, token := testSetup(t)
	info, err := authSvc.ValidateJWT(token)
	if err != nil {
		t.Fatal(err)
	}
	_, userKey, err := authSvc.CreateAPIKey(context.Background(), info.UserID, "rw", []string{model.PermissionRead, model.PermissionWrite}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, systemKey, err := authSvc.CreateSystemAPIKey(context.Background(), info.UserID, "sys",
		[]string{model.ResourceItems + ":rw", model.ResourceMetrics + ":rw"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	r := chi.NewRouter()
	r.Use(middleware.Auth(authSvc, nil))
	r.Post("/api/v1/auth/refresh", h.Refresh)

	cases := []struct {
		name    string
		bearer  string
		want    int
		wantTok bool
	}{
		{"a wvk_ user key", userKey, http.StatusForbidden, false},
		{"a wvks_ system key", systemKey, http.StatusForbidden, false},
		{"a session token", token, http.StatusOK, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, tok := doRefresh(t, r, tc.bearer)
			if code != tc.want {
				t.Fatalf("status = %d, want %d", code, tc.want)
			}
			if (tok != "") != tc.wantTok {
				t.Fatalf("token present = %v, want %v", tok != "", tc.wantTok)
			}
			if tc.wantTok {
				// The refreshed token is a session: no key type.
				got, err := authSvc.ValidateJWT(tok)
				if err != nil || got.KeyType != "" {
					t.Fatalf("refreshed token: info=%+v err=%v", got, err)
				}
			}
		})
	}
}
