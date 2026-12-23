package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

type mockAuthenticator struct {
	jwtInfo    *model.AuthInfo
	apiKeyInfo *model.AuthInfo
	sysKeyInfo *model.AuthInfo
}

func (m *mockAuthenticator) ValidateJWT(_ string) (*model.AuthInfo, error) {
	if m.jwtInfo == nil {
		return nil, model.ErrUnauthorized
	}
	return m.jwtInfo, nil
}

func (m *mockAuthenticator) ValidateAPIKey(_ context.Context, _ string) (*model.AuthInfo, error) {
	if m.apiKeyInfo == nil {
		return nil, model.ErrUnauthorized
	}
	return m.apiKeyInfo, nil
}

func (m *mockAuthenticator) ValidateSystemAPIKey(_ context.Context, _ string) (*model.AuthInfo, error) {
	if m.sysKeyInfo == nil {
		return nil, model.ErrUnauthorized
	}
	return m.sysKeyInfo, nil
}

func TestAuth_APIKeyPermission_ReadOnlyAllowsGET(t *testing.T) {
	auth := &mockAuthenticator{
		apiKeyInfo: &model.AuthInfo{
			Email:       "test@example.com",
			GlobalRole:  "user",
			Permissions: []string{"read"},
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects", nil)
	req.Header.Set("Authorization", "Bearer wvk_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for GET with read permission, got %d", w.Code)
	}
}

func TestAuth_APIKeyPermission_ReadOnlyDeniesPOST(t *testing.T) {
	auth := &mockAuthenticator{
		apiKeyInfo: &model.AuthInfo{
			Email:       "test@example.com",
			GlobalRole:  "user",
			Permissions: []string{"read"},
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects", nil)
	req.Header.Set("Authorization", "Bearer wvk_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for POST with read-only permission, got %d", w.Code)
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	errObj := resp["error"].(map[string]interface{})
	if errObj["message"] != "api key does not have sufficient permissions" {
		t.Fatalf("unexpected error message: %v", errObj["message"])
	}
}

func TestAuth_APIKeyPermission_WriteAllowsPOST(t *testing.T) {
	auth := &mockAuthenticator{
		apiKeyInfo: &model.AuthInfo{
			Email:       "test@example.com",
			GlobalRole:  "user",
			Permissions: []string{"write"},
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects", nil)
	req.Header.Set("Authorization", "Bearer wvk_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for POST with write permission, got %d", w.Code)
	}
}

func TestAuth_APIKeyPermission_EmptyAllowsAll(t *testing.T) {
	auth := &mockAuthenticator{
		apiKeyInfo: &model.AuthInfo{
			Email:       "test@example.com",
			GlobalRole:  "user",
			Permissions: []string{},
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		req := httptest.NewRequest(method, "/api/v1/default/projects", nil)
		req.Header.Set("Authorization", "Bearer wvk_testkey123")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected 200 for %s with empty permissions, got %d", method, w.Code)
		}
	}
}

func TestAuth_JWTNoPermissionCheck(t *testing.T) {
	auth := &mockAuthenticator{
		jwtInfo: &model.AuthInfo{
			Email:      "test@example.com",
			GlobalRole: "user",
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/default/projects", nil)
	req.Header.Set("Authorization", "Bearer jwt-token-here")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for JWT (no permission restrictions), got %d", w.Code)
	}
}

// --- System API key middleware tests ---

func TestAuth_SystemKey_ValidatesAndPassesThrough(t *testing.T) {
	auth := &mockAuthenticator{
		sysKeyInfo: &model.AuthInfo{
			Permissions: []string{"metrics:r"},
			KeyType:     model.KeyTypeSystem,
		},
	}

	var capturedInfo *model.AuthInfo
	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedInfo = model.AuthInfoFromContext(r.Context())
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wvks_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for system key with metrics:r on GET /metrics, got %d", w.Code)
	}
	if capturedInfo == nil {
		t.Fatal("expected auth info in context")
	}
	if capturedInfo.KeyType != model.KeyTypeSystem {
		t.Fatalf("expected KeyType 'system', got %s", capturedInfo.KeyType)
	}
}

func TestAuth_SystemKey_ResourcePermissionCheck_Denied(t *testing.T) {
	auth := &mockAuthenticator{
		sysKeyInfo: &model.AuthInfo{
			Permissions: []string{"metrics:r"},
			KeyType:     model.KeyTypeSystem,
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// POST to metrics with read-only permission should be denied
	req := httptest.NewRequest(http.MethodPost, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wvks_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for system key with metrics:r on POST /metrics, got %d", w.Code)
	}

	var resp map[string]interface{}
	json.Unmarshal(w.Body.Bytes(), &resp)
	errObj := resp["error"].(map[string]interface{})
	if errObj["message"] != "system key does not have sufficient permissions for this resource" {
		t.Fatalf("unexpected error message: %v", errObj["message"])
	}
}

func TestAuth_SystemKey_ResourcePermissionCheck_WriteAllowed(t *testing.T) {
	auth := &mockAuthenticator{
		sysKeyInfo: &model.AuthInfo{
			Permissions: []string{"metrics:rw"},
			KeyType:     model.KeyTypeSystem,
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodPost, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wvks_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for system key with metrics:rw on POST /metrics, got %d", w.Code)
	}
}

func TestAuth_SystemKey_UnmappedResource(t *testing.T) {
	auth := &mockAuthenticator{
		sysKeyInfo: &model.AuthInfo{
			Permissions: []string{"metrics:rw"},
			KeyType:     model.KeyTypeSystem,
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// Path that doesn't map to any known resource
	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects", nil)
	req.Header.Set("Authorization", "Bearer wvks_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for system key on unmapped resource, got %d", w.Code)
	}
}

func TestAuth_SystemKey_ItemsResource(t *testing.T) {
	auth := &mockAuthenticator{
		sysKeyInfo: &model.AuthInfo{
			Permissions: []string{"items:r"},
			KeyType:     model.KeyTypeSystem,
		},
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/default/projects/PROJ/items", nil)
	req.Header.Set("Authorization", "Bearer wvks_testkey123")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for system key with items:r on GET items path, got %d", w.Code)
	}
}

func TestAuth_SystemKey_InvalidKey(t *testing.T) {
	auth := &mockAuthenticator{
		sysKeyInfo: nil, // will return ErrUnauthorized
	}

	handler := Auth(auth, nil)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	req.Header.Set("Authorization", "Bearer wvks_invalid_key")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid system key, got %d", w.Code)
	}
}

// --- Agent users' keys and the gate ---

// serveThroughGate sends a GET with bearer through Auth and reports the answer
// and whether the handler behind it ran.
func serveThroughGate(auth Authenticator, gate AgentGate, bearer string) (*httptest.ResponseRecorder, bool) {
	reached := false
	h := Auth(auth, gate)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/users", nil)
	req.Header.Set("Authorization", "Bearer "+bearer)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w, reached
}

func agentKeyAuthenticator() *mockAuthenticator {
	return &mockAuthenticator{apiKeyInfo: &model.AuthInfo{
		UserID: uuid.New(), GlobalRole: model.RoleUser, Kind: model.UserKindAgent,
		KeyType: model.KeyTypeUser, KeyID: uuid.New(),
	}}
}

func assertAgentRouteClosed(t *testing.T, w *httptest.ResponseRecorder, reached bool) {
	t.Helper()
	if reached {
		t.Error("the handler ran")
	}
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	const want = `{"error":{"code":"FORBIDDEN","error_key":"agent_route_closed","message":"Agents can't use this part of Weaver."}}`
	if got := strings.TrimSpace(w.Body.String()); got != want {
		t.Errorf("body = %s\nwant   %s", got, want)
	}
}

func TestAuth_AgentKey_OpenRoutePasses(t *testing.T) {
	var asked string
	gate := func(r *http.Request) bool {
		asked = r.Method + " " + r.URL.Path
		return true
	}

	w, reached := serveThroughGate(agentKeyAuthenticator(), gate, "wvk_agent")

	if w.Code != http.StatusOK || !reached {
		t.Fatalf("status = %d, handler ran = %v; want 200 and true", w.Code, reached)
	}
	if asked != "GET /api/v1/users" {
		t.Errorf("the gate was asked about %q", asked)
	}
}

func TestAuth_AgentKey_ClosedRouteIs403WithKey(t *testing.T) {
	auth := agentKeyAuthenticator()
	closed := func(*http.Request) bool { return false }
	w, reached := serveThroughGate(auth, closed, "wvk_agent")
	assertAgentRouteClosed(t, w, reached)

	// The server log says who was refused.
	rec := &fakeRecorder{}
	r := newActivityRouter(rec)
	r.With(Auth(auth, closed)).Get("/me", ok200)
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer wvk_agent")
	r.ServeHTTP(httptest.NewRecorder(), req)
	e := rec.only(t)
	if e.Status != http.StatusForbidden || e.ActorType != model.ServerLogActorAPIKey ||
		e.UserID == nil || *e.UserID != auth.apiKeyInfo.UserID || e.KeyID == nil || *e.KeyID != auth.apiKeyInfo.KeyID {
		t.Errorf("logged entry = %+v; want a 403 by the agent's user and key", e)
	}
}

func TestAuth_AgentKey_NilGateRefuses(t *testing.T) {
	w, reached := serveThroughGate(agentKeyAuthenticator(), nil, "wvk_agent")
	assertAgentRouteClosed(t, w, reached)
}

// uncalledGate fails the test when it is asked, and would refuse.
func uncalledGate(t *testing.T) AgentGate {
	return func(*http.Request) bool {
		t.Error("the gate was asked")
		return false
	}
}

func TestAuth_PersonKey_GateNeverAsked(t *testing.T) {
	// A kind left empty is a person's, as it is on a token.
	for _, kind := range []string{model.UserKindPerson, ""} {
		auth := &mockAuthenticator{apiKeyInfo: &model.AuthInfo{KeyType: model.KeyTypeUser, Kind: kind}}
		if w, reached := serveThroughGate(auth, uncalledGate(t), "wvk_person"); w.Code != http.StatusOK || !reached {
			t.Errorf("kind %q: status = %d, handler ran = %v; want 200 and true", kind, w.Code, reached)
		}
	}
}

func TestAuth_JWT_GateNeverAsked(t *testing.T) {
	auth := &mockAuthenticator{jwtInfo: &model.AuthInfo{GlobalRole: model.RoleUser}}
	if w, reached := serveThroughGate(auth, uncalledGate(t), "a.session.token"); w.Code != http.StatusOK || !reached {
		t.Errorf("status = %d, handler ran = %v; want 200 and true", w.Code, reached)
	}
}
