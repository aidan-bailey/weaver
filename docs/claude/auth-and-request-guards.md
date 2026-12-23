# Sign-in and request guards: the detail behind `api/CLAUDE.md`'s rules

**Symptom:** a sign-in method works when an admin has turned it off, a customer edits or deletes staff content through the portal, one client poses as many to the rate limiter, a route takes an unbounded body, or an OAuth login lands in someone else's account. Nothing errors.

**Cause:** each guard sits at a seam that nothing compiles across: a provider's profile fields, a toggle read in one place and enforced in another, a header the client chooses, a service check that waives itself for admins.

**Rule:** the rules in `api/CLAUDE.md` that link here (the OAuth `EmailVerified` rule, the admin auth toggles, the client key, the body cap, the portal's elevated calls) hold the instruction, the reason and the gate. This guide holds the rest.

## OAuth: `EmailVerified`

`findOrCreateOAuthUser` (`api/internal/service/auth.go`) links a verified email to the user who holds it and signs in as them, and creates a new user under it. A user from a provider that can't prove the address (`EmailVerified` false) gets the placeholder `<provider>_<id>@oauth.weaver.local`.

The IdP's own proof for each provider: Google's `verified_email`, Discord's `verified`, and the verified emails GitHub lists. Microsoft Graph's `mail` is a free-text profile field, so it never counts; `TestMicrosoftToOAuthUserInfo_EmailNeverVerified`, `TestOAuthCallback_MicrosoftMailMatchDoesNotSignInAsExistingUser` and `TestOAuthCallback_MicrosoftNewUserDoesNotSquatEmail` pin that for Microsoft only. A new provider needs the same three cases.

## Admin auth toggles

Each toggle has one helper in `AuthService` (`api/internal/service/auth.go`):

| Setting | Helper |
|---|---|
| `auth_email_login_enabled` | `passwordLoginEnabled` |
| `auth_email_registration_enabled` | `emailRegistrationEnabled` |
| `auth_oauth_registration_enabled` | `oauthRegistrationEnabled` |
| `auth_<provider>_enabled` | `oauthProviderEnabled` |

`EnabledProviders` and the login page only hide a disabled method's button; the endpoint stays callable. Password reset and email verification also sign the user in, so each needs its check. `api/internal/handler/auth_toggles_test.go` covers today's paths; a new path that issues a JWT or creates a user needs its own case there.

## The client key

nginx passes through whatever `X-Forwarded-For` the client sent, and a manual install exposes the API port directly, so either `X-Forwarded-For` or `X-Real-IP` read from an untrusted peer lets one client pose as unlimited clients. `clientIP` (`api/internal/middleware/ratelimit.go`) never reads `X-Forwarded-For`, and reads `X-Real-IP`, which nginx overwrites with the peer's address, only when the TCP peer is in `cfg.TrustedProxies`; anything else falls back to the peer's address. `TestRateLimit_IgnoresSpoofedXForwardedFor` and `TestRateLimit_IgnoresXRealIPFromUntrustedPeer` cover the auth limiter; a lockout or an audit IP keyed another way has no test.

## The body cap

Handlers decode JSON without checking the Content-Type header, so an exemption from `middleware.BodyLimit` keyed on a Content-Type, a path or a method lets any route take an unbounded body. A handler's own `http.MaxBytesReader` can only lower the global cap, never raise it, so a route that needs more gets `r.With(middleware.MaxBodySize(n))` in `api/cmd/server/router.go`. `TestBodyLimit_EnforcesLimitOnMultipart` and `TestLogin_MultipartContentTypeDoesNotLiftBodyLimit` cover multipart; a new upload route has no test of its own, and concurrent unauthenticated requests to it can exhaust the API's memory.

## The portal's elevated calls

`portalElevatedInfo` (`api/internal/handler/portal.go`) carries `GlobalRole: admin`, which passes every `requireRole`, so a service's author-or-admin check lets the customer act on staff's resources. `verifyTicketOwnership` covers only the ticket. The per-resource rules the service waives for admins (who uploaded an attachment, who wrote a comment) are the handler's to check before the call. `TestPortalHandler_DeleteAttachment_StaffUploadForbidden` and `TestPortalHandler_UpdateAttachmentComment_StaffUploadForbidden` cover attachments; a new elevated call needs the same kind of test.
