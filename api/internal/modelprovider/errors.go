package modelprovider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// Kind classifies a failed call.
type Kind string

const (
	KindKeyRejected Kind = "key_rejected"  // 401, 403
	KindBilling     Kind = "billing"       // 402
	KindNoSuchModel Kind = "no_such_model" // 404
	KindRateLimited Kind = "rate_limited"  // 429
	KindUnavailable Kind = "unavailable"   // 5xx, a transport error, a request timeout
	KindBadRequest  Kind = "bad_request"   // any other 4xx: an input too large, a schema the API refuses
	KindRefused     Kind = "refused"       // stop_reason refusal
	KindBadOutput   Kind = "bad_output"    // cut off, no text, or not JSON
)

// maxMessageBytes caps the provider's message kept in an Error.
const maxMessageBytes = 300

// Error is a failed call. It holds the status and the provider's message only:
// never the SDK error, the request or the transport error, which can carry the
// URL and the x-api-key header.
type Error struct {
	Kind    Kind
	Status  int    // 0 when no response arrived
	Message string // the provider's error message, cut to 300 bytes
}

func (e *Error) Error() string {
	return fmt.Sprintf("model provider: %s (%d): %s", e.Kind, e.Status, e.Message)
}

// ProviderLevel reports a failure of the key, the account, the model name or the
// provider itself: every call would fail the same way, so the caller stops its
// tick and spends no attempt on the item (spec §7.3). True for KindKeyRejected,
// KindBilling, KindNoSuchModel, KindRateLimited and KindUnavailable.
func (e *Error) ProviderLevel() bool {
	switch e.Kind {
	case KindKeyRejected, KindBilling, KindNoSuchModel, KindRateLimited, KindUnavailable:
		return true
	}
	return false
}

// mapError turns an error from the SDK into the package's error. A context
// error from the caller's own ctx is returned wrapped, not as an *Error, so a
// worker shutting down is not recorded as the provider failing. The caller's
// ctx decides, not errors.Is(err, context.DeadlineExceeded): the SDK's request
// timeout also surfaces as a deadline error and is a provider failure.
func mapError(ctx context.Context, err error, apiKey string) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("calling the model provider: %w", ctxErr)
	}
	var apiErr *anthropic.Error
	if !errors.As(err, &apiErr) {
		return &Error{Kind: KindUnavailable, Message: "the provider could not be reached"}
	}
	return &Error{
		Kind:    kindForStatus(apiErr.StatusCode),
		Status:  apiErr.StatusCode,
		Message: cleanMessage(apiErr.Message, apiKey),
	}
}

func kindForStatus(status int) Kind {
	switch {
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return KindKeyRejected
	case status == http.StatusPaymentRequired:
		return KindBilling
	case status == http.StatusNotFound:
		return KindNoSuchModel
	case status == http.StatusTooManyRequests:
		return KindRateLimited
	case status >= 400 && status < 500:
		return KindBadRequest
	default:
		return KindUnavailable
	}
}

// cleanMessage keeps the provider's message, without the key should the
// provider echo it, cut to maxMessageBytes on a rune boundary.
func cleanMessage(msg, apiKey string) string {
	if apiKey != "" {
		msg = strings.ReplaceAll(msg, apiKey, "[redacted]")
	}
	if len(msg) <= maxMessageBytes {
		return msg
	}
	msg = msg[:maxMessageBytes]
	for !utf8.ValidString(msg) {
		msg = msg[:len(msg)-1]
	}
	return msg
}
