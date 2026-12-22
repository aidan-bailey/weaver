package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/aidan-bailey/weaver/internal/middleware"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// A session agent's user is of kind agent and no one signs in as it. Each test
// below sends the request a client would send for such a user and checks that
// it is refused and leaves nothing behind. The fixtures give the agent things
// it should never hold (a password hash, a reset token, an API key, a linked
// OAuth account), so the refusal has to come from the kind.

// addAgentUser stores an active agent user with no password.
func addAgentUser(t *testing.T, repo *mockUserRepo) *model.User {
	t.Helper()
	agentID := uuid.New()
	u := &model.User{ID: uuid.New(), Email: model.AgentUserEmail(agentID), DisplayName: "Builder",
		GlobalRole: model.RoleUser, IsActive: true, Kind: model.UserKindAgent, AgentID: &agentID}
	if err := repo.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func testPasswordHash(t *testing.T) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return string(hash)
}

// handSignedToken is a session token for u that Weaver would never issue.
func handSignedToken(t *testing.T, u *model.User) string {
	t.Helper()
	raw, err := jwt.NewWithClaims(jwt.SigningMethodHS256, &service.Claims{
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   u.ID.String(),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
			Issuer:    "weaver",
		},
		Email:      u.Email,
		GlobalRole: u.GlobalRole,
	}).SignedString([]byte(oauthTestSecret))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// postAuthed sends a POST through the real auth middleware. Its gate lets every
// route through, so a refusal comes from the code behind it.
func postAuthed(authSvc *service.AuthService, path string, handler http.HandlerFunc, bearer, body string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	r.Use(middleware.Auth(authSvc, func(*http.Request) bool { return true }))
	r.Post(path, handler)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Authorization", "Bearer "+bearer)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// assertSameAnswer checks that got is indistinguishable from want.
func assertSameAnswer(t *testing.T, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code || got.Body.String() != want.Body.String() {
		t.Fatalf("answer = %d %s; want %d %s", got.Code, got.Body.String(), want.Code, want.Body.String())
	}
}

func TestLogin_AgentUser_InvalidCredentials(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, u *model.User)
	}{
		{"no password", func(*testing.T, *model.User) {}},
		{"with a password hash", func(t *testing.T, u *model.User) { u.PasswordHash = testPasswordHash(t) }},
		{"deactivated", func(_ *testing.T, u *model.User) { u.IsActive = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newToggleEnv(t)
			person := env.addPasswordUser(t, "person@example.com")
			agent := addAgentUser(t, env.users)
			tc.mutate(t, agent)

			wrong := postJSON(t, env.h.Login, "/api/v1/auth/login",
				`{"email":"`+person.Email+`","password":"wrong-password"}`)
			got := postJSON(t, env.h.Login, "/api/v1/auth/login",
				`{"email":"`+agent.Email+`","password":"correct-password"}`)

			if wrong.Code != http.StatusUnauthorized {
				t.Fatalf("wrong password: status = %d, want 401", wrong.Code)
			}
			assertSameAnswer(t, got, wrong)
			if agent.LastLoginAt != nil {
				t.Error("the agent user's last login was written")
			}
		})
	}
}

func TestForgotPassword_AgentUser_SilentSuccess(t *testing.T) {
	env := newToggleEnv(t)
	agent := addAgentUser(t, env.users)
	agent.PasswordHash = testPasswordHash(t)

	unknown := postJSON(t, env.h.ForgotPassword, "/api/v1/auth/forgot-password", `{"email":"nobody@example.com"}`)
	got := postJSON(t, env.h.ForgotPassword, "/api/v1/auth/forgot-password", `{"email":"`+agent.Email+`"}`)

	if unknown.Code != http.StatusOK {
		t.Fatalf("unknown address: status = %d, want 200", unknown.Code)
	}
	assertSameAnswer(t, got, unknown)
	if len(env.sender.sent) != 0 {
		t.Errorf("expected no reset email, sent to %v", env.sender.sent)
	}
	if len(env.resets.tokens) != 0 {
		t.Errorf("expected no reset token, got %d", len(env.resets.tokens))
	}
}

func TestResetPassword_AgentUser_Refused(t *testing.T) {
	// The short password checks that validating it does not tell a live
	// token for an agent from a bad one.
	for name, password := range map[string]string{"valid password": "new-password", "short password": "short"} {
		t.Run(name, func(t *testing.T) {
			env := newToggleEnv(t)
			agent := addAgentUser(t, env.users)
			if err := env.resets.Create(context.Background(), &model.PasswordResetToken{ID: uuid.New(),
				Email: agent.Email, TokenHash: sha256Hex("agent-token"), ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}

			bad := postJSON(t, env.h.ResetPassword, "/api/v1/auth/reset-password",
				`{"token":"no-such-token","password":"`+password+`"}`)
			got := postJSON(t, env.h.ResetPassword, "/api/v1/auth/reset-password",
				`{"token":"agent-token","password":"`+password+`"}`)

			if bad.Code != http.StatusNotFound {
				t.Fatalf("bad token: status = %d, want 404", bad.Code)
			}
			assertSameAnswer(t, got, bad)
			if agent.PasswordHash != "" {
				t.Error("a password hash was set on the agent user")
			}
			if len(env.resets.tokens) != 1 {
				t.Errorf("expected the reset token untouched, got %d tokens", len(env.resets.tokens))
			}
		})
	}
}

func TestRefresh_AgentUser_Refused(t *testing.T) {
	env := newToggleEnv(t)
	agent := addAgentUser(t, env.users)

	w := postAuthed(env.authSvc, "/api/v1/auth/refresh", env.h.Refresh, handSignedToken(t, agent), "")

	assertRefused(t, w, http.StatusForbidden, "agent_user_no_sign_in")
}

func TestOAuthCallback_LinkedAccountIsAnAgent_Refused(t *testing.T) {
	// A deactivated agent gets the same answer, not "account is disabled".
	for name, active := range map[string]bool{"active": true, "deactivated": false} {
		t.Run(name, func(t *testing.T) {
			env := newOAuthTestEnv(t, "http://localhost:3000")
			agent := addAgentUser(t, env.userRepo)
			agent.IsActive = active
			if err := env.oauthRepo.Create(context.Background(), &model.OAuthAccount{ID: uuid.New(), UserID: agent.ID,
				Provider: model.OAuthProviderDiscord, ProviderUserID: "4242"}); err != nil {
				t.Fatal(err)
			}

			state, cookie := env.startLogin(t)
			w := env.callback(t, state, cookie.Value)

			assertOAuthError(t, w)
			if agent.LastLoginAt != nil || agent.AvatarURL != nil {
				t.Errorf("the agent user was written: last login %v, avatar %v", agent.LastLoginAt, agent.AvatarURL)
			}
		})
	}
}

func TestOAuthCallback_VerifiedEmailIsAnAgents_NotLinked(t *testing.T) {
	agentEmail := model.AgentUserEmail(uuid.New())
	discord := service.NewDiscordProvider("test-client-id", "test-client-secret",
		"http://localhost:5173/auth/discord/callback", fakeDiscordClient(&atomic.Int32{}, "4242", agentEmail))
	env := newOAuthTestEnvFor(t, "http://localhost:3000", discord)
	agent := addAgentUser(t, env.userRepo)
	delete(env.userRepo.users, agent.Email)
	agent.Email = agentEmail
	env.userRepo.users[agentEmail] = agent

	state, cookie := env.startLogin(t)
	w := env.callback(t, state, cookie.Value)

	assertOAuthError(t, w)
	if _, ok := env.oauthRepo.accounts[model.OAuthProviderDiscord+":4242"]; ok {
		t.Error("an oauth account was linked to the agent user")
	}
	if agent.LastLoginAt != nil || agent.AvatarURL != nil {
		t.Errorf("the agent user was written: last login %v, avatar %v", agent.LastLoginAt, agent.AvatarURL)
	}
}

func TestChangePassword_AgentUser_Refused(t *testing.T) {
	env := newToggleEnv(t)
	agent := addAgentUser(t, env.users)

	w := postAuthed(env.authSvc, "/api/v1/auth/change-password", env.h.ChangePassword,
		handSignedToken(t, agent), `{"new_password":"attacker-chosen"}`)

	assertRefused(t, w, http.StatusForbidden, "agent_user_no_sign_in")
	if agent.PasswordHash != "" {
		t.Error("a password hash was set on the agent user")
	}
}

func TestCreateAPIKey_AgentUser_Refused(t *testing.T) {
	users := newMockUserRepo()
	keys := newMockAPIKeyRepo()
	authSvc := service.NewAuthService(users, keys, newMockOAuthAccountRepo(), oauthTestSecret, time.Hour, nil)
	h := NewAuthHandler(authSvc, nil, nil, nil, "http://localhost:5173")
	agent := addAgentUser(t, users)
	const agentKey = "wvk_the-agents-own-key"
	if err := keys.Create(context.Background(), &model.APIKey{ID: uuid.New(), UserID: &agent.ID, Type: model.KeyTypeUser,
		Name: "own", KeyHash: service.HashAPIKey(agentKey),
		Permissions: []string{model.PermissionRead, model.PermissionWrite}}); err != nil {
		t.Fatal(err)
	}

	w := postAuthed(authSvc, "/api/v1/user/api-keys", h.CreateAPIKey, agentKey, `{"name":"another"}`)

	assertRefused(t, w, http.StatusForbidden, "agent_user_no_api_keys")
	if got, _ := keys.ListByUserID(context.Background(), agent.ID); len(got) != 1 {
		t.Errorf("expected only the key the agent already had, got %d", len(got))
	}
}
