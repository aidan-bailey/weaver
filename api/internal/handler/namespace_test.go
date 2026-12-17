package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// "none" is the server log's marker for entries without a namespace (the
// system log's namespace filter), so no namespace may take it as its slug.
func TestNamespaceHandler_Create_NoneSlugReserved(t *testing.T) {
	settings := newMockSystemSettingRepo()
	settings.settings[model.SettingNamespacesEnabled] = &model.SystemSetting{
		Key: model.SettingNamespacesEnabled, Value: []byte(`true`),
	}
	// The slug checks run before any namespace, member or user lookup, so
	// those repositories are left nil.
	svc := service.NewNamespaceService(nil, nil, nil, nil, nil, settings, nil, nil)
	r := chi.NewRouter()
	r.Post("/api/v1/namespaces", NewNamespaceHandler(svc, "").Create)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/namespaces",
		bytes.NewBufferString(`{"slug":"none","display_name":"None"}`))
	req = req.WithContext(model.ContextWithAuthInfo(req.Context(),
		&model.AuthInfo{UserID: uuid.New(), GlobalRole: model.RoleAdmin}))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var body struct {
		Error struct {
			Code     string `json:"code"`
			ErrorKey string `json:"error_key"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q is not JSON: %v", w.Body.String(), err)
	}
	if w.Code != http.StatusBadRequest || body.Error.Code != CodeValidationError || body.Error.ErrorKey != "namespace_slug_reserved" {
		t.Errorf("POST slug none: %d %s, want 400 %s namespace_slug_reserved", w.Code, w.Body.String(), CodeValidationError)
	}
}
