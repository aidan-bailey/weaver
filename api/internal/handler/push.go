package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/service"
)

// PushHandler serves the signed-in user's Web Push routes under /api/v1/user/push.
type PushHandler struct {
	push *service.PushService
}

// NewPushHandler returns a PushHandler over push.
func NewPushHandler(push *service.PushService) *PushHandler {
	return &PushHandler{push: push}
}

// pushSubscribeRequest is what a browser's PushSubscription.toJSON() gives.
// Fields beyond these (expirationTime) are ignored.
type pushSubscribeRequest struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

type pushTestRequest struct {
	Endpoint string `json:"endpoint"`
}

// Config handles GET /api/v1/user/push: the public key a browser subscribes with.
func (h *PushHandler) Config(w http.ResponseWriter, r *http.Request) {
	if model.AuthInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	key, err := h.push.PublicKey(r.Context())
	if err != nil {
		handlePushError(w, r, err, "failed to read the push public key")
		return
	}
	writeData(w, http.StatusOK, map[string]string{"public_key": key})
}

// Subscribe handles POST /api/v1/user/push/subscriptions.
func (h *PushHandler) Subscribe(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	var req pushSubscribeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, CodeValidationError, "invalid request body")
		return
	}
	err := h.push.Subscribe(r.Context(), info, service.PushSubscribeInput{
		Endpoint:  req.Endpoint,
		P256dh:    req.Keys.P256dh,
		Auth:      req.Keys.Auth,
		UserAgent: r.Header.Get("User-Agent"),
	})
	if err != nil {
		handlePushError(w, r, err, "failed to store the push subscription")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Unsubscribe handles DELETE /api/v1/user/push/subscriptions?endpoint=….
func (h *PushHandler) Unsubscribe(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	endpoint := r.URL.Query().Get("endpoint")
	if endpoint == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "endpoint is required")
		return
	}
	if err := h.push.Unsubscribe(r.Context(), info, endpoint); err != nil {
		handlePushError(w, r, err, "failed to remove the push subscription")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Test handles POST /api/v1/user/push/test: it sends the caller's device a test notification.
func (h *PushHandler) Test(w http.ResponseWriter, r *http.Request) {
	info := model.AuthInfoFromContext(r.Context())
	if info == nil {
		writeError(w, http.StatusUnauthorized, CodeUnauthorized, "not authenticated")
		return
	}
	var req pushTestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Endpoint == "" {
		writeError(w, http.StatusBadRequest, CodeValidationError, "endpoint is required")
		return
	}
	if err := h.push.SendTest(r.Context(), info, req.Endpoint); err != nil {
		handlePushError(w, r, err, "failed to send the test notification")
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"delivered": true})
}

// handlePushError maps a push service error to a response.
func handlePushError(w http.ResponseWriter, r *http.Request, err error, logMsg string) {
	switch {
	case errors.Is(err, model.ErrValidation):
		writeErrorFromService(w, http.StatusBadRequest, CodeValidationError, err)
	case errors.Is(err, model.ErrNotFound):
		writeErrorFromService(w, http.StatusNotFound, CodeNotFound, err)
	case errors.Is(err, model.ErrTooManyRequests):
		writeErrorFromService(w, http.StatusTooManyRequests, CodeRateLimitExceeded, err)
	case errors.Is(err, model.ErrUnavailable):
		writeErrorFromService(w, http.StatusServiceUnavailable, CodeUnavailable, err)
	default:
		log.Ctx(r.Context()).Error().Err(err).Msg(logMsg)
		writeError(w, http.StatusInternalServerError, CodeInternalError, "internal server error")
	}
}
