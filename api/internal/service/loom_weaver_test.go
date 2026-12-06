package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

const (
	lwToken     = "loom-token"
	lwWeaverURL = "http://localhost:8080"
	lwAgent     = "agent@example.com"
)

// stubLoom stands in for loom's integration listener: it answers
// PUT /api/v1/weaver with status (204 by default) and records each body,
// with the order of events in the shared log.
type stubLoom struct {
	mu       sync.Mutex
	status   int
	message  string
	received []map[string]string
	auth     []string
	events   *[]string
}

func (s *stubLoom) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method != http.MethodPut || r.URL.Path != "/api/v1/weaver" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	b, _ := io.ReadAll(r.Body)
	var body map[string]string
	_ = json.Unmarshal(b, &body)
	s.received = append(s.received, body)
	s.auth = append(s.auth, r.Header.Get("Authorization"))
	status := s.status
	if status == 0 {
		status = http.StatusNoContent
	}
	if status == http.StatusNoContent {
		*s.events = append(*s.events, "delivered "+body["api_key"])
	}
	w.WriteHeader(status)
	if s.message != "" {
		_, _ = w.Write([]byte(`{"error":"` + s.message + `"}`))
	}
}

func (s *stubLoom) set(status int, message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status, s.message = status, message
}

// lwKeys is an in-memory API key table: it mints (as *AuthService does),
// lists a user's user keys and revokes by ID, recording each in the log.
type lwKeys struct {
	keys    []model.APIKey
	secrets map[uuid.UUID]string
	events  *[]string

	mintErr   error
	listErr   error
	deleteErr error
	minted    int
	// beforeList runs as ListByUserID starts, before it checks its context
	// the way a database call would.
	beforeList func()
}

func (k *lwKeys) CreateAPIKey(_ context.Context, userID uuid.UUID, name string, permissions []string, expiresAt *time.Time) (*model.APIKey, string, error) {
	if k.mintErr != nil {
		return nil, "", k.mintErr
	}
	k.minted++
	key := model.APIKey{
		ID: uuid.New(), UserID: &userID, Type: model.KeyTypeUser, Name: name, Permissions: permissions, ExpiresAt: expiresAt,
	}
	secret := "wvk_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	k.keys = append(k.keys, key)
	k.secrets[key.ID] = secret
	*k.events = append(*k.events, "minted "+secret)
	return &key, secret, nil
}

func (k *lwKeys) ListByUserID(ctx context.Context, userID uuid.UUID) ([]model.APIKey, error) {
	if k.beforeList != nil {
		k.beforeList()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if k.listErr != nil {
		return nil, k.listErr
	}
	var out []model.APIKey
	for _, key := range k.keys {
		if key.UserID != nil && *key.UserID == userID && key.Type == model.KeyTypeUser {
			out = append(out, key)
		}
	}
	return out, nil
}

func (k *lwKeys) DeleteByID(ctx context.Context, id uuid.UUID) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if k.deleteErr != nil {
		return k.deleteErr
	}
	for i, key := range k.keys {
		if key.ID == id {
			k.keys = append(k.keys[:i], k.keys[i+1:]...)
			*k.events = append(*k.events, "revoked "+key.Name+" "+id.String())
			return nil
		}
	}
	return model.ErrNotFound
}

func (k *lwKeys) has(id uuid.UUID) bool {
	for _, key := range k.keys {
		if key.ID == id {
			return true
		}
	}
	return false
}

// add stores a key minted before this start.
func (k *lwKeys) add(userID uuid.UUID, name string) uuid.UUID {
	key := model.APIKey{ID: uuid.New(), UserID: &userID, Type: model.KeyTypeUser, Name: name}
	k.keys = append(k.keys, key)
	return key.ID
}

// lwUsers answers GetByEmail from a queue of results, repeating the last.
type lwUsers struct {
	results []lwUserResult
	calls   int
	emails  []string
}

type lwUserResult struct {
	user *model.User
	err  error
}

func (u *lwUsers) GetByEmail(_ context.Context, email string) (*model.User, error) {
	u.emails = append(u.emails, email)
	r := u.results[min(u.calls, len(u.results)-1)]
	u.calls++
	return r.user, r.err
}

type lwEnv struct {
	conn   *LoomWeaverConnector
	loom   *stubLoom
	keys   *lwKeys
	users  *lwUsers
	bot    *model.User
	events []string
	sleeps []time.Duration
	// onSleep runs at each backoff, before it returns; it may cancel.
	onSleep func(n int) error
	logs    bytes.Buffer
}

// newLWEnv is a connector whose agent user exists and is active, pointed at a
// stub loom that accepts, unless url replaces the stub's address.
func newLWEnv(t *testing.T, url string) *lwEnv {
	t.Helper()
	e := &lwEnv{bot: &model.User{ID: uuid.New(), Email: lwAgent, IsActive: true}}
	e.loom = &stubLoom{events: &e.events}
	e.keys = &lwKeys{secrets: map[uuid.UUID]string{}, events: &e.events}
	e.users = &lwUsers{results: []lwUserResult{{user: e.bot}}}
	if url == "" {
		srv := httptest.NewServer(e.loom)
		t.Cleanup(srv.Close)
		url = srv.URL
	}
	e.conn = NewLoomWeaverConnector(LoomWeaverDeps{
		Loom: loom.New(url, lwToken), Users: e.users, KeyMinter: e.keys, Keys: e.keys,
		AgentUserEmail: lwAgent, WeaverURL: lwWeaverURL,
		Sleep: func(ctx context.Context, d time.Duration) error {
			e.sleeps = append(e.sleeps, d)
			if e.onSleep != nil {
				if err := e.onSleep(len(e.sleeps)); err != nil {
					return err
				}
			}
			return ctx.Err()
		},
	})
	return e
}

func (e *lwEnv) run() error {
	ctx := zerolog.New(&e.logs).WithContext(context.Background())
	return e.conn.Run(ctx)
}

// newKey is the key this start minted: the one not in before.
func (e *lwEnv) mintedKey(t *testing.T) model.APIKey {
	t.Helper()
	if e.keys.minted != 1 {
		t.Fatalf("minted %d keys, want 1", e.keys.minted)
	}
	for _, k := range e.keys.keys {
		if k.Name == LoomMemorySyncKeyName && e.keys.secrets[k.ID] != "" {
			return k
		}
	}
	t.Fatalf("no minted key left in %v", e.keys.keys)
	return model.APIKey{}
}

func TestLoomWeaver_DeliversTheURLAndANewReadWriteKey(t *testing.T) {
	e := newLWEnv(t, "")
	if err := e.run(); err != nil {
		t.Fatal(err)
	}
	key := e.mintedKey(t)
	if *key.UserID != e.bot.ID || key.ExpiresAt != nil {
		t.Errorf("key user %v expires %v, want the agent user and no expiry", key.UserID, key.ExpiresAt)
	}
	if len(key.Permissions) != 2 || key.Permissions[0] != model.PermissionRead || key.Permissions[1] != model.PermissionWrite {
		t.Errorf("permissions = %v, want read and write", key.Permissions)
	}
	if len(e.loom.received) != 1 {
		t.Fatalf("loom got %d pushes, want 1", len(e.loom.received))
	}
	got := e.loom.received[0]
	if len(got) != 2 || got["url"] != lwWeaverURL || got["api_key"] != e.keys.secrets[key.ID] {
		t.Errorf("loom got %v, want the URL and the minted key", got)
	}
	if e.loom.auth[0] != "Bearer "+lwToken {
		t.Errorf("auth = %q, want the integration token", e.loom.auth[0])
	}
	if len(e.users.emails) != 1 || e.users.emails[0] != lwAgent {
		t.Errorf("looked up %v, want the agent user", e.users.emails)
	}
	if len(e.sleeps) != 0 {
		t.Errorf("slept %v on a first-time success", e.sleeps)
	}
}

// Loom pauses sync on a 401, so the previous key is revoked only once loom
// holds the new one; the agent's other keys (a session's) stay.
func TestLoomWeaver_RevokesThePreviousKeyAfterDelivery(t *testing.T) {
	e := newLWEnv(t, "")
	old := e.keys.add(e.bot.ID, LoomMemorySyncKeyName)
	older := e.keys.add(e.bot.ID, LoomMemorySyncKeyName)
	session := e.keys.add(e.bot.ID, "loom P-1")
	someoneElse := e.keys.add(uuid.New(), LoomMemorySyncKeyName)

	if err := e.run(); err != nil {
		t.Fatal(err)
	}
	key := e.mintedKey(t)
	if e.keys.has(old) || e.keys.has(older) {
		t.Errorf("a previous memory sync key survived: %v", e.keys.keys)
	}
	if !e.keys.has(key.ID) || !e.keys.has(session) || !e.keys.has(someoneElse) {
		t.Errorf("revoked a key it should keep: %v", e.keys.keys)
	}
	secret := e.keys.secrets[key.ID]
	want := []string{"minted " + secret, "delivered " + secret}
	if len(e.events) != 4 || e.events[0] != want[0] || e.events[1] != want[1] ||
		!strings.HasPrefix(e.events[2], "revoked "+LoomMemorySyncKeyName) || !strings.HasPrefix(e.events[3], "revoked "+LoomMemorySyncKeyName) {
		t.Errorf("events = %v, want mint, delivery, then the two revocations", e.events)
	}
}

// reserveAddr is a local address nothing listens on, until listen is called.
func reserveAddr(t *testing.T) (addr string, listen func(http.Handler)) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr = l.Addr().String()
	_ = l.Close()
	return addr, func(h http.Handler) {
		l, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("relistening on %s: %v", addr, err)
		}
		srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: h}}
		srv.Start()
		t.Cleanup(srv.Close)
	}
}

// Loom may be down when Weaver starts: the push is retried with backoff,
// re-sending the one key it minted, until loom is up and accepts.
func TestLoomWeaver_RetriesUntilLoomIsUp(t *testing.T) {
	addr, listen := reserveAddr(t)
	e := newLWEnv(t, "http://"+addr)
	old := e.keys.add(e.bot.ID, LoomMemorySyncKeyName)
	e.onSleep = func(n int) error {
		if n == 3 {
			listen(e.loom)
		}
		return nil
	}

	if err := e.run(); err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}; !equalDurations(e.sleeps, want) {
		t.Errorf("sleeps = %v, want %v", e.sleeps, want)
	}
	key := e.mintedKey(t)
	if len(e.loom.received) != 1 || e.loom.received[0]["api_key"] != e.keys.secrets[key.ID] {
		t.Errorf("loom got %v, want the one minted key", e.loom.received)
	}
	if e.keys.has(old) {
		t.Errorf("the previous key survived a delivery")
	}
	if !strings.Contains(e.logs.String(), "retrying") {
		t.Errorf("no retry was logged: %s", e.logs.String())
	}
}

func equalDurations(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// A 5xx, a 401 (a token loom does not know yet) and a 404 (a loom without the
// route, until it is upgraded) are retried; the backoff doubles to its cap.
func TestLoomWeaver_RetriesFailuresWithCappedBackoff(t *testing.T) {
	for name, status := range map[string]int{"5xx": 503, "unauthorized": 401, "no route": 404} {
		t.Run(name, func(t *testing.T) {
			e := newLWEnv(t, "")
			e.loom.set(status, "nope")
			e.onSleep = func(n int) error {
				if n == 7 {
					e.loom.set(http.StatusNoContent, "")
				}
				return nil
			}
			if err := e.run(); err != nil {
				t.Fatal(err)
			}
			want := []time.Duration{1, 2, 4, 8, 16, 30, 30}
			for i := range want {
				want[i] *= time.Second
			}
			if !equalDurations(e.sleeps, want) {
				t.Errorf("sleeps = %v, want %v", e.sleeps, want)
			}
			if len(e.loom.received) != 8 || e.keys.minted != 1 {
				t.Errorf("pushes %d, minted %d; want 8 pushes of one key", len(e.loom.received), e.keys.minted)
			}
		})
	}
}

// A 400 is final: the URL and key it refused are fixed for the process, so
// the push stops, and the key loom never took is revoked. The previous key
// stays, since loom may still hold it.
func TestLoomWeaver_RefusalStopsAndRevokesTheUndeliveredKey(t *testing.T) {
	e := newLWEnv(t, "")
	old := e.keys.add(e.bot.ID, LoomMemorySyncKeyName)
	e.loom.set(http.StatusBadRequest, "the URL must be the API base, with no path")

	err := e.run()
	var rej *loom.RejectedError
	if !errors.As(err, &rej) || rej.Message != "the URL must be the API base, with no path" {
		t.Fatalf("err = %v, want loom's refusal", err)
	}
	if len(e.sleeps) != 0 {
		t.Errorf("retried a refusal: slept %v", e.sleeps)
	}
	if e.keys.minted != 1 || len(e.keys.keys) != 1 || !e.keys.has(old) {
		t.Errorf("keys = %v, want only the previous one", e.keys.keys)
	}
}

// The agent user may not exist yet when Weaver starts (an admin creates it
// later), or may be inactive: nothing is minted until it is there.
func TestLoomWeaver_WaitsForAnActiveAgentUser(t *testing.T) {
	e := newLWEnv(t, "")
	inactive := *e.bot
	inactive.IsActive = false
	e.users.results = []lwUserResult{{err: model.ErrNotFound}, {user: &inactive}, {err: errors.New("db down")}, {user: e.bot}}

	if err := e.run(); err != nil {
		t.Fatal(err)
	}
	if len(e.sleeps) != 3 || e.users.calls != 4 {
		t.Errorf("sleeps %v, lookups %d; want three retries", e.sleeps, e.users.calls)
	}
	if key := e.mintedKey(t); *key.UserID != e.bot.ID {
		t.Errorf("minted for %v", key.UserID)
	}
	for _, want := range []string{"not found", "inactive", "db down"} {
		if !strings.Contains(e.logs.String(), want) {
			t.Errorf("logs lack %q: %s", want, e.logs.String())
		}
	}
}

func TestLoomWeaver_RetriesAFailedMint(t *testing.T) {
	e := newLWEnv(t, "")
	e.keys.mintErr = errors.New("db down")
	e.onSleep = func(int) error {
		e.keys.mintErr = nil
		return nil
	}
	if err := e.run(); err != nil {
		t.Fatal(err)
	}
	if len(e.sleeps) != 1 || len(e.loom.received) != 1 {
		t.Errorf("sleeps %v, pushes %d; want one retry and one push", e.sleeps, len(e.loom.received))
	}
}

// Shutdown ends the retries; the undelivered key stays for the next start's
// delivery to revoke.
func TestLoomWeaver_StopsOnShutdown(t *testing.T) {
	addr, _ := reserveAddr(t)
	e := newLWEnv(t, "http://"+addr)
	e.onSleep = func(int) error { return context.Canceled }

	if err := e.run(); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if e.keys.minted != 1 || len(e.keys.keys) != 1 {
		t.Errorf("keys = %v, want the undelivered one left", e.keys.keys)
	}
}

func TestLoomWeaver_StopsWithoutRetryOnceCancelled(t *testing.T) {
	e := newLWEnv(t, "")
	e.loom.set(503, "")
	ctx, cancel := context.WithCancel(zerolog.New(&e.logs).WithContext(context.Background()))
	cancel()
	if err := e.conn.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(e.sleeps) != 0 || strings.Contains(e.logs.String(), "retrying") {
		t.Errorf("a cancelled run retried: sleeps %v, logs %s", e.sleeps, e.logs.String())
	}
}

// A failed revocation of the previous key is logged; loom has the new key,
// so the run still succeeds.
func TestLoomWeaver_RevokeFailureAfterDeliveryIsLogged(t *testing.T) {
	for name, set := range map[string]func(k *lwKeys){
		"list":   func(k *lwKeys) { k.listErr = errors.New("list failed") },
		"delete": func(k *lwKeys) { k.deleteErr = errors.New("delete failed") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newLWEnv(t, "")
			e.keys.add(e.bot.ID, LoomMemorySyncKeyName)
			set(e.keys)
			if err := e.run(); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(e.logs.String(), name+" failed") {
				t.Errorf("logs lack the %s failure: %s", name, e.logs.String())
			}
		})
	}
}

// Loom holds the new key, so a shutdown that starts as the previous key is
// being revoked must not leave that key valid.
func TestLoomWeaver_RevocationOutlivesShutdown(t *testing.T) {
	e := newLWEnv(t, "")
	old := e.keys.add(e.bot.ID, LoomMemorySyncKeyName)
	ctx, cancel := context.WithCancel(zerolog.New(&e.logs).WithContext(context.Background()))
	defer cancel()
	e.keys.beforeList = cancel

	if err := e.conn.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if e.keys.has(old) {
		t.Errorf("the previous key survived a shutdown during revocation")
	}
	if strings.Contains(e.logs.String(), "error") {
		t.Errorf("revocation logged an error: %s", e.logs.String())
	}
}

// The key appears in no log line, through retries and a refusal.
func TestLoomWeaver_NeverLogsTheKey(t *testing.T) {
	e := newLWEnv(t, "")
	e.loom.set(503, "busy")
	e.onSleep = func(n int) error {
		if n == 2 {
			e.loom.set(http.StatusBadRequest, "the API key must be a Weaver API key")
		}
		return nil
	}
	err := e.run()
	if err == nil {
		t.Fatal("a refused run succeeded")
	}
	if len(e.loom.received) == 0 {
		t.Fatal("loom got nothing")
	}
	secret := e.loom.received[0]["api_key"]
	if !strings.HasPrefix(secret, "wvk_") {
		t.Fatalf("loom got key %q", secret)
	}
	if logs := e.logs.String(); strings.Contains(logs, secret) || strings.Contains(logs, secret[4:]) {
		t.Errorf("the key is in the logs: %s", logs)
	}
	if strings.Contains(err.Error(), secret[4:]) {
		t.Errorf("the key is in the error: %v", err)
	}
}
