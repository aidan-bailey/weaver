package webpush

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	wp "github.com/SherClockHolmes/webpush-go"
)

const (
	// pushTTL is how long, in seconds, a push service holds a notification for
	// a device that is offline: 12 hours.
	pushTTL = 12 * 60 * 60
	// requestTimeout bounds one attempt.
	requestTimeout = 10 * time.Second
	// maxAttempts is one send and two retries.
	maxAttempts = 3
	// defaultRetryPause is how long to wait between attempts.
	defaultRetryPause = 500 * time.Millisecond
)

// Subscription is a device's push subscription as the browser reports it.
type Subscription struct{ Endpoint, P256dh, Auth string }

// Keys is the server's VAPID key pair, base64url as the library gives them.
type Keys struct{ Public, Private string }

// GenerateKeys makes a new VAPID key pair.
func GenerateKeys() (Keys, error) {
	private, public, err := wp.GenerateVAPIDKeys()
	if err != nil {
		return Keys{}, fmt.Errorf("generating VAPID keys: %w", err)
	}
	return Keys{Public: public, Private: private}, nil
}

// Subject is the VAPID "sub": baseURL when it is https, else https:// + its host.
func Subject(baseURL string) string {
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return "https://localhost"
	}
	if u.Scheme == "https" {
		// Built from the parsed URL: url.Parse lower-cases the scheme, but the
		// webpush library's own prefix check is case-sensitive and would turn
		// "HTTPS://host" into "mailto:HTTPS://host", which Apple refuses.
		return "https://" + u.Host + strings.TrimRight(u.Path, "/")
	}
	return "https://" + u.Host
}

// Outcome is how a send ended.
type Outcome int

const (
	Delivered Outcome = iota + 1 // 2xx
	Gone                         // 404 or 410: the subscription no longer exists
	Failed                       // anything else, after any retries
)

// Result is the outcome of one send and the push service's last status.
type Result struct {
	Outcome Outcome
	Status  int // the push service's last status; 0 when no answer came
}

// Config configures a Sender.
type Config struct {
	Hosts      []string          // nil: DefaultHosts
	Subject    string            // the VAPID "sub"; see Subject
	Transport  http.RoundTripper // nil: http.DefaultTransport
	RetryPause time.Duration     // 0: 500ms
}

// Sender encrypts a payload for one subscription and posts it to the push
// service. It is safe for concurrent use.
type Sender struct {
	hosts   []string
	subject string
	client  *http.Client
	pause   time.Duration
}

// NewSender returns a Sender for cfg.
func NewSender(cfg Config) *Sender {
	hosts := cfg.Hosts
	if hosts == nil {
		hosts = DefaultHosts
	}
	pause := cfg.RetryPause
	if pause == 0 {
		pause = defaultRetryPause
	}
	return &Sender{
		hosts:   hosts,
		subject: cfg.Subject,
		pause:   pause,
		client: &http.Client{
			Timeout:   requestTimeout,
			Transport: cfg.Transport,
			// A push service answers a POST with a status, never a redirect: one
			// is a way to steer the server to an address the hosts list refused.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// transportError is a request that got no HTTP answer.
type transportError struct{ err error }

func (e *transportError) Error() string { return e.err.Error() }
func (e *transportError) Unwrap() error { return e.err }

// Send encrypts payload for sub and posts it, retrying a 429, a 5xx and a
// transport error up to twice. It refuses an endpoint outside the allowed hosts
// with ErrEndpointNotAllowed and makes no request.
//
// The error is non-nil only when no HTTP answer was had: the endpoint is not
// allowed, the payload could not be encrypted or the request not built, a
// transport error persisted through the retries, or ctx ended. Then the Result
// is {Failed, 0}. Any HTTP status, 2xx or not, comes back as a nil error with
// the status in the Result. No error carries the endpoint URL, which is a
// capability: only its host appears.
func (s *Sender) Send(ctx context.Context, sub Subscription, keys Keys, payload []byte) (Result, error) {
	host := endpointHost(sub.Endpoint)
	if !EndpointAllowed(sub.Endpoint, s.hosts) {
		return Result{Outcome: Failed}, fmt.Errorf("sending push to %s: %w", host, ErrEndpointNotAllowed)
	}
	opts := &wp.Options{
		HTTPClient:      s.client,
		Subscriber:      s.subject,
		TTL:             pushTTL,
		Urgency:         wp.UrgencyHigh,
		VAPIDPublicKey:  keys.Public,
		VAPIDPrivateKey: keys.Private,
	}
	wsub := &wp.Subscription{Endpoint: sub.Endpoint, Keys: wp.Keys{Auth: sub.Auth, P256dh: sub.P256dh}}

	var status int
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := s.wait(ctx); err != nil {
				return Result{Outcome: Failed}, fmt.Errorf("sending push to %s: %w", host, err)
			}
		}
		status, lastErr = s.post(ctx, wsub, payload, opts)
		var te *transportError
		if lastErr != nil {
			if !errors.As(lastErr, &te) || ctx.Err() != nil {
				// Not a transport failure (the payload or request could not be
				// made), or the context ended: another attempt cannot help.
				return Result{Outcome: Failed}, fmt.Errorf("sending push to %s: %w", host, lastErr)
			}
			continue
		}
		switch {
		case status >= 200 && status < 300:
			return Result{Outcome: Delivered, Status: status}, nil
		case status == http.StatusNotFound || status == http.StatusGone:
			return Result{Outcome: Gone, Status: status}, nil
		case status == http.StatusTooManyRequests || status >= 500:
			continue
		default:
			return Result{Outcome: Failed, Status: status}, nil
		}
	}
	if lastErr != nil {
		return Result{Outcome: Failed}, fmt.Errorf("sending push to %s failed after %d attempts: %w", host, maxAttempts, lastErr)
	}
	return Result{Outcome: Failed, Status: status}, nil
}

// post makes one attempt and returns the HTTP status. A failure with no answer
// from the push service is a *transportError with the URL stripped.
func (s *Sender) post(ctx context.Context, sub *wp.Subscription, payload []byte, opts *wp.Options) (int, error) {
	resp, err := wp.SendNotificationWithContext(ctx, payload, sub, opts)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			// The client's error names the full URL; keep the cause only.
			return 0, &transportError{err: ue.Err}
		}
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // let the connection be reused
	return resp.StatusCode, nil
}

// wait pauses between attempts, or returns the context's error if it ends first.
func (s *Sender) wait(ctx context.Context) error {
	t := time.NewTimer(s.pause)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// endpointHost is the host of an endpoint for an error message, never more.
func endpointHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "an unparseable endpoint"
	}
	return u.Hostname()
}
