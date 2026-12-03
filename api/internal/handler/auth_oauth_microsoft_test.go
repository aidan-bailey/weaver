package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// fakeMicrosoftClient answers Microsoft's token endpoint and Graph /me
// in-process, returning a /me body whose mail is the given address.
func fakeMicrosoftClient(msUserID, mail string) *http.Client {
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body any
		switch r.URL.Path {
		case "/common/oauth2/v2.0/token":
			body = map[string]string{"access_token": "ms-token", "token_type": "Bearer"}
		case "/v1.0/me":
			body = map[string]string{"id": msUserID, "displayName": "Attacker", "mail": mail}
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
		}
		b, _ := json.Marshal(body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(bytes.NewReader(b)),
			Header:     http.Header{"Content-Type": {"application/json"}},
		}, nil
	})}
}

// nOAuth: a tenant admin sets a directory user's mail to the Weaver admin's
// address and signs in through Microsoft's /common tenant. The callback must
// refuse, issue no token, and leave the Microsoft identity unlinked.
func TestOAuthCallback_MicrosoftMailMatchDoesNotSignInAsExistingUser(t *testing.T) {
	ms := service.NewMicrosoftProvider("ms-client", "ms-secret",
		"http://localhost:3000/auth/microsoft/callback", fakeMicrosoftClient("attacker-ms-id", "admin@example.com"))
	env := newOAuthTestEnvFor(t, "http://localhost:3000", ms)
	admin := &model.User{ID: uuid.New(), Email: "admin@example.com", DisplayName: "Admin",
		GlobalRole: model.RoleAdmin, IsActive: true, PasswordHash: "x"}
	if err := env.userRepo.Create(context.Background(), admin); err != nil {
		t.Fatal(err)
	}

	state, cookie := env.startLogin(t)
	w := env.callback(t, state, cookie.Value)

	assertOAuthError(t, w)
	if accounts, _ := env.oauthRepo.ListByUserID(context.Background(), admin.ID); len(accounts) != 0 {
		t.Fatalf("expected no oauth account linked to the admin, got %d", len(accounts))
	}
	if _, err := env.oauthRepo.GetByProviderUser(context.Background(), model.OAuthProviderMicrosoft, "attacker-ms-id"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected the Microsoft identity to stay unlinked, got err=%v", err)
	}
	if got, _ := env.userRepo.GetByEmail(context.Background(), "admin@example.com"); got == nil || got.ID != admin.ID {
		t.Fatalf("expected the admin to keep their email, got %v", got)
	}
}

// Pre-hijack: a first Microsoft login with an unverified mail nobody holds yet
// signs in, but under the synthetic address, so the real owner can still
// register that email later.
func TestOAuthCallback_MicrosoftNewUserDoesNotSquatEmail(t *testing.T) {
	ms := service.NewMicrosoftProvider("ms-client", "ms-secret",
		"http://localhost:3000/auth/microsoft/callback", fakeMicrosoftClient("squatter-ms-id", "victim@example.com"))
	env := newOAuthTestEnvFor(t, "http://localhost:3000", ms)

	state, cookie := env.startLogin(t)
	w := env.callback(t, state, cookie.Value)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if _, err := env.userRepo.GetByEmail(context.Background(), "victim@example.com"); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("expected victim@example.com to stay unregistered, got err=%v", err)
	}
	if _, err := env.userRepo.GetByEmail(context.Background(), "microsoft_squatter-ms-id@oauth.weaver.local"); err != nil {
		t.Fatalf("expected the user under the synthetic address: %v", err)
	}
}
