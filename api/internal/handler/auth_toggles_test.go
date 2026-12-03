package handler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// The admin auth toggles (password login, each OAuth provider, email and OAuth
// sign-up) must be enforced by the API, not only by the buttons the login page
// shows. Each test below sends the request a client would send with the toggle
// off and checks that it is refused and leaves nothing behind.

// toggleEnv is an AuthService wired with every auth dependency, settings and
// repos exposed so a test can flip a toggle and seed tokens.
type toggleEnv struct {
	h        *AuthHandler
	authSvc  *service.AuthService
	users    *mockUserRepo
	settings *handlerMockSettingsReader
	verifs   *handlerMockEmailVerifRepo
	resets   *handlerMockPasswordResetRepo
	sender   *handlerMockEmailSender
}

func newToggleEnv(t *testing.T) *toggleEnv {
	t.Helper()
	env := &toggleEnv{
		users:    newMockUserRepo(),
		settings: newHandlerMockSettingsReader(),
		verifs:   newHandlerMockEmailVerifRepo(),
		resets:   newHandlerMockPasswordResetRepo(),
		sender:   &handlerMockEmailSender{},
	}
	env.authSvc = service.NewAuthService(env.users, newMockAPIKeyRepo(), newMockOAuthAccountRepo(),
		oauthTestSecret, time.Hour, nil)
	env.authSvc.SetEmailVerification(env.verifs, env.settings, env.sender, "http://localhost:5173")
	env.authSvc.SetPasswordReset(env.resets)
	env.h = NewAuthHandler(env.authSvc, nil, nil, nil, "http://localhost:5173")
	return env
}

// addPasswordUser stores an active user whose password is "correct-password".
func (e *toggleEnv) addPasswordUser(t *testing.T, email string) *model.User {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("correct-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	u := &model.User{ID: uuid.New(), Email: email, DisplayName: "User", PasswordHash: string(hash),
		GlobalRole: model.RoleUser, IsActive: true}
	if err := e.users.Create(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return u
}

func postJSON(t *testing.T, handler http.HandlerFunc, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler(w, req)
	return w
}

// assertRefused checks the status and error_key of a refusal and that it
// carries no session token.
func assertRefused(t *testing.T, w *httptest.ResponseRecorder, status int, errorKey string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("expected %d, got %d: %s", status, w.Code, w.Body.String())
	}
	var resp struct {
		Error struct {
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp.Error.ErrorKey != errorKey {
		t.Fatalf("expected error_key %q, got %q: %s", errorKey, resp.Error.ErrorKey, w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"token"`) {
		t.Fatalf("refused request must not return a token: %s", w.Body.String())
	}
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// --- Password login ---

func TestLoginHandler_PasswordLoginDisabled(t *testing.T) {
	env := newToggleEnv(t)
	env.addPasswordUser(t, "user@example.com")
	env.settings.setBool(model.SettingAuthEmailLoginEnabled, false)

	w := postJSON(t, env.h.Login, "/api/v1/auth/login", `{"email":"user@example.com","password":"correct-password"}`)

	assertRefused(t, w, http.StatusForbidden, "password_login_disabled")
}

func TestLoginHandler_PasswordLoginEnabledExplicitly(t *testing.T) {
	env := newToggleEnv(t)
	env.addPasswordUser(t, "user@example.com")
	env.settings.setBool(model.SettingAuthEmailLoginEnabled, true)

	w := postJSON(t, env.h.Login, "/api/v1/auth/login", `{"email":"user@example.com","password":"correct-password"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

func TestForgotPasswordHandler_PasswordLoginDisabled(t *testing.T) {
	env := newToggleEnv(t)
	env.addPasswordUser(t, "user@example.com")
	env.settings.setBool(model.SettingAuthEmailLoginEnabled, false)

	w := postJSON(t, env.h.ForgotPassword, "/api/v1/auth/forgot-password", `{"email":"user@example.com"}`)

	assertRefused(t, w, http.StatusForbidden, "password_login_disabled")
	if len(env.sender.sent) != 0 {
		t.Fatalf("expected no reset email, sent to %v", env.sender.sent)
	}
}

// A reset link mailed before password login was turned off must not sign the
// user in, or change their password, afterwards.
func TestResetPasswordHandler_PasswordLoginDisabled(t *testing.T) {
	env := newToggleEnv(t)
	user := env.addPasswordUser(t, "user@example.com")
	oldHash := user.PasswordHash
	env.resets.tokens[sha256Hex("reset-token")] = &model.PasswordResetToken{
		ID: uuid.New(), Email: user.Email, TokenHash: sha256Hex("reset-token"), ExpiresAt: time.Now().Add(time.Hour),
	}
	env.settings.setBool(model.SettingAuthEmailLoginEnabled, false)

	w := postJSON(t, env.h.ResetPassword, "/api/v1/auth/reset-password", `{"token":"reset-token","password":"new-password-123"}`)

	assertRefused(t, w, http.StatusForbidden, "password_login_disabled")
	if got, _ := env.users.GetByEmail(context.Background(), user.Email); got.PasswordHash != oldHash {
		t.Fatal("expected the password to stay unchanged")
	}
}

// --- Email registration ---

// Email registration creates a password account and signs it in, so it is
// refused while password login is off even when registration is open.
func TestRegisterHandler_PasswordLoginDisabled(t *testing.T) {
	env := newToggleEnv(t)
	env.settings.setBool(model.SettingAuthEmailRegistrationEnabled, true)
	env.settings.setBool(model.SettingAuthEmailLoginEnabled, false)

	w := postJSON(t, env.h.Register, "/api/v1/auth/register", `{"email":"new@example.com","display_name":"New"}`)

	assertRefused(t, w, http.StatusForbidden, "password_login_disabled")
	if len(env.sender.sent) != 0 {
		t.Fatalf("expected no verification email, sent to %v", env.sender.sent)
	}
}

func (e *toggleEnv) seedVerification(email string) {
	e.verifs.tokens[sha256Hex("verify-token")] = &model.EmailVerificationToken{
		ID: uuid.New(), Email: email, DisplayName: "New", TokenHash: sha256Hex("verify-token"),
		ExpiresAt: time.Now().Add(time.Hour),
	}
}

// A verification link mailed while registration was open must not create the
// account once an admin has closed registration.
func TestVerifyEmailHandler_RegistrationClosedAfterTokenSent(t *testing.T) {
	env := newToggleEnv(t)
	env.seedVerification("new@example.com")
	env.settings.setBool(model.SettingAuthEmailRegistrationEnabled, false)

	w := postJSON(t, env.h.VerifyEmail, "/api/v1/auth/verify-email", `{"token":"verify-token","password":"new-password-123"}`)

	assertRefused(t, w, http.StatusForbidden, "email_registration_disabled")
	if _, err := env.users.GetByEmail(context.Background(), "new@example.com"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected no user to be created, got err=%v", err)
	}
}

func TestVerifyEmailHandler_PasswordLoginDisabled(t *testing.T) {
	env := newToggleEnv(t)
	env.seedVerification("new@example.com")
	env.settings.setBool(model.SettingAuthEmailRegistrationEnabled, true)
	env.settings.setBool(model.SettingAuthEmailLoginEnabled, false)

	w := postJSON(t, env.h.VerifyEmail, "/api/v1/auth/verify-email", `{"token":"verify-token","password":"new-password-123"}`)

	assertRefused(t, w, http.StatusForbidden, "password_login_disabled")
	if _, err := env.users.GetByEmail(context.Background(), "new@example.com"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected no user to be created, got err=%v", err)
	}
}

func TestVerifyEmailHandler_RegistrationOpen(t *testing.T) {
	env := newToggleEnv(t)
	env.seedVerification("new@example.com")
	env.settings.setBool(model.SettingAuthEmailRegistrationEnabled, true)

	w := postJSON(t, env.h.VerifyEmail, "/api/v1/auth/verify-email", `{"token":"verify-token","password":"new-password-123"}`)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// --- OAuth providers ---

func TestOAuthAuthHandler_ProviderDisabled(t *testing.T) {
	env := newOAuthTestEnv(t, "http://localhost:5173")
	env.settings.setBool(model.SettingAuthDiscordEnabled, false)

	w := httptest.NewRecorder()
	env.router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/discord", nil))

	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", w.Code, w.Body.String())
	}
	if c := findCookie(t, w.Result(), env.cookie); c != nil {
		t.Fatal("expected no state cookie for a disabled provider")
	}
}

// A login started before the provider was turned off must not complete after:
// the callback refuses before the code reaches the IdP.
func TestOAuthCallbackHandler_ProviderDisabled(t *testing.T) {
	env := newOAuthTestEnv(t, "http://localhost:5173")
	state, cookie := env.startLogin(t)
	env.settings.setBool(model.SettingAuthDiscordEnabled, false)

	w := env.callback(t, state, cookie.Value)

	assertOAuthError(t, w)
	if n := env.exchanges.Load(); n != 0 {
		t.Fatalf("expected no code exchange, got %d", n)
	}
	if _, err := env.userRepo.GetByEmail(context.Background(), "oauth@example.com"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected no user to be created, got err=%v", err)
	}
}

// --- OAuth sign-up ---

func TestOAuthCallbackHandler_SignUpDisabled(t *testing.T) {
	env := newOAuthTestEnv(t, "http://localhost:5173")
	env.settings.setBool(model.SettingAuthOAuthRegistrationEnabled, false)
	state, cookie := env.startLogin(t)

	w := env.callback(t, state, cookie.Value)

	assertRefused(t, w, http.StatusForbidden, "oauth_registration_disabled")
	if _, err := env.userRepo.GetByEmail(context.Background(), "oauth@example.com"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected no user to be created, got err=%v", err)
	}
	if _, err := env.oauthRepo.GetByProviderUser(context.Background(), model.OAuthProviderDiscord, "4242"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected no oauth account to be linked, got err=%v", err)
	}
}

// Closing sign-up only stops new accounts: someone whose Discord account is
// already linked still signs in.
func TestOAuthCallbackHandler_SignUpDisabled_LinkedAccountSignsIn(t *testing.T) {
	env := newOAuthTestEnv(t, "http://localhost:5173")
	user := &model.User{ID: uuid.New(), Email: "member@example.com", DisplayName: "Member",
		GlobalRole: model.RoleUser, IsActive: true}
	if err := env.userRepo.Create(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	if err := env.oauthRepo.Create(context.Background(), &model.OAuthAccount{ID: uuid.New(), UserID: user.ID,
		Provider: model.OAuthProviderDiscord, ProviderUserID: "4242"}); err != nil {
		t.Fatal(err)
	}
	env.settings.setBool(model.SettingAuthOAuthRegistrationEnabled, false)
	state, cookie := env.startLogin(t)

	w := env.callback(t, state, cookie.Value)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// Closing sign-up still lets an existing user link a provider that verified
// their email: that is a sign-in, not a new account.
func TestOAuthCallbackHandler_SignUpDisabled_VerifiedEmailLinksExistingUser(t *testing.T) {
	env := newOAuthTestEnv(t, "http://localhost:5173")
	user := &model.User{ID: uuid.New(), Email: "oauth@example.com", DisplayName: "Member",
		GlobalRole: model.RoleUser, IsActive: true}
	if err := env.userRepo.Create(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	env.settings.setBool(model.SettingAuthOAuthRegistrationEnabled, false)
	state, cookie := env.startLogin(t)

	w := env.callback(t, state, cookie.Value)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// With the setting never saved, OAuth sign-up stays open as it was before the
// setting existed.
func TestOAuthCallbackHandler_SignUpAllowedWhenUnset(t *testing.T) {
	env := newOAuthTestEnv(t, "http://localhost:5173")
	state, cookie := env.startLogin(t)

	w := env.callback(t, state, cookie.Value)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := env.userRepo.GetByEmail(context.Background(), "oauth@example.com"); err != nil {
		t.Fatalf("expected the user to be created, got err=%v", err)
	}
}

// --- Lockout guard on the admin settings endpoints ---

type guardEnv struct {
	h     *SystemSettingHandler
	repo  *mockSystemSettingRepo
	oauth *mockOAuthAccountRepo
	users *mockUserRepo
	admin *model.User
}

// newGuardEnv wires the system settings handler with the sign-in guard as
// main.go does. Discord is configured from env vars; the admin has a password
// and no linked accounts.
func newGuardEnv(t *testing.T) *guardEnv {
	t.Helper()
	env := &guardEnv{repo: newMockSystemSettingRepo(), oauth: newMockOAuthAccountRepo(), users: newMockUserRepo()}
	discord := service.NewDiscordProvider("id", "secret", "http://localhost:5173/auth/discord/callback", nil)
	authSvc := service.NewAuthService(env.users, newMockAPIKeyRepo(), env.oauth, oauthTestSecret, time.Hour,
		[]service.OAuthProvider{discord})
	authSvc.SetEmailVerification(newHandlerMockEmailVerifRepo(), env.repo, &handlerMockEmailSender{}, "http://localhost:5173")

	svc := service.NewSystemSettingService(env.repo)
	svc.SetSignInGuard(authSvc.CheckSignInKept)
	enc := testEncryptor(t)
	env.h = NewSystemSettingHandler(svc, enc, nil, testMaxUploadSize)

	env.admin = &model.User{ID: uuid.New(), Email: "admin@example.com", DisplayName: "Admin",
		GlobalRole: model.RoleAdmin, IsActive: true, PasswordHash: "x"}
	if err := env.users.Create(context.Background(), env.admin); err != nil {
		t.Fatal(err)
	}
	return env
}

func (e *guardEnv) link(t *testing.T, provider string) {
	t.Helper()
	if err := e.oauth.Create(context.Background(), &model.OAuthAccount{ID: uuid.New(), UserID: e.admin.ID,
		Provider: provider, ProviderUserID: provider + "-admin"}); err != nil {
		t.Fatal(err)
	}
}

func (e *guardEnv) store(key string, value any) {
	raw, _ := json.Marshal(value)
	e.repo.settings[key] = &model.SystemSetting{Key: key, Value: raw, UpdatedAt: time.Now()}
}

func (e *guardEnv) ctx(key string) context.Context {
	ctx := model.ContextWithAuthInfo(context.Background(), &model.AuthInfo{
		UserID: e.admin.ID, Email: e.admin.Email, GlobalRole: model.RoleAdmin,
	})
	return withChiParam(ctx, "key", key)
}

func (e *guardEnv) set(key, value string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/"+key,
		bytes.NewBufferString(`{"value":`+value+`}`)).WithContext(e.ctx(key))
	w := httptest.NewRecorder()
	e.h.Set(w, req)
	return w
}

func (e *guardEnv) del(key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/settings/"+key, nil).WithContext(e.ctx(key))
	w := httptest.NewRecorder()
	e.h.Delete(w, req)
	return w
}

func assertLockoutRefused(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	assertRefused(t, w, http.StatusBadRequest, "auth_change_locks_out_admin")
}

func TestSetSetting_DisablePasswordLogin_AdminWithoutLinkedProviderRefused(t *testing.T) {
	env := newGuardEnv(t)

	w := env.set(model.SettingAuthEmailLoginEnabled, "false")

	assertLockoutRefused(t, w)
	if _, ok := env.repo.settings[model.SettingAuthEmailLoginEnabled]; ok {
		t.Fatal("expected the setting not to be saved")
	}
}

func TestSetSetting_DisablePasswordLogin_AdminWithEnabledLinkedProviderAllowed(t *testing.T) {
	env := newGuardEnv(t)
	env.link(t, model.OAuthProviderDiscord)

	w := env.set(model.SettingAuthEmailLoginEnabled, "false")

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// A linked account at a provider that is turned off is no way back in.
func TestSetSetting_DisablePasswordLogin_LinkedProviderDisabledRefused(t *testing.T) {
	env := newGuardEnv(t)
	env.link(t, model.OAuthProviderDiscord)
	env.store(model.SettingAuthDiscordEnabled, false)

	w := env.set(model.SettingAuthEmailLoginEnabled, "false")

	assertLockoutRefused(t, w)
}

func TestSetSetting_DisableOnlyLinkedProviderWithPasswordLoginOffRefused(t *testing.T) {
	env := newGuardEnv(t)
	env.link(t, model.OAuthProviderDiscord)
	env.store(model.SettingAuthEmailLoginEnabled, false)

	w := env.set(model.SettingAuthDiscordEnabled, "false")

	assertLockoutRefused(t, w)
	if _, ok := env.repo.settings[model.SettingAuthDiscordEnabled]; ok {
		t.Fatal("expected the setting not to be saved")
	}
}

func TestSetSetting_DisableProviderWithPasswordLoginOnAllowed(t *testing.T) {
	env := newGuardEnv(t)
	env.link(t, model.OAuthProviderDiscord)

	w := env.set(model.SettingAuthDiscordEnabled, "false")

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}

// An admin who signs in only through OAuth has no password to fall back on.
func TestSetSetting_DisableOnlyProviderOfPasswordlessAdminRefused(t *testing.T) {
	env := newGuardEnv(t)
	env.admin.PasswordHash = ""
	env.link(t, model.OAuthProviderDiscord)

	w := env.set(model.SettingAuthDiscordEnabled, "false")

	assertLockoutRefused(t, w)
}

// Removing the configuration of the admin's only provider unconfigures it.
func TestDeleteSetting_OnlyLinkedProviderConfigWithPasswordLoginOffRefused(t *testing.T) {
	env := newGuardEnv(t)
	env.link(t, model.OAuthProviderGoogle)
	env.store(model.SettingOAuthGoogleConfig, model.OAuthProviderConfig{ClientID: "gid", ClientSecret: "enc"})
	env.store(model.SettingAuthEmailLoginEnabled, false)

	w := env.del(model.SettingOAuthGoogleConfig)

	assertLockoutRefused(t, w)
	if _, ok := env.repo.settings[model.SettingOAuthGoogleConfig]; !ok {
		t.Fatal("expected the config to stay")
	}
}

// Settings that cannot affect sign-in are never checked.
func TestSetSetting_UnrelatedKeyNotGuarded(t *testing.T) {
	env := newGuardEnv(t)
	env.admin.PasswordHash = ""

	w := env.set("brand_name", `"Acme"`)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
}
