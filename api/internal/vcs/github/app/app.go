// Package app authenticates to GitHub as a GitHub App: it signs App JWTs,
// mints and caches installation access tokens, and lists the App's
// installations and the repositories an installation can see.
package app

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/aidan-bailey/weaver/internal/vcs"
)

const (
	apiVersion     = "2022-11-28"
	requestTimeout = 10 * time.Second
	maxBodyBytes   = 1 << 20
	// tokenRefreshMargin is how long before expiry a cached token is replaced.
	tokenRefreshMargin = 5 * time.Minute
	// GitHub rejects an App JWT that expires more than 10 minutes ahead; the
	// backdated iat and the shorter lifetime absorb clock drift.
	jwtBackdate = 60 * time.Second
	jwtLifetime = 9 * time.Minute
)

type cachedToken struct {
	value     string
	expiresAt time.Time
}

// Client calls the GitHub REST API as one GitHub App. It is safe for
// concurrent use; installation tokens are cached in memory per process.
type Client struct {
	baseURL  string
	clientID string
	key      *rsa.PrivateKey
	http     *http.Client
	now      func() time.Time

	mu     sync.Mutex
	locks  map[int64]*sync.Mutex
	tokens map[int64]cachedToken
}

// New returns a Client for the App with clientID (the JWT issuer) and key,
// calling the API at baseURL. A nil httpClient uses http.DefaultClient.
func New(baseURL, clientID string, key *rsa.PrivateKey, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		clientID: clientID,
		key:      key,
		http:     httpClient,
		now:      time.Now,
		locks:    map[int64]*sync.Mutex{},
		tokens:   map[int64]cachedToken{},
	}
}

// appJWT signs a fresh App JWT.
func (c *Client) appJWT() (string, error) {
	now := c.now()
	claims := jwt.RegisteredClaims{
		Issuer:    c.clientID,
		IssuedAt:  jwt.NewNumericDate(now.Add(-jwtBackdate)),
		ExpiresAt: jwt.NewNumericDate(now.Add(jwtLifetime)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, claims).SignedString(c.key)
	if err != nil {
		return "", fmt.Errorf("signing github app jwt: %w", err)
	}
	return signed, nil
}

func (c *Client) installationLock(id int64) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.locks[id]
	if !ok {
		l = &sync.Mutex{}
		c.locks[id] = l
	}
	return l
}

func (c *Client) forget(id int64) {
	c.mu.Lock()
	delete(c.tokens, id)
	c.mu.Unlock()
}

// Token returns an access token for installationID: the cached one while it
// has more than tokenRefreshMargin left, otherwise a newly minted one.
// Concurrent misses for one installation mint once. Errors match
// vcs.ErrInstallationGone (404), vcs.ErrRateLimited, vcs.ErrInstallationSuspended
// (other 403), vcs.ErrAppAuth (401), or none of them for a transient failure.
func (c *Client) Token(ctx context.Context, installationID int64) (string, error) {
	lock := c.installationLock(installationID)
	lock.Lock()
	defer lock.Unlock()

	c.mu.Lock()
	cached, ok := c.tokens[installationID]
	c.mu.Unlock()
	if ok && cached.expiresAt.Sub(c.now()) > tokenRefreshMargin {
		return cached.value, nil
	}

	appJWT, err := c.appJWT()
	if err != nil {
		return "", err
	}
	endpoint := fmt.Sprintf("%s/app/installations/%d/access_tokens", c.baseURL, installationID)
	resp, err := c.do(ctx, http.MethodPost, endpoint, appJWT)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		c.forget(installationID)
		return "", installationError(resp)
	}

	var body struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := decode(resp, &body); err != nil {
		return "", err
	}
	if body.Token == "" {
		return "", errors.New("github returned an empty installation token")
	}
	c.mu.Lock()
	c.tokens[installationID] = cachedToken{value: body.Token, expiresAt: body.ExpiresAt}
	c.mu.Unlock()
	return body.Token, nil
}

// installationError maps a failed response to a request about one installation.
func installationError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return vcs.ErrInstallationGone
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return vcs.ErrRateLimited
	case resp.StatusCode == http.StatusForbidden:
		return vcs.ErrInstallationSuspended
	case resp.StatusCode == http.StatusUnauthorized:
		return vcs.ErrAppAuth
	default:
		return fmt.Errorf("github returned status %d", resp.StatusCode)
	}
}

// appError maps a failed response to a request made with the App JWT.
func appError(resp *http.Response) error {
	switch {
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && isRateLimited(resp.Header):
		return vcs.ErrRateLimited
	case resp.StatusCode == http.StatusUnauthorized:
		return vcs.ErrAppAuth
	default:
		return fmt.Errorf("github returned status %d", resp.StatusCode)
	}
}

func isRateLimited(h http.Header) bool {
	return h.Get("X-RateLimit-Remaining") == "0" || h.Get("Retry-After") != ""
}

// do sends one request with GitHub's headers and a per-request timeout,
// which ends when the response body is closed.
func (c *Client) do(ctx context.Context, method, endpoint, bearer string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("building github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", "Weaver")
	req.Header.Set("Authorization", "Bearer "+bearer)

	resp, err := c.http.Do(req)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("calling github: %w", err)
	}
	resp.Body = cancelOnClose{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	err := b.ReadCloser.Close()
	b.cancel()
	return err
}

func decode(resp *http.Response, v any) error {
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(v); err != nil {
		return fmt.Errorf("decoding github response: %w", err)
	}
	return nil
}
