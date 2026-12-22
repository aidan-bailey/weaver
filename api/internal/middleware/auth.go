package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/aidan-bailey/weaver/internal/model"
)

// Authenticator validates authentication tokens.
type Authenticator interface {
	ValidateJWT(tokenString string) (*model.AuthInfo, error)
	ValidateAPIKey(ctx context.Context, key string) (*model.AuthInfo, error)
	ValidateSystemAPIKey(ctx context.Context, key string) (*model.AuthInfo, error)
}

// AgentGate reports whether an agent user's request may go on to its route.
type AgentGate func(r *http.Request) bool

// Auth extracts and validates authentication from the Authorization header.
// Supports JWT tokens, user API keys (wvk_), and system API keys (wvks_).
//
// gate is asked about each request made with an agent user's API key, and only
// about those. A nil gate refuses every one of them.
func Auth(authenticator Authenticator, gate AgentGate) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				writeAuthError(w, http.StatusUnauthorized, "missing authorization header")
				return
			}

			if !strings.HasPrefix(authHeader, "Bearer ") {
				writeAuthError(w, http.StatusUnauthorized, "invalid authorization header format")
				return
			}

			token := strings.TrimPrefix(authHeader, "Bearer ")
			if token == "" {
				writeAuthError(w, http.StatusUnauthorized, "missing token")
				return
			}

			var authInfo *model.AuthInfo
			var err error

			if strings.HasPrefix(token, "wvks_") {
				// System API key
				authInfo, err = authenticator.ValidateSystemAPIKey(r.Context(), token)
				if err != nil {
					writeAuthError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}

				// Check resource-level permission
				resource := resourceFromPath(r.URL.Path)
				if resource == "" {
					writeAuthError(w, http.StatusForbidden, "system key not authorized for this resource")
					return
				}
				if !authInfo.HasResourcePermission(resource, r.Method) {
					writeAuthError(w, http.StatusForbidden, "system key does not have sufficient permissions for this resource")
					return
				}
			} else if strings.HasPrefix(token, "wvk_") {
				authInfo, err = authenticator.ValidateAPIKey(r.Context(), token)
				if err != nil {
					writeAuthError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}
				if authInfo.IsAgent() && (gate == nil || !gate(r)) {
					NoteAuth(r.Context(), authInfo) // the log says which agent was refused
					writeAgentRouteClosed(w)
					return
				}
				if !authInfo.HasPermission(r.Method) {
					writeAuthError(w, http.StatusForbidden, "api key does not have sufficient permissions")
					return
				}
			} else {
				authInfo, err = authenticator.ValidateJWT(token)
				if err != nil {
					writeAuthError(w, http.StatusUnauthorized, "invalid or expired token")
					return
				}
			}

			NoteAuth(r.Context(), authInfo)
			ctx := model.ContextWithAuthInfo(r.Context(), authInfo)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// resourceFromPath maps an API request path to a resource constant for system
// key authorization. Matches are strict on path shape:
//   - /metrics[...]          → ResourceMetrics
//   - /api/v1/{ns}/projects/{key}/items[/...] → ResourceItems
//
// Earlier versions of this function scanned every path segment for the literal
// "items", which would have treated a namespace slug or project key of "items"
// as a work-item route. The explicit index checks below prevent that.
func resourceFromPath(path string) string {
	if strings.HasPrefix(path, "/metrics") {
		return model.ResourceMetrics
	}

	parts := strings.Split(strings.Trim(path, "/"), "/")
	// Expected layout: ["api", "v1", "{ns}", "projects", "{key}", "items", ...]
	if len(parts) >= 6 &&
		parts[0] == "api" && parts[1] == "v1" &&
		parts[3] == "projects" && parts[5] == "items" {
		return model.ResourceItems
	}

	return ""
}

// writeAgentRouteClosed refuses an agent user's request in the shape the handler
// package gives a keyed error, which this package can't import.
func writeAgentRouteClosed(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"error": map[string]interface{}{
			"code":      "FORBIDDEN",
			"error_key": "agent_route_closed",
			"message":   "Agents can't use this part of Weaver.",
		},
	})
}

func writeAuthError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"error": map[string]interface{}{
			"code":    "UNAUTHORIZED",
			"message": message,
		},
	})
}
