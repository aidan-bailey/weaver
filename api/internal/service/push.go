package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/webpush"
)

const (
	// PushWaitDelay is how long something waits on the Feed before it buzzes a phone.
	PushWaitDelay = 60 * time.Second
	// PushCheckInterval is how often the worker looks for waits that are due.
	PushCheckInterval = 15 * time.Second
	// PushCheckBudget bounds one check, sends included.
	PushCheckBudget = 60 * time.Second

	pushMaxDevices      = 20
	pushMaxEndpointLen  = 2048
	pushMaxUserAgentLen = 255
	pushTestInterval    = 10 * time.Second
	// A P-256 public key in uncompressed form, and a Web Push auth secret.
	pushP256dhBytes = 65
	pushAuthBytes   = 16
)

// PushRepo is what PushService stores devices and the key pair through.
type PushRepo interface {
	UpsertSubscription(ctx context.Context, sub *model.PushSubscription) error
	PruneSubscriptions(ctx context.Context, userID uuid.UUID, keep int) error
	GetSubscription(ctx context.Context, userID uuid.UUID, endpoint string) (*model.PushSubscription, error)
	ListSubscriptions(ctx context.Context, userID uuid.UUID) ([]model.PushSubscription, error)
	DeleteSubscription(ctx context.Context, userID uuid.UUID, endpoint string) error
	DeleteSubscriptionByID(ctx context.Context, id uuid.UUID) error
	MarkSubscriptionSuccess(ctx context.Context, id uuid.UUID, at time.Time) error
	EnsureKeys(ctx context.Context, publicKey, privateKeyEnc string) (string, string, error)
	GetKeys(ctx context.Context) (publicKey, privateKeyEnc string, err error)
}

// PushSender posts one encrypted payload to a device's push service.
type PushSender interface {
	Send(ctx context.Context, sub webpush.Subscription, keys webpush.Keys, payload []byte) (webpush.Result, error)
}

// PushCipher encrypts the server's private key at rest (crypto.Encryptor).
type PushCipher interface {
	Encrypt(plain string) (string, error)
	Decrypt(enc string) (string, error)
}

// PushUserSettings reads a user's settings, here only their language.
type PushUserSettings interface {
	Get(ctx context.Context, userID uuid.UUID, projectID *uuid.UUID, key string) (*model.UserSetting, error)
}

// PushSystemSettings reads a system setting, here only the brand name.
type PushSystemSettings interface {
	Get(ctx context.Context, key string) (*model.SystemSetting, error)
}

// PushDeps are what NewPushService needs.
type PushDeps struct {
	Repo           PushRepo
	Sender         PushSender
	Cipher         PushCipher
	UserSettings   PushUserSettings
	SystemSettings PushSystemSettings
	Hosts          []string                     // nil: webpush.DefaultHosts
	BaseURL        string                       // the public web base, no trailing slash
	Now            func() time.Time             // nil: time.Now
	GenerateKeys   func() (webpush.Keys, error) // nil: webpush.GenerateKeys
}

// PushService owns the instance's Web Push key pair, stores and removes
// devices, and sends notifications. The API and the worker each build one over
// the same database; the key pair is made by whichever needs it first.
type PushService struct {
	d PushDeps

	keysMu sync.Mutex
	keys   *webpush.Keys // loaded once per process

	testMu   sync.Mutex
	lastTest map[uuid.UUID]time.Time
}

// NewPushService returns a PushService over d.
func NewPushService(d PushDeps) *PushService {
	if d.Hosts == nil {
		d.Hosts = webpush.DefaultHosts
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.GenerateKeys == nil {
		d.GenerateKeys = webpush.GenerateKeys
	}
	d.BaseURL = strings.TrimRight(d.BaseURL, "/")
	return &PushService{d: d, lastTest: make(map[uuid.UUID]time.Time)}
}

// PushSubscribeInput is a device's subscription as the browser reports it.
type PushSubscribeInput struct{ Endpoint, P256dh, Auth, UserAgent string }

// loadKeys returns the key pair, reading it from the database on first use and
// making it when the instance has none. Two processes can race to make it: the
// database keeps the first pair stored, and both use what it holds.
func (s *PushService) loadKeys(ctx context.Context) (webpush.Keys, error) {
	s.keysMu.Lock()
	defer s.keysMu.Unlock()
	if s.keys != nil {
		return *s.keys, nil
	}
	public, enc, err := s.d.Repo.GetKeys(ctx)
	if errors.Is(err, model.ErrNotFound) {
		fresh, genErr := s.d.GenerateKeys()
		if genErr != nil {
			return webpush.Keys{}, fmt.Errorf("making the push key pair: %w", genErr)
		}
		encPrivate, encErr := s.d.Cipher.Encrypt(fresh.Private)
		if encErr != nil {
			return webpush.Keys{}, fmt.Errorf("encrypting the push private key: %w", encErr)
		}
		// EnsureKeys returns what the database holds, which is another
		// process's pair when it stored one first.
		public, enc, err = s.d.Repo.EnsureKeys(ctx, fresh.Public, encPrivate)
	}
	if err != nil {
		return webpush.Keys{}, fmt.Errorf("loading the push key pair: %w", err)
	}
	private, err := s.d.Cipher.Decrypt(enc)
	if err != nil {
		return webpush.Keys{}, fmt.Errorf("decrypting the push private key: %w", err)
	}
	s.keys = &webpush.Keys{Public: public, Private: private}
	return *s.keys, nil
}

// PublicKey is the VAPID public key a browser subscribes with (applicationServerKey).
func (s *PushService) PublicKey(ctx context.Context) (string, error) {
	k, err := s.loadKeys(ctx)
	if err != nil {
		return "", err
	}
	return k.Public, nil
}

func invalidSubscription(msg string) error {
	return model.NewKeyedError(model.ErrValidation, "push_subscription_invalid", msg, nil)
}

// decodeBase64URL decodes base64url, padded or not.
func decodeBase64URL(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// Subscribe stores the caller's device and keeps their 20 most recent. The
// same endpoint again updates it, whoever stored it before.
func (s *PushService) Subscribe(ctx context.Context, info *model.AuthInfo, in PushSubscribeInput) error {
	if !webpush.EndpointAllowed(in.Endpoint, s.d.Hosts) {
		return model.NewKeyedError(model.ErrValidation, "push_endpoint_not_allowed",
			"the push endpoint is not a known push service", nil)
	}
	if utf8.RuneCountInString(in.Endpoint) > pushMaxEndpointLen {
		return invalidSubscription("the push endpoint is too long")
	}
	p256dh, err := decodeBase64URL(in.P256dh)
	if err != nil || len(p256dh) != pushP256dhBytes || p256dh[0] != 0x04 {
		return invalidSubscription("the p256dh key is not an uncompressed P-256 public key")
	}
	auth, err := decodeBase64URL(in.Auth)
	if err != nil || len(auth) != pushAuthBytes {
		return invalidSubscription("the auth secret is not 16 bytes of base64url")
	}
	userAgent := in.UserAgent
	if utf8.RuneCountInString(userAgent) > pushMaxUserAgentLen {
		userAgent = string([]rune(userAgent)[:pushMaxUserAgentLen])
	}
	sub := &model.PushSubscription{
		UserID: info.UserID, Endpoint: in.Endpoint, P256dh: in.P256dh, Auth: in.Auth, UserAgent: userAgent,
	}
	if err := s.d.Repo.UpsertSubscription(ctx, sub); err != nil {
		return fmt.Errorf("storing push subscription: %w", err)
	}
	if err := s.d.Repo.PruneSubscriptions(ctx, info.UserID, pushMaxDevices); err != nil {
		return fmt.Errorf("pruning push subscriptions: %w", err)
	}
	return nil
}

// Unsubscribe removes the caller's device with this endpoint; there being none is not an error.
func (s *PushService) Unsubscribe(ctx context.Context, info *model.AuthInfo, endpoint string) error {
	if err := s.d.Repo.DeleteSubscription(ctx, info.UserID, endpoint); err != nil {
		return fmt.Errorf("removing push subscription: %w", err)
	}
	return nil
}

// allowTest reports whether the user may send a test now, and if so counts it.
func (s *PushService) allowTest(userID uuid.UUID) bool {
	now := s.d.Now()
	s.testMu.Lock()
	defer s.testMu.Unlock()
	for id, at := range s.lastTest {
		if now.Sub(at) >= pushTestInterval {
			delete(s.lastTest, id)
		}
	}
	if _, held := s.lastTest[userID]; held {
		return false
	}
	s.lastTest[userID] = now
	return true
}

// SendTest sends the test notification to the caller's device with this endpoint.
func (s *PushService) SendTest(ctx context.Context, info *model.AuthInfo, endpoint string) error {
	if !s.allowTest(info.UserID) {
		return model.NewKeyedError(model.ErrTooManyRequests, "push_test_too_soon",
			"a test notification was sent a moment ago; wait a few seconds", nil)
	}
	sub, err := s.d.Repo.GetSubscription(ctx, info.UserID, endpoint)
	if errors.Is(err, model.ErrNotFound) {
		return model.NewKeyedError(model.ErrNotFound, "push_subscription_not_found",
			"this device is not subscribed", nil)
	}
	if err != nil {
		return fmt.Errorf("getting push subscription: %w", err)
	}
	keys, err := s.loadKeys(ctx)
	if err != nil {
		return err
	}
	n := testNotification(pushLanguage(ctx, s.d.UserSettings, info.UserID), s.brandName(ctx), s.d.BaseURL)
	payload, err := webpush.Payload(n)
	if err != nil {
		return fmt.Errorf("building the test notification: %w", err)
	}
	res := s.deliver(ctx, *sub, keys, payload)
	switch res.Outcome {
	case webpush.Delivered:
		return nil
	case webpush.Gone:
		return model.NewKeyedError(model.ErrNotFound, "push_subscription_gone",
			"the push service no longer knows this device; subscribe again", nil)
	default:
		if res.Status == 0 {
			// No HTTP answer at all: a timeout or no outbound HTTPS, which a new
			// install is most likely to get wrong.
			return model.NewKeyedError(model.ErrUnavailable, "push_send_unreachable",
				"the push service could not be reached", nil)
		}
		return model.NewKeyedError(model.ErrUnavailable, "push_send_failed",
			fmt.Sprintf("the push service did not accept the notification (status %d)", res.Status),
			map[string]string{"status": strconv.Itoa(res.Status)})
	}
}

// Notify sends n to each of the user's devices, one after another, and returns
// how many accepted it. It deletes a device the push service calls gone and
// logs every other failure itself, so a caller has nothing to handle.
func (s *PushService) Notify(ctx context.Context, userID uuid.UUID, n webpush.Notification) int {
	subs, err := s.d.Repo.ListSubscriptions(ctx, userID)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("listing push subscriptions")
		return 0
	}
	if len(subs) == 0 {
		return 0
	}
	keys, err := s.loadKeys(ctx)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("loading the push key pair")
		return 0
	}
	payload, err := webpush.Payload(n)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("building a push payload")
		return 0
	}
	accepted := 0
	for _, sub := range subs {
		if ctx.Err() != nil {
			// A caller with a time budget gets back what was accepted, not a
			// wait on every remaining device.
			break
		}
		if s.deliver(ctx, sub, keys, payload).Outcome == webpush.Delivered {
			accepted++
		}
	}
	return accepted
}

// deliver posts payload to one device and records what came of it: a delivery
// is stamped on the row, a device the push service calls gone is deleted, and
// anything else is logged. A send that got no answer comes back as {Failed, 0}.
// Logs carry the endpoint's host only: the rest of the URL is a capability.
func (s *PushService) deliver(ctx context.Context, sub model.PushSubscription, keys webpush.Keys, payload []byte) webpush.Result {
	host := endpointHost(sub.Endpoint)
	res, err := s.d.Sender.Send(ctx, webpush.Subscription{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, keys, payload)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("push_host", host).Msg("push send got no answer")
		return webpush.Result{Outcome: webpush.Failed}
	}
	switch res.Outcome {
	case webpush.Delivered:
		if err := s.d.Repo.MarkSubscriptionSuccess(ctx, sub.ID, s.d.Now().UTC()); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("push_host", host).Msg("recording a push delivery")
		}
	case webpush.Gone:
		if err := s.d.Repo.DeleteSubscriptionByID(ctx, sub.ID); err != nil {
			log.Ctx(ctx).Warn().Err(err).Str("push_host", host).Msg("deleting a gone push subscription")
		}
	default:
		log.Ctx(ctx).Warn().Str("push_host", host).Int("status", res.Status).Msg("the push service refused a notification")
	}
	return res
}

// endpointHost is an endpoint's host, "" when it does not parse.
func endpointHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// pushLanguage is the user's language setting, "en" when unset or unreadable.
func pushLanguage(ctx context.Context, settings PushUserSettings, userID uuid.UUID) string {
	setting, err := settings.Get(ctx, userID, nil, "language")
	if err != nil {
		return "en"
	}
	var lang string
	if err := json.Unmarshal(setting.Value, &lang); err != nil || lang == "" {
		return "en"
	}
	return lang
}

// brandName is the brand_name system setting, "Weaver" when unset.
func (s *PushService) brandName(ctx context.Context) string {
	setting, err := s.d.SystemSettings.Get(ctx, "brand_name")
	if err != nil {
		return model.DefaultBrandName
	}
	var name string
	if err := json.Unmarshal(setting.Value, &name); err != nil || name == "" {
		return model.DefaultBrandName
	}
	return name
}
