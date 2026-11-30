package app

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

var (
	keyOnce sync.Once
	key     *rsa.PrivateKey
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	keyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		key = k
	})
	return key
}

var fixedNow = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

// newTestClient returns a client against h whose clock reads *now.
func newTestClient(t *testing.T, h http.HandlerFunc, now *time.Time) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New(srv.URL, "Iv1.test", testKey(t), srv.Client())
	c.now = func() time.Time { return *now }
	return c, srv
}

// tokenHandler answers access-token requests with tok, expiring at exp, and counts them.
func tokenHandler(count *atomic.Int32, tok string, exp time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"token":%q,"expires_at":%q}`, tok, exp.Format(time.RFC3339))
	}
}

func TestToken_SignsJWTAndSendsHeaders(t *testing.T) {
	now := fixedNow
	var gotAuth, gotPath, gotMethod, gotVersion string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath, gotMethod = r.Header.Get("Authorization"), r.URL.Path, r.Method
		gotVersion = r.Header.Get("X-GitHub-Api-Version")
		w.WriteHeader(http.StatusCreated)
		fmt.Fprintf(w, `{"token":"ghs_1","expires_at":%q}`, now.Add(time.Hour).Format(time.RFC3339))
	}, &now)

	tok, err := c.Token(context.Background(), 42)
	if err != nil || tok != "ghs_1" {
		t.Fatalf("Token = %q, %v", tok, err)
	}
	if gotMethod != http.MethodPost || gotPath != "/app/installations/42/access_tokens" || gotVersion != apiVersion {
		t.Fatalf("request = %s %s (version %q)", gotMethod, gotPath, gotVersion)
	}

	raw := gotAuth[len("Bearer "):]
	claims := &jwt.RegisteredClaims{}
	_, err = jwt.NewParser(jwt.WithValidMethods([]string{"RS256"}), jwt.WithoutClaimsValidation()).
		ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return &testKey(t).PublicKey, nil })
	if err != nil {
		t.Fatalf("JWT does not verify: %v", err)
	}
	if claims.Issuer != "Iv1.test" {
		t.Errorf("iss = %q", claims.Issuer)
	}
	if !claims.IssuedAt.Time.Equal(now.Add(-60 * time.Second)) {
		t.Errorf("iat = %v", claims.IssuedAt.Time)
	}
	if !claims.ExpiresAt.Time.Equal(now.Add(9 * time.Minute)) {
		t.Errorf("exp = %v", claims.ExpiresAt.Time)
	}
}

func TestToken_CachesUntilRefreshMargin(t *testing.T) {
	now := fixedNow
	var count atomic.Int32
	c, _ := newTestClient(t, tokenHandler(&count, "ghs_1", fixedNow.Add(time.Hour)), &now)

	for i := 0; i < 3; i++ {
		if _, err := c.Token(context.Background(), 7); err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 1 {
		t.Fatalf("minted %d times, want 1", count.Load())
	}

	now = fixedNow.Add(56 * time.Minute) // 4 minutes left: inside the margin
	if _, err := c.Token(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if count.Load() != 2 {
		t.Fatalf("minted %d times, want a refresh", count.Load())
	}
}

func TestToken_ConcurrentMissMintsOnce(t *testing.T) {
	now := fixedNow
	var count atomic.Int32
	c, _ := newTestClient(t, tokenHandler(&count, "ghs_1", fixedNow.Add(time.Hour)), &now)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Token(context.Background(), 7); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatalf("minted %d times, want 1", count.Load())
	}
}

func TestToken_ErrorMapping(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		headers map[string]string
		want    error // nil = transient (no sentinel)
	}{
		{"gone", http.StatusNotFound, nil, vcs.ErrInstallationGone},
		{"suspended", http.StatusForbidden, nil, vcs.ErrInstallationSuspended},
		{"rate limited 403", http.StatusForbidden, map[string]string{"X-RateLimit-Remaining": "0"}, vcs.ErrRateLimited},
		{"rate limited 429", http.StatusTooManyRequests, nil, vcs.ErrRateLimited},
		{"bad credentials", http.StatusUnauthorized, nil, vcs.ErrAppAuth},
		{"server error", http.StatusInternalServerError, nil, nil},
	}
	sentinels := []error{vcs.ErrInstallationGone, vcs.ErrInstallationSuspended, vcs.ErrRateLimited, vcs.ErrAppAuth}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			now := fixedNow
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tt.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
			}, &now)
			_, err := c.Token(context.Background(), 1)
			if err == nil {
				t.Fatal("want an error")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if tt.want == nil {
				for _, s := range sentinels {
					if errors.Is(err, s) {
						t.Fatalf("transient error %v matches %v", err, s)
					}
				}
			}
		})
	}
}

func TestToken_BadJSONAndEmptyToken(t *testing.T) {
	for name, body := range map[string]string{"bad json": `{`, "empty token": `{"token":""}`} {
		t.Run(name, func(t *testing.T) {
			now := fixedNow
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusCreated)
				fmt.Fprint(w, body)
			}, &now)
			if _, err := c.Token(context.Background(), 1); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}
