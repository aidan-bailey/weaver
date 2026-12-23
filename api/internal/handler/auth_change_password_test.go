package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// A password is changed only from a session. The route answers with a session
// token, so a key that could set a password (an OAuth-only user has none to
// prove) would become a session, which may send to GitHub.
func TestChangePassword_AnAPIKeyCannotSetAPasswordAndSignIn(t *testing.T) {
	userRepo := newMockUserRepo()
	authSvc := service.NewAuthService(userRepo, newMockAPIKeyRepo(), newMockOAuthAccountRepo(),
		"test-secret-that-is-at-least-32!", time.Hour, nil)

	hash, err := bcrypt.GenerateFromPassword([]byte("oldpassword1"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	mkUser := func(email, passwordHash string) *model.User {
		u := &model.User{ID: uuid.New(), Email: email, DisplayName: email, GlobalRole: model.RoleUser, IsActive: true, PasswordHash: passwordHash}
		if err := userRepo.Create(context.Background(), u); err != nil {
			t.Fatal(err)
		}
		return u
	}
	noPassword := mkUser("oauth-only@test.com", "")
	withPassword := mkUser("has-password@test.com", string(hash))
	rwKey := func(u *model.User) string {
		_, raw, err := authSvc.CreateAPIKey(context.Background(), u.ID, "rw", []string{model.PermissionRead, model.PermissionWrite}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	session, _, err := authSvc.Login(context.Background(), withPassword.Email, "oldpassword1")
	if err != nil {
		t.Fatal(err)
	}

	h := NewAuthHandler(authSvc, nil, nil, nil, "http://localhost:5173")
	r := chi.NewRouter()
	r.Use(middleware.Auth(authSvc, nil))
	r.Post("/api/v1/auth/change-password", h.ChangePassword)
	post := func(bearer, body string) (int, string, string) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/change-password", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		var resp struct {
			Data struct {
				Token string `json:"token"`
			} `json:"data"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w.Code, resp.Data.Token, w.Body.String()
	}

	t.Run("a key of a user with no password cannot set one", func(t *testing.T) {
		code, tok, body := post(rwKey(noPassword), `{"old_password":"","new_password":"attacker-chosen"}`)
		if code != http.StatusForbidden || tok != "" || strings.Contains(body, `"token"`) {
			t.Fatalf("status = %d, body = %s; want 403 with no token", code, body)
		}
		if got, _ := userRepo.GetByID(context.Background(), noPassword.ID); got.PasswordHash != "" {
			t.Errorf("the password hash was set to %q", got.PasswordHash)
		}
	})
	t.Run("a key of a user with a password is refused even with the right old password", func(t *testing.T) {
		code, tok, body := post(rwKey(withPassword), `{"old_password":"oldpassword1","new_password":"attacker-chosen"}`)
		if code != http.StatusForbidden || tok != "" || strings.Contains(body, `"token"`) {
			t.Fatalf("status = %d, body = %s; want 403 with no token", code, body)
		}
		if got, _ := userRepo.GetByID(context.Background(), withPassword.ID); got.PasswordHash != string(hash) {
			t.Error("the password hash changed")
		}
	})
	t.Run("a session token still changes the password and gets a session back", func(t *testing.T) {
		code, tok, body := post(session, `{"old_password":"oldpassword1","new_password":"brand-new-pass"}`)
		if code != http.StatusOK || tok == "" {
			t.Fatalf("status = %d, body = %s; want 200 with a token", code, body)
		}
		if got, err := authSvc.ValidateJWT(tok); err != nil || got.KeyType != "" {
			t.Errorf("returned token: info = %+v, err = %v; want a session", got, err)
		}
	})
}
