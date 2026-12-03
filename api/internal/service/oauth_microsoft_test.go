package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Microsoft Graph's mail and userPrincipalName are directory attributes any
// tenant admin can set to any address, and the provider signs in through the
// /common tenant, so neither is evidence the signer owns the address ("nOAuth").
func TestMicrosoftToOAuthUserInfo_EmailNeverVerified(t *testing.T) {
	cases := []struct {
		name string
		user model.MicrosoftUser
		want string
	}{
		{"mail", model.MicrosoftUser{ID: "ms-1", Mail: "admin@example.com"}, "admin@example.com"},
		{"userPrincipalName", model.MicrosoftUser{ID: "ms-2", UserPrincipalName: "admin@example.com"}, "admin@example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := microsoftToOAuthUserInfo(&tc.user)
			if info.Email != tc.want {
				t.Fatalf("expected email %q, got %q", tc.want, info.Email)
			}
			if info.EmailVerified {
				t.Fatal("Microsoft email must never be treated as verified")
			}
		})
	}
}

// newFakeMicrosoft serves Microsoft's token endpoint and Graph /me from one
// httptest server, returning a /me body whose mail is the given address.
func newFakeMicrosoft(t *testing.T, msUserID, mail string) *MicrosoftProvider {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/common/oauth2/v2.0/token":
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "ms-token", "token_type": "Bearer"})
		case "/v1.0/me":
			_ = json.NewEncoder(w).Encode(map[string]string{
				"id": msUserID, "displayName": "Attacker", "mail": mail,
				"userPrincipalName": "attacker@evil.onmicrosoft.com",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	p := NewMicrosoftProvider("ms-client", "ms-secret", "http://localhost:3000/auth/microsoft/callback", srv.Client())
	p.authBaseURL = srv.URL
	p.graphURL = srv.URL
	return p
}

// An attacker's tenant sets a user's mail to the Weaver admin's address and
// signs in with Microsoft: the login must not link to, or sign in as, the admin.
func TestOAuthCallback_MicrosoftMailMatchCreatesNoLink(t *testing.T) {
	userRepo := newMockUserRepo()
	oauthRepo := newMockOAuthAccountRepo()
	admin := createTestUser(t, userRepo, "admin@example.com", "password123", model.RoleAdmin)

	svc := NewAuthService(userRepo, newMockAPIKeyRepo(), oauthRepo, "test-secret-at-least-32-chars!!", 24*time.Hour,
		[]OAuthProvider{newFakeMicrosoft(t, "attacker-ms-id", "admin@example.com")})
	state, err := svc.generateOAuthState()
	if err != nil {
		t.Fatal(err)
	}

	token, user, err := svc.OAuthCallback(context.Background(), model.OAuthProviderMicrosoft, "code", state, state)
	if !errors.Is(err, ErrOAuthEmailUnverified) {
		t.Fatalf("expected ErrOAuthEmailUnverified, got err=%v user=%v", err, user)
	}
	if token != "" || user != nil {
		t.Fatalf("expected no token or user, got token=%q user=%v", token, user)
	}
	if accounts, _ := oauthRepo.ListByUserID(context.Background(), admin.ID); len(accounts) != 0 {
		t.Fatalf("expected no oauth account linked to the admin, got %d", len(accounts))
	}
	if _, err := oauthRepo.GetByProviderUser(context.Background(), model.OAuthProviderMicrosoft, "attacker-ms-id"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected the Microsoft identity to stay unlinked, got err=%v", err)
	}
}

// A Microsoft account that was linked before keeps signing in (Case 1 is
// keyed on the provider's user ID, not on email).
func TestOAuthCallback_MicrosoftExistingLinkStillSignsIn(t *testing.T) {
	userRepo := newMockUserRepo()
	oauthRepo := newMockOAuthAccountRepo()
	owner := createTestUser(t, userRepo, "owner@example.com", "password123", model.RoleUser)
	linkTestOAuthAccount(t, oauthRepo, owner.ID, model.OAuthProviderMicrosoft, "owner-ms-id")

	svc := NewAuthService(userRepo, newMockAPIKeyRepo(), oauthRepo, "test-secret-at-least-32-chars!!", 24*time.Hour,
		[]OAuthProvider{newFakeMicrosoft(t, "owner-ms-id", "owner@example.com")})
	state, err := svc.generateOAuthState()
	if err != nil {
		t.Fatal(err)
	}

	token, user, err := svc.OAuthCallback(context.Background(), model.OAuthProviderMicrosoft, "code", state, state)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if token == "" || user.ID != owner.ID {
		t.Fatalf("expected to sign in as the linked owner, got token=%q user=%v", token, user)
	}
}

// A first Microsoft login whose email nobody holds still creates an account,
// under the synthetic address: Microsoft's mail is never verified, so taking it
// would squat the address before its real owner registers.
func TestOAuthCallback_MicrosoftNewUserCreated(t *testing.T) {
	userRepo := newMockUserRepo()
	oauthRepo := newMockOAuthAccountRepo()
	svc := NewAuthService(userRepo, newMockAPIKeyRepo(), oauthRepo, "test-secret-at-least-32-chars!!", 24*time.Hour,
		[]OAuthProvider{newFakeMicrosoft(t, "new-ms-id", "newcomer@example.com")})
	state, err := svc.generateOAuthState()
	if err != nil {
		t.Fatal(err)
	}

	token, user, err := svc.OAuthCallback(context.Background(), model.OAuthProviderMicrosoft, "code", state, state)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if token == "" || user.Email != "microsoft_new-ms-id@oauth.weaver.local" || user.GlobalRole != model.RoleUser {
		t.Fatalf("expected a new ordinary user under the synthetic address, got token=%q user=%+v", token, user)
	}
	if _, err := userRepo.GetByEmail(context.Background(), "newcomer@example.com"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected newcomer@example.com to stay unregistered, got err=%v", err)
	}
	if accounts, _ := oauthRepo.ListByUserID(context.Background(), user.ID); len(accounts) != 1 {
		t.Fatalf("expected 1 oauth account, got %d", len(accounts))
	}
}
