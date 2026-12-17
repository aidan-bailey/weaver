package handler

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
	"github.com/aidan-bailey/weaver/internal/webpush"
)

// --- fakes of what service.PushService stores and sends through ---

// phRepo is an in-memory service.PushRepo. A device is one row per endpoint.
type phRepo struct {
	subs    []model.PushSubscription
	hasKeys bool
	pub     string
	enc     string
}

func (r *phRepo) index(endpoint string) int {
	for i := range r.subs {
		if r.subs[i].Endpoint == endpoint {
			return i
		}
	}
	return -1
}

// UpsertSubscription stores the device; the same endpoint again becomes the new caller's.
func (r *phRepo) UpsertSubscription(_ context.Context, sub *model.PushSubscription) error {
	row := *sub
	if row.ID == uuid.Nil {
		row.ID = uuid.New()
	}
	if i := r.index(sub.Endpoint); i >= 0 {
		row.ID = r.subs[i].ID
		r.subs[i] = row
		return nil
	}
	r.subs = append(r.subs, row)
	return nil
}

func (r *phRepo) PruneSubscriptions(context.Context, uuid.UUID, int) error { return nil }

func (r *phRepo) GetSubscription(_ context.Context, userID uuid.UUID, endpoint string) (*model.PushSubscription, error) {
	if i := r.index(endpoint); i >= 0 && r.subs[i].UserID == userID {
		cp := r.subs[i]
		return &cp, nil
	}
	return nil, model.ErrNotFound
}

func (r *phRepo) ListSubscriptions(_ context.Context, userID uuid.UUID) ([]model.PushSubscription, error) {
	var out []model.PushSubscription
	for _, s := range r.subs {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r *phRepo) DeleteSubscription(_ context.Context, userID uuid.UUID, endpoint string) error {
	if i := r.index(endpoint); i >= 0 && r.subs[i].UserID == userID {
		r.subs = append(r.subs[:i], r.subs[i+1:]...)
	}
	return nil
}

func (r *phRepo) DeleteSubscriptionByID(_ context.Context, id uuid.UUID) error {
	for i := range r.subs {
		if r.subs[i].ID == id {
			r.subs = append(r.subs[:i], r.subs[i+1:]...)
			return nil
		}
	}
	return nil
}

func (r *phRepo) MarkSubscriptionSuccess(context.Context, uuid.UUID, time.Time) error { return nil }

func (r *phRepo) EnsureKeys(_ context.Context, publicKey, privateKeyEnc string) (string, string, error) {
	if !r.hasKeys {
		r.hasKeys, r.pub, r.enc = true, publicKey, privateKeyEnc
	}
	return r.pub, r.enc, nil
}

func (r *phRepo) GetKeys(context.Context) (string, string, error) {
	if !r.hasKeys {
		return "", "", model.ErrNotFound
	}
	return r.pub, r.enc, nil
}

// phSender answers every send with one result.
type phSender struct {
	res   webpush.Result
	calls int
}

func (s *phSender) Send(context.Context, webpush.Subscription, webpush.Keys, []byte) (webpush.Result, error) {
	s.calls++
	return s.res, nil
}

type phCipher struct{}

func (phCipher) Encrypt(plain string) (string, error) { return "enc:" + plain, nil }
func (phCipher) Decrypt(enc string) (string, error)   { return strings.TrimPrefix(enc, "enc:"), nil }

// phSettings has no settings: the language falls back to English and the brand to Weaver.
type phSettings struct{}

func (phSettings) Get(context.Context, uuid.UUID, *uuid.UUID, string) (*model.UserSetting, error) {
	return nil, model.ErrNotFound
}

type phSystemSettings struct{}

func (phSystemSettings) Get(context.Context, string) (*model.SystemSetting, error) {
	return nil, model.ErrNotFound
}

type phFixture struct {
	router http.Handler
	repo   *phRepo
	sender *phSender
}

func newPushFixture(t *testing.T) *phFixture {
	t.Helper()
	f := &phFixture{repo: &phRepo{}, sender: &phSender{res: webpush.Result{Outcome: webpush.Delivered, Status: 201}}}
	svc := service.NewPushService(service.PushDeps{
		Repo: f.repo, Sender: f.sender, Cipher: phCipher{},
		UserSettings: phSettings{}, SystemSettings: phSystemSettings{},
		BaseURL: "https://w.example",
		GenerateKeys: func() (webpush.Keys, error) {
			return webpush.Keys{Public: "PUBLIC-KEY", Private: "PRIVATE-KEY"}, nil
		},
	})
	h := NewPushHandler(svc)
	r := chi.NewRouter()
	r.Route("/api/v1/user/push", func(r chi.Router) {
		r.Get("/", h.Config)
		r.Post("/subscriptions", h.Subscribe)
		r.Delete("/subscriptions", h.Unsubscribe)
		r.Post("/test", h.Test)
	})
	f.router = r
	return f
}

// do sends a request as info (nobody when nil).
func (f *phFixture) do(info *model.AuthInfo, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("User-Agent", "TestAgent/1.0 (iPhone)")
	if info != nil {
		req = authRequest(req, info)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

func phUser() *model.AuthInfo { return &model.AuthInfo{UserID: uuid.New()} }

func phEndpoint(n string) string { return "https://web.push.apple.com/" + n }

// phSubscribeBody is what PushSubscription.toJSON() gives for a valid subscription.
func phSubscribeBody(endpoint string) string {
	p256dh := make([]byte, 65)
	p256dh[0] = 0x04
	b, _ := json.Marshal(map[string]any{
		"endpoint":       endpoint,
		"expirationTime": nil,
		"keys": map[string]string{
			"p256dh": base64.RawURLEncoding.EncodeToString(p256dh),
			"auth":   base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		},
	})
	return string(b)
}

func phTestBody(endpoint string) string {
	b, _ := json.Marshal(map[string]string{"endpoint": endpoint})
	return string(b)
}

type phError struct {
	Error struct {
		Code     string            `json:"code"`
		ErrorKey string            `json:"error_key"`
		Params   map[string]string `json:"params"`
	} `json:"error"`
}

func wantPushError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, key string) phError {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body %s", rec.Code, status, rec.Body.String())
	}
	var e phError
	if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil {
		t.Fatalf("decoding error body %q: %v", rec.Body.String(), err)
	}
	if e.Error.Code != code || e.Error.ErrorKey != key {
		t.Fatalf("error = code %q key %q, want code %q key %q", e.Error.Code, e.Error.ErrorKey, code, key)
	}
	return e
}

// --- tests ---

func TestPushHandler_SignedOutRefused(t *testing.T) {
	f := newPushFixture(t)
	cases := []struct{ method, target, body string }{
		{http.MethodGet, "/api/v1/user/push", ""},
		{http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("a"))},
		{http.MethodDelete, "/api/v1/user/push/subscriptions?endpoint=" + url.QueryEscape(phEndpoint("a")), ""},
		{http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("a"))},
	}
	for _, c := range cases {
		rec := f.do(nil, c.method, c.target, c.body)
		wantPushError(t, rec, http.StatusUnauthorized, CodeUnauthorized, "")
	}
	if len(f.repo.subs) != 0 || f.sender.calls != 0 {
		t.Fatalf("a signed-out request stored %d devices and sent %d pushes", len(f.repo.subs), f.sender.calls)
	}
}

func TestPushHandler_Config_ReturnsThePublicKey(t *testing.T) {
	f := newPushFixture(t)
	rec := f.do(phUser(), http.MethodGet, "/api/v1/user/push", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Data struct {
			PublicKey string `json:"public_key"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.PublicKey != "PUBLIC-KEY" {
		t.Fatalf("public_key = %q, want PUBLIC-KEY", resp.Data.PublicKey)
	}
}

func TestPushHandler_Subscribe_StoresTheDevice(t *testing.T) {
	f := newPushFixture(t)
	info := phUser()
	body := phSubscribeBody(phEndpoint("device-1"))
	if !strings.Contains(body, `"expirationTime":null`) {
		t.Fatalf("the body should carry expirationTime like toJSON(): %s", body)
	}
	rec := f.do(info, http.MethodPost, "/api/v1/user/push/subscriptions", body)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if len(f.repo.subs) != 1 {
		t.Fatalf("stored %d devices, want 1", len(f.repo.subs))
	}
	got := f.repo.subs[0]
	var in struct {
		Keys struct{ P256dh, Auth string } `json:"keys"`
	}
	_ = json.Unmarshal([]byte(body), &in)
	if got.UserID != info.UserID || got.Endpoint != phEndpoint("device-1") ||
		got.P256dh != in.Keys.P256dh || got.Auth != in.Keys.Auth || got.UserAgent != "TestAgent/1.0 (iPhone)" {
		t.Fatalf("stored row = %+v", got)
	}
}

func TestPushHandler_Subscribe_UnlistedHostHasItsOwnKey(t *testing.T) {
	f := newPushFixture(t)
	rec := f.do(phUser(), http.MethodPost, "/api/v1/user/push/subscriptions",
		phSubscribeBody("https://push.example.org/x"))
	wantPushError(t, rec, http.StatusBadRequest, CodeValidationError, "push_endpoint_not_allowed")
	if len(f.repo.subs) != 0 {
		t.Fatalf("stored %d devices, want none", len(f.repo.subs))
	}
}

func TestPushHandler_Subscribe_BadKeysRefused(t *testing.T) {
	good := phSubscribeBody(phEndpoint("device-1"))
	with := func(mutate func(m map[string]any, keys map[string]any)) string {
		var m map[string]any
		_ = json.Unmarshal([]byte(good), &m)
		mutate(m, m["keys"].(map[string]any))
		b, _ := json.Marshal(m)
		return string(b)
	}
	cases := map[string]string{
		"15-byte auth": with(func(_, k map[string]any) {
			k["auth"] = base64.RawURLEncoding.EncodeToString(make([]byte, 15))
		}),
		"p256dh not base64": with(func(_, k map[string]any) { k["p256dh"] = "not base64 !!" }),
		"10,000-character endpoint": with(func(m, _ map[string]any) {
			m["endpoint"] = phEndpoint(strings.Repeat("x", 10000))
		}),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			f := newPushFixture(t)
			rec := f.do(phUser(), http.MethodPost, "/api/v1/user/push/subscriptions", body)
			wantPushError(t, rec, http.StatusBadRequest, CodeValidationError, "push_subscription_invalid")
			if len(f.repo.subs) != 0 {
				t.Fatalf("stored %d devices, want none", len(f.repo.subs))
			}
		})
	}
	t.Run("not JSON", func(t *testing.T) {
		f := newPushFixture(t)
		rec := f.do(phUser(), http.MethodPost, "/api/v1/user/push/subscriptions", "endpoint=nope")
		wantPushError(t, rec, http.StatusBadRequest, CodeValidationError, "")
		if len(f.repo.subs) != 0 {
			t.Fatalf("stored %d devices, want none", len(f.repo.subs))
		}
	})
}

func TestPushHandler_Subscribe_MovesTheDeviceToTheCaller(t *testing.T) {
	f := newPushFixture(t)
	a, b := phUser(), phUser()
	body := phSubscribeBody(phEndpoint("shared"))
	for _, u := range []*model.AuthInfo{a, b} {
		if rec := f.do(u, http.MethodPost, "/api/v1/user/push/subscriptions", body); rec.Code != http.StatusNoContent {
			t.Fatalf("subscribe status = %d; body %s", rec.Code, rec.Body.String())
		}
	}
	if len(f.repo.subs) != 1 || f.repo.subs[0].UserID != b.UserID {
		t.Fatalf("rows = %+v, want one row owned by B", f.repo.subs)
	}
	rec := f.do(a, http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("shared")))
	wantPushError(t, rec, http.StatusNotFound, CodeNotFound, "push_subscription_not_found")
	if f.sender.calls != 0 {
		t.Fatalf("A's test reached the push service %d times", f.sender.calls)
	}
}

func TestPushHandler_Unsubscribe(t *testing.T) {
	f := newPushFixture(t)
	a, b := phUser(), phUser()
	f.do(a, http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("mine")))
	f.do(b, http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("theirs")))

	rec := f.do(a, http.MethodDelete, "/api/v1/user/push/subscriptions?endpoint="+url.QueryEscape(phEndpoint("mine")), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
	}
	if f.repo.index(phEndpoint("mine")) >= 0 {
		t.Fatal("the caller's row is still there")
	}

	rec = f.do(a, http.MethodDelete, "/api/v1/user/push/subscriptions", "")
	wantPushError(t, rec, http.StatusBadRequest, CodeValidationError, "")

	rec = f.do(a, http.MethodDelete, "/api/v1/user/push/subscriptions?endpoint="+url.QueryEscape(phEndpoint("theirs")), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("another user's endpoint: status = %d, want 204", rec.Code)
	}
	if f.repo.index(phEndpoint("theirs")) < 0 {
		t.Fatal("another user's row was removed")
	}
}

func TestPushHandler_Test_Answers(t *testing.T) {
	t.Run("delivered", func(t *testing.T) {
		f := newPushFixture(t)
		info := phUser()
		f.do(info, http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("d")))
		rec := f.do(info, http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("d")))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d; body %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Data struct {
				Delivered bool `json:"delivered"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.Data.Delivered {
			t.Fatalf("body = %s (err %v), want delivered true", rec.Body.String(), err)
		}
	})
	t.Run("gone", func(t *testing.T) {
		f := newPushFixture(t)
		f.sender.res = webpush.Result{Outcome: webpush.Gone, Status: 410}
		info := phUser()
		f.do(info, http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("d")))
		rec := f.do(info, http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("d")))
		wantPushError(t, rec, http.StatusNotFound, CodeNotFound, "push_subscription_gone")
	})
	t.Run("refused", func(t *testing.T) {
		f := newPushFixture(t)
		f.sender.res = webpush.Result{Outcome: webpush.Failed, Status: 403}
		info := phUser()
		f.do(info, http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("d")))
		rec := f.do(info, http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("d")))
		e := wantPushError(t, rec, http.StatusServiceUnavailable, CodeUnavailable, "push_send_failed")
		if e.Error.Params["status"] != "403" {
			t.Fatalf("params = %v, want status 403", e.Error.Params)
		}
	})
	t.Run("no answer", func(t *testing.T) {
		f := newPushFixture(t)
		f.sender.res = webpush.Result{Outcome: webpush.Failed} // status 0: the push service never answered
		info := phUser()
		f.do(info, http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("d")))
		rec := f.do(info, http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("d")))
		e := wantPushError(t, rec, http.StatusServiceUnavailable, CodeUnavailable, "push_send_unreachable")
		if len(e.Error.Params) != 0 {
			t.Fatalf("params = %v, want none", e.Error.Params)
		}
	})
	t.Run("no endpoint", func(t *testing.T) {
		f := newPushFixture(t)
		rec := f.do(phUser(), http.MethodPost, "/api/v1/user/push/test", `{}`)
		wantPushError(t, rec, http.StatusBadRequest, CodeValidationError, "")
	})
}

func TestPushHandler_Test_OncePerTenSeconds(t *testing.T) {
	f := newPushFixture(t)
	info := phUser()
	f.do(info, http.MethodPost, "/api/v1/user/push/subscriptions", phSubscribeBody(phEndpoint("d")))
	if rec := f.do(info, http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("d"))); rec.Code != http.StatusOK {
		t.Fatalf("first test: status = %d; body %s", rec.Code, rec.Body.String())
	}
	rec := f.do(info, http.MethodPost, "/api/v1/user/push/test", phTestBody(phEndpoint("d")))
	wantPushError(t, rec, http.StatusTooManyRequests, CodeRateLimitExceeded, "push_test_too_soon")
	if f.sender.calls != 1 {
		t.Fatalf("the push service got %d sends, want 1", f.sender.calls)
	}
}
