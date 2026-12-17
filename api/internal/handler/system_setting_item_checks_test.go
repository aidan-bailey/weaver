package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aidan-bailey/weaver/internal/email"
	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// icQueue is the item check queue behind the settings service.
type icQueue struct {
	marks   int
	waiting int
}

func (q *icQueue) MarkAllOpenDue(context.Context, time.Time) (int64, error) {
	q.marks++
	return int64(q.waiting), nil
}

func (q *icQueue) CountWaiting(context.Context) (int, error) { return q.waiting, nil }

// itemChecksRouter wires the admin settings routes and the item checks routes
// the way main.go does, plus the public settings route.
func itemChecksRouter(t *testing.T) (http.Handler, *mockSystemSettingRepo, *icQueue) {
	t.Helper()
	repo := newMockSystemSettingRepo()
	r, queue := itemChecksRouterOver(t, repo)
	return r, repo, queue
}

// itemChecksRouterOver is itemChecksRouter over a repository the test wraps,
// to make a read or a write fail or change its answer.
func itemChecksRouterOver(t *testing.T, repo service.SystemSettingRepositoryInterface) (http.Handler, *icQueue) {
	t.Helper()
	svc := service.NewSystemSettingService(repo)
	queue := &icQueue{}
	svc.SetItemChecks(queue)
	enc := testEncryptor(t)
	h := NewSystemSettingHandler(svc, enc, email.NewSender(enc, repo), testMaxUploadSize)

	r := chi.NewRouter()
	r.Get("/api/v1/settings/public", h.GetPublic)
	r.Route("/api/v1/admin", func(r chi.Router) {
		r.Route("/item-checks", func(r chi.Router) {
			r.Get("/", h.GetItemChecks)
			r.Post("/recheck", h.RecheckItemChecks)
		})
		r.Route("/settings", func(r chi.Router) {
			r.Route("/model_provider", func(r chi.Router) {
				r.Get("/", h.GetModelProvider)
				r.Put("/", h.SetModelProvider)
				r.Delete("/", h.DeleteModelProvider)
			})
			r.Route("/{key}", func(r chi.Router) {
				r.Get("/", h.Get)
				r.Put("/", h.Set)
				r.Delete("/", h.Delete)
			})
		})
	})
	return r, queue
}

func icDo(r http.Handler, ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func icSeed(repo *mockSystemSettingRepo, key, value string) {
	repo.settings[key] = &model.SystemSetting{Key: key, Value: json.RawMessage(value)}
}

// icStored is the stored value of a key, or "<absent>".
func icStored(repo *mockSystemSettingRepo, key string) string {
	if s, ok := repo.settings[key]; ok {
		return string(s.Value)
	}
	return "<absent>"
}

func icSeedPrerequisites(repo *mockSystemSettingRepo) {
	icSeed(repo, model.SettingFeatureSemanticSearch, `true`)
	icSeed(repo, model.SettingModelProvider, `{"provider":"anthropic","model":"claude-haiku-5-5","api_key":"ciphertext"}`)
}

const icSwitchPath = "/api/v1/admin/settings/feature_item_checks"

func TestItemChecks_GenericPutEnforcesPrerequisites(t *testing.T) {
	r, repo, _ := itemChecksRouter(t)
	w := icDo(r, sysAdminCtx(), http.MethodPut, icSwitchPath, `{"value": true}`)
	if got := mpErrorKey(t, w, http.StatusBadRequest); got != "item_checks_needs_semantic_search" {
		t.Fatalf("error_key = %q", got)
	}

	icSeed(repo, model.SettingFeatureSemanticSearch, `true`)
	w = icDo(r, sysAdminCtx(), http.MethodPut, icSwitchPath, `{"value": true}`)
	if got := mpErrorKey(t, w, http.StatusBadRequest); got != "item_checks_needs_model_key" {
		t.Fatalf("error_key = %q", got)
	}

	icSeedPrerequisites(repo)
	w = icDo(r, sysAdminCtx(), http.MethodPut, icSwitchPath, `{"value": true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	if got := string(repo.settings[model.SettingFeatureItemChecks].Value); got != "true" {
		t.Fatalf("stored %s", got)
	}

	w = icDo(r, sysAdminCtx(), http.MethodPut, icSwitchPath, `{"value": "yes"}`)
	if got := mpErrorKey(t, w, http.StatusBadRequest); got != "item_checks_value_invalid" {
		t.Fatalf("error_key = %q", got)
	}
}

func TestItemChecks_ModelProviderDeleteRefused(t *testing.T) {
	r, repo, _ := itemChecksRouter(t)
	// Save the key through its own route, so the mask below reads a real ciphertext.
	mpDecode(t, mpPut(r, mpFirstSave, sysAdminCtx()), http.StatusOK)
	icSeed(repo, model.SettingFeatureSemanticSearch, `true`)
	icSeed(repo, model.SettingFeatureItemChecks, `true`)

	w := icDo(r, sysAdminCtx(), http.MethodDelete, modelProviderPath, "")
	if got := mpErrorKey(t, w, http.StatusBadRequest); got != "model_provider_in_use" {
		t.Fatalf("error_key = %q", got)
	}
	w = icDo(r, sysAdminCtx(), http.MethodGet, modelProviderPath, "")
	if d := mpDecode(t, w, http.StatusOK); d.APIKey != model.PasswordMask {
		t.Fatalf("GET after the refused delete = %+v", d)
	}

	icSeed(repo, model.SettingFeatureItemChecks, `false`)
	if w := icDo(r, sysAdminCtx(), http.MethodDelete, modelProviderPath, ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete with the switch off: %d %s", w.Code, w.Body.String())
	}
}

type icStatusBody struct {
	Data map[string]json.RawMessage `json:"data"`
}

func icStatus(t *testing.T, w *httptest.ResponseRecorder, want int) icStatusBody {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d: %s", w.Code, want, w.Body.String())
	}
	var b icStatusBody
	if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
		t.Fatalf("body %s: %v", w.Body.String(), err)
	}
	return b
}

func TestItemChecks_StatusRoute(t *testing.T) {
	r, repo, queue := itemChecksRouter(t)

	b := icStatus(t, icDo(r, sysAdminCtx(), http.MethodGet, "/api/v1/admin/item-checks", ""), http.StatusOK)
	for _, k := range []string{"enabled", "waiting", "paused"} {
		if _, ok := b.Data[k]; !ok {
			t.Fatalf("response has no %q: %v", k, b.Data)
		}
	}
	if string(b.Data["enabled"]) != "false" || string(b.Data["waiting"]) != "0" || string(b.Data["paused"]) != "null" {
		t.Fatalf("off status = %v", b.Data)
	}

	icSeed(repo, model.SettingFeatureItemChecks, `true`)
	queue.waiting = 12
	b = icStatus(t, icDo(r, sysAdminCtx(), http.MethodGet, "/api/v1/admin/item-checks", ""), http.StatusOK)
	if string(b.Data["enabled"]) != "true" || string(b.Data["waiting"]) != "12" || string(b.Data["paused"]) != "null" {
		t.Fatalf("on status = %v", b.Data)
	}

	icSeed(repo, model.SettingItemChecksStatus, `{"reason":"key_rejected","message":"The provider rejected the key.","since":"2026-12-13T10:00:00Z","retry_at":"2026-12-13T10:02:00Z"}`)
	b = icStatus(t, icDo(r, sysAdminCtx(), http.MethodGet, "/api/v1/admin/item-checks", ""), http.StatusOK)
	var paused map[string]string
	if err := json.Unmarshal(b.Data["paused"], &paused); err != nil {
		t.Fatal(err)
	}
	if paused["reason"] != "key_rejected" || paused["message"] == "" || paused["since"] == "" || paused["retry_at"] == "" {
		t.Fatalf("paused = %v", paused)
	}

	if w := icDo(r, sysUserCtx(), http.MethodGet, "/api/v1/admin/item-checks", ""); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", w.Code)
	}
	if w := icDo(r, context.Background(), http.MethodGet, "/api/v1/admin/item-checks", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", w.Code)
	}
}

func TestItemChecks_RecheckRoute(t *testing.T) {
	r, repo, queue := itemChecksRouter(t)
	const path = "/api/v1/admin/item-checks/recheck"

	w := icDo(r, sysAdminCtx(), http.MethodPost, path, "")
	if got := mpErrorKey(t, w, http.StatusBadRequest); got != "item_checks_off" {
		t.Fatalf("error_key = %q", got)
	}
	if queue.marks != 0 {
		t.Fatal("marked while off")
	}

	icSeed(repo, model.SettingFeatureItemChecks, `true`)
	icSeed(repo, model.SettingItemChecksStatus, `{"reason":"unavailable","message":"m","since":"2026-12-13T10:00:00Z","retry_at":"2026-12-13T10:02:00Z"}`)
	queue.waiting = 3
	b := icStatus(t, icDo(r, sysAdminCtx(), http.MethodPost, path, ""), http.StatusOK)
	if queue.marks != 1 {
		t.Fatalf("marks = %d", queue.marks)
	}
	if string(b.Data["enabled"]) != "true" || string(b.Data["waiting"]) != "3" || string(b.Data["paused"]) != "null" {
		t.Fatalf("recheck status = %v", b.Data)
	}
	if _, ok := repo.settings[model.SettingItemChecksStatus]; ok {
		t.Fatal("the pause survived the recheck")
	}

	if w := icDo(r, sysUserCtx(), http.MethodPost, path, ""); w.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d", w.Code)
	}
	if w := icDo(r, context.Background(), http.MethodPost, path, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d", w.Code)
	}
}

func TestItemChecks_PublicRouteShowsTheSwitch(t *testing.T) {
	r, repo, _ := itemChecksRouter(t)
	icSeed(repo, model.SettingFeatureItemChecks, `true`)
	w := icDo(r, context.Background(), http.MethodGet, "/api/v1/settings/public", "")
	b := icStatus(t, w, http.StatusOK)
	if string(b.Data[model.SettingFeatureItemChecks]) != "true" {
		t.Fatalf("public settings = %v", b.Data)
	}
}

// icFailingReadRepo fails the read of one key, as a database error would.
type icFailingReadRepo struct {
	*mockSystemSettingRepo
	failKey string
}

func (r icFailingReadRepo) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if key == r.failKey {
		return nil, errors.New("read failed")
	}
	return r.mockSystemSettingRepo.Get(ctx, key)
}

// icFlippingRepo answers the read of one key as stored until it has been read
// afterAnswers times, and with false from then on: an admin turning semantic
// search off in the middle of another admin's request.
type icFlippingRepo struct {
	*mockSystemSettingRepo
	key          string
	afterAnswers int
	reads        *int
}

func (r icFlippingRepo) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if key != r.key {
		return r.mockSystemSettingRepo.Get(ctx, key)
	}
	*r.reads++
	if *r.reads > r.afterAnswers {
		return &model.SystemSetting{Key: key, Value: json.RawMessage(`false`)}, nil
	}
	return r.mockSystemSettingRepo.Get(ctx, key)
}

const icSemanticSearchPath = "/api/v1/admin/settings/feature_semantic_search"

func TestItemChecks_SemanticSearchOffWithUnreadableSwitchStoresNothing(t *testing.T) {
	for _, tc := range []struct{ name, method, body string }{
		{"put false", http.MethodPut, `{"value": false}`},
		{"delete", http.MethodDelete, ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockSystemSettingRepo()
			r, _ := itemChecksRouterOver(t, icFailingReadRepo{mockSystemSettingRepo: mock, failKey: model.SettingFeatureItemChecks})
			icSeedPrerequisites(mock)
			icSeed(mock, model.SettingFeatureItemChecks, `true`)

			w := icDo(r, sysAdminCtx(), tc.method, icSemanticSearchPath, tc.body)
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
			}
			for _, key := range []string{model.SettingFeatureSemanticSearch, model.SettingFeatureItemChecks} {
				if got := icStored(mock, key); got != "true" {
					t.Fatalf("%s is stored as %s after a refused change", key, got)
				}
			}
		})
	}
}

// icScriptedRepo answers the nth read of one key (counting from 1) from
// script, which returns nil, nil to let the stored value through.
type icScriptedRepo struct {
	*mockSystemSettingRepo
	key    string
	script func(n int) (*model.SystemSetting, error)
	reads  int
}

func (r *icScriptedRepo) Get(ctx context.Context, key string) (*model.SystemSetting, error) {
	if key == r.key {
		r.reads++
		if s, err := r.script(r.reads); s != nil || err != nil {
			return s, err
		}
	}
	return r.mockSystemSettingRepo.Get(ctx, key)
}

// Another admin turns item checks on after the first read of the switch: the
// cascade reads it again after semantic search was stored off.
func TestItemChecks_SemanticSearchOffTurnsOffItemChecksTurnedOnMeanwhile(t *testing.T) {
	for _, tc := range []struct {
		name   string
		second func() (*model.SystemSetting, error)
	}{
		{"turned on in between", func() (*model.SystemSetting, error) {
			return &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`true`)}, nil
		}},
		{"second read fails", func() (*model.SystemSetting, error) { return nil, errors.New("read failed") }},
	} {
		for _, method := range []string{http.MethodPut, http.MethodDelete} {
			t.Run(tc.name+" "+method, func(t *testing.T) {
				mock := newMockSystemSettingRepo()
				repo := &icScriptedRepo{mockSystemSettingRepo: mock, key: model.SettingFeatureItemChecks, script: func(n int) (*model.SystemSetting, error) {
					switch n {
					case 1:
						return &model.SystemSetting{Key: model.SettingFeatureItemChecks, Value: json.RawMessage(`false`)}, nil
					case 2:
						return tc.second()
					}
					return nil, nil
				}}
				r, _ := itemChecksRouterOver(t, repo)
				icSeed(mock, model.SettingFeatureSemanticSearch, `true`)

				body := ""
				if method == http.MethodPut {
					body = `{"value": false}`
				}
				if w := icDo(r, sysAdminCtx(), method, icSemanticSearchPath, body); w.Code >= 300 {
					t.Fatalf("status = %d: %s", w.Code, w.Body.String())
				}
				if got := icStored(mock, model.SettingFeatureItemChecks); got != "false" {
					t.Fatalf("item checks is stored as %s with semantic search off", got)
				}
			})
		}
	}
}

// A failed re-read of semantic search after item checks was stored on is a 5xx,
// and item checks goes back off.
func TestItemChecks_TurnOnWithUnreadableRecheckIsAServerError(t *testing.T) {
	mock := newMockSystemSettingRepo()
	repo := &icScriptedRepo{mockSystemSettingRepo: mock, key: model.SettingFeatureSemanticSearch, script: func(n int) (*model.SystemSetting, error) {
		if n > 1 {
			return nil, errors.New("read failed")
		}
		return nil, nil
	}}
	r, _ := itemChecksRouterOver(t, repo)
	icSeedPrerequisites(mock)

	w := icDo(r, sysAdminCtx(), http.MethodPut, icSwitchPath, `{"value": true}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500: %s", w.Code, w.Body.String())
	}
	if got := icStored(mock, model.SettingFeatureItemChecks); got != "false" {
		t.Fatalf("item checks is stored as %s", got)
	}
}

func TestItemChecks_TurnOnLosesToSemanticSearchTurnedOffMeanwhile(t *testing.T) {
	mock := newMockSystemSettingRepo()
	reads := 0
	// The first read is the prerequisite check; the second is the check after the write.
	r, _ := itemChecksRouterOver(t, icFlippingRepo{mockSystemSettingRepo: mock, key: model.SettingFeatureSemanticSearch, afterAnswers: 1, reads: &reads})
	icSeedPrerequisites(mock)

	w := icDo(r, sysAdminCtx(), http.MethodPut, icSwitchPath, `{"value": true}`)
	if got := mpErrorKey(t, w, http.StatusBadRequest); got != "item_checks_needs_semantic_search" {
		t.Fatalf("error_key = %q", got)
	}
	if got := icStored(mock, model.SettingFeatureItemChecks); got != "false" {
		t.Fatalf("item checks is stored as %s", got)
	}
}
