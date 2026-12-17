package middleware

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ActivityRecorder is what Logging records request entries through.
// Record must not block: it runs on the request goroutine after the handler.
type ActivityRecorder interface {
	Record(ctx context.Context, e model.ServerLogEntry)
}

// redactedSegment replaces a path value the log must not keep.
const redactedSegment = "…"

// activityHolder carries the request's AuthInfo from Auth, which runs inside
// the handler chain on a derived context, out to Logging, which wraps it.
type activityHolder struct {
	auth atomic.Pointer[model.AuthInfo]
}

type activityHolderKey struct{}

func withActivityHolder(ctx context.Context) (context.Context, *activityHolder) {
	h := &activityHolder{}
	return context.WithValue(ctx, activityHolderKey{}, h), h
}

// NoteAuth tells the request's activity holder who authenticated. Auth calls
// it, and so does any route that authenticates on its own (the git routes),
// once the credential has been accepted. It does nothing when Logging
// recorded no holder (no recorder, or no Logging).
func NoteAuth(ctx context.Context, info *model.AuthInfo) {
	if h, ok := ctx.Value(activityHolderKey{}).(*activityHolder); ok {
		h.auth.Store(info)
	}
}

// safePathParams names the route parameters whose values are identifiers
// (slugs, keys, numbers, IDs) and so may appear in a logged path. A parameter
// not listed here, or a wildcard, is replaced by "…": a value in a route like
// /invites/{code}/accept is a credential. A new route's parameter must be
// added here to appear in the log; "code" stays out.
var safePathParams = map[string]bool{
	"namespace": true, "slug": true, "projectKey": true, "itemNumber": true, "repoId": true,
	"userId": true, "teamId": true, "conversationId": true, "skillId": true, "key": true,
	"attachmentId": true, "queueId": true, "workflowId": true, "transitionId": true, "type": true,
	"proposalId": true, "installationId": true, "provider": true, "milestoneId": true, "version": true,
	"timeEntryId": true, "sessionId": true, "projectId": true, "listId": true, "labelId": true,
	"keyId": true, "inviteId": true, "commentId": true, "approvalId": true, "actionId": true,
	"searchId": true, "overrideId": true, "inboxItemId": true, "categoryId": true, "versionId": true,
	"targetId": true, "revId": true, "relationId": true, "number": true, "name": true,
	"childId": true, "chatId": true, "ask": true, "status": true, "accountId": true, "logId": true,
	"documentId": true, "job": true, "findingId": true,
}

// loggedPath returns the path an entry keeps. With a matched route it is the
// route's pattern with each parameter replaced by its value when the
// parameter's name is in safePathParams, else by "…", and each wildcard by
// "…". It is built from the pattern, never by replacing values in the raw
// path, because a value can occur elsewhere in the path. When the pattern
// and chi's parameters do not line up, every parameter is redacted. With no
// matched route there is no pattern to say which segments are identifiers, and
// a mistyped URL can hold a token, so the path is "/" and the redacted
// segment: nothing of rawPath, not even its length, is kept.
func loggedPath(rctx *chi.Context, rawPath string) string {
	pattern := ""
	if rctx != nil {
		pattern = rctx.RoutePattern()
	}
	if pattern == "" {
		return "/" + redactedSegment
	}
	path, ok := expandPattern(pattern, rctx, false)
	if !ok {
		path, _ = expandPattern(pattern, rctx, true)
	}
	// chi trims a trailing slash from the pattern; the request's is kept.
	if len(rawPath) > 1 && strings.HasSuffix(rawPath, "/") && !strings.HasSuffix(path, "/") {
		path += "/"
	}
	return path
}

// expandPattern fills pattern's {name} and {name:regexp} placeholders from
// chi's parameters, taken in order with the "*" entries (one per mounted
// subrouter) skipped, so a name used twice gets each of its own values. It
// reports false when the parameters do not match the placeholders in count or
// name. With redactAll no parameter is read and every one is redacted.
func expandPattern(pattern string, rctx *chi.Context, redactAll bool) (string, bool) {
	keys, values := rctx.URLParams.Keys, rctx.URLParams.Values
	next := 0 // index into keys
	var b strings.Builder
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '*':
			b.WriteString(redactedSegment)
		case '{':
			end := closingBrace(pattern, i)
			if end < 0 {
				return "", false
			}
			name, _, _ := strings.Cut(pattern[i+1:end], ":")
			i = end
			if redactAll {
				b.WriteString(redactedSegment)
				continue
			}
			for next < len(keys) && keys[next] == "*" {
				next++
			}
			if next >= len(keys) || next >= len(values) || keys[next] != name {
				return "", false
			}
			if safePathParams[name] {
				b.WriteString(values[next])
			} else {
				b.WriteString(redactedSegment)
			}
			next++
		default:
			b.WriteByte(pattern[i])
		}
	}
	if !redactAll {
		for ; next < len(keys); next++ {
			if keys[next] != "*" {
				return "", false // a parameter the pattern has no placeholder for
			}
		}
	}
	return b.String(), true
}

// closingBrace returns the index of the "}" closing the "{" at s[open], or -1.
func closingBrace(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// skipActivity reports whether a request to the route pattern that answered
// status is left out of the log: probes and scrapes at any status, and the
// log's own reads below 500, which would otherwise fill the log with entries
// about reading it. A log read that answers 5xx is kept, since it shows the
// log itself failing; a 4xx is not, so a stale Logs tab that keeps polling
// writes nothing.
func skipActivity(pattern string, status int) bool {
	if len(pattern) > 1 {
		pattern = strings.TrimSuffix(pattern, "/")
	}
	switch pattern {
	case "/healthz", "/readyz", "/metrics":
		return true
	case "/api/v1/admin/logs", "/api/v1/admin/logs/stats", "/api/v1/admin/logs/{logId}",
		"/api/v1/namespaces/{slug}/logs", "/api/v1/namespaces/{slug}/logs/{logId}":
		return status < http.StatusInternalServerError
	}
	return false
}

// requestEntry builds the entry for one finished request from the fields the
// log may keep: the route pattern, the path loggedPath returns, the method,
// the status, the duration, the client address, the User-Agent header, the
// namespace named in the URL and who authenticated. It never reads the query
// string, the body, any other header or the credentials.
func requestEntry(r *http.Request, rctx *chi.Context, auth *model.AuthInfo, status int, d time.Duration, trustedProxies []netip.Prefix) model.ServerLogEntry {
	name := unmatchedPathLabel
	if rctx != nil {
		if pattern := rctx.RoutePattern(); pattern != "" {
			name = pattern
		}
	}
	e := model.ServerLogEntry{
		Kind:       model.ServerLogKindAPI,
		Trigger:    model.ServerLogTriggerRequest,
		Name:       name,
		Method:     r.Method,
		Path:       loggedPath(rctx, r.URL.Path),
		Status:     status,
		DurationMS: d.Milliseconds(),
		RemoteAddr: clientIP(r, trustedProxies),
		UserAgent:  r.UserAgent(),
		Outcome:    model.ServerLogOutcomeOK,
		ActorType:  model.ServerLogActorAnonymous,
	}
	if status >= http.StatusBadRequest {
		e.Outcome = model.ServerLogOutcomeError
	}
	// Both names are in safePathParams; the resolver turns the slug into an
	// ID and clears one it cannot resolve.
	if rctx != nil {
		if e.NamespaceSlug = rctx.URLParam("namespace"); e.NamespaceSlug == "" {
			e.NamespaceSlug = rctx.URLParam("slug")
		}
	}
	if auth == nil {
		return e
	}
	switch auth.KeyType {
	case model.KeyTypeSystem:
		e.ActorType = model.ServerLogActorSystemKey
	case model.KeyTypeUser:
		e.ActorType = model.ServerLogActorAPIKey
	default:
		e.ActorType = model.ServerLogActorUser
	}
	if auth.UserID != uuid.Nil {
		id := auth.UserID
		e.UserID = &id
	}
	e.UserEmail = auth.Email
	e.KeyType = auth.KeyType
	if auth.KeyID != uuid.Nil {
		id := auth.KeyID
		e.KeyID = &id
	}
	e.KeyName = auth.KeyName
	return e
}
