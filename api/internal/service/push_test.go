package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/webpush"
)

// pshRepo is an in-memory PushRepo. Its lists come back in the real queries'
// ORDER BY: created_at, id for ListSubscriptions, and the most recently stored
// rows for PruneSubscriptions to keep.
type pshRepo struct {
	subs    []*pshRow
	seq     int
	hasKeys bool
	pub     string
	enc     string

	// ensureOverride, when set, is the pair another process stored first: it is
	// what EnsureKeys keeps and returns, whatever it is offered.
	ensureOverride *[2]string

	getKeysCalls    int
	ensureKeysCalls int
	pruneCalls      []pshPrune
	listErr         error
	getKeysErr      error
}

type pshRow struct {
	sub     model.PushSubscription
	updated int
}

type pshPrune struct {
	user uuid.UUID
	keep int
}

func (r *pshRepo) find(endpoint string) *pshRow {
	for _, row := range r.subs {
		if row.sub.Endpoint == endpoint {
			return row
		}
	}
	return nil
}

func (r *pshRepo) UpsertSubscription(_ context.Context, sub *model.PushSubscription) error {
	r.seq++
	if row := r.find(sub.Endpoint); row != nil {
		row.sub.UserID, row.sub.P256dh, row.sub.Auth, row.sub.UserAgent = sub.UserID, sub.P256dh, sub.Auth, sub.UserAgent
		row.updated = r.seq
		sub.ID, sub.CreatedAt = row.sub.ID, row.sub.CreatedAt
		return nil
	}
	sub.ID = uuid.New()
	sub.CreatedAt = time.Date(2026, 12, 1, 0, 0, r.seq, 0, time.UTC)
	r.subs = append(r.subs, &pshRow{sub: *sub, updated: r.seq})
	return nil
}

func (r *pshRepo) PruneSubscriptions(_ context.Context, userID uuid.UUID, keep int) error {
	r.pruneCalls = append(r.pruneCalls, pshPrune{userID, keep})
	var mine []*pshRow
	for _, row := range r.subs {
		if row.sub.UserID == userID {
			mine = append(mine, row)
		}
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].updated > mine[j].updated })
	if len(mine) <= keep {
		return nil
	}
	drop := map[*pshRow]bool{}
	for _, row := range mine[keep:] {
		drop[row] = true
	}
	r.subs = r.filter(func(row *pshRow) bool { return !drop[row] })
	return nil
}

func (r *pshRepo) filter(keep func(*pshRow) bool) []*pshRow {
	var out []*pshRow
	for _, row := range r.subs {
		if keep(row) {
			out = append(out, row)
		}
	}
	return out
}

func (r *pshRepo) GetSubscription(_ context.Context, userID uuid.UUID, endpoint string) (*model.PushSubscription, error) {
	if row := r.find(endpoint); row != nil && row.sub.UserID == userID {
		cp := row.sub
		return &cp, nil
	}
	return nil, model.ErrNotFound
}

func (r *pshRepo) ListSubscriptions(_ context.Context, userID uuid.UUID) ([]model.PushSubscription, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	var out []model.PushSubscription
	for _, row := range r.subs {
		if row.sub.UserID == userID {
			out = append(out, row.sub)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return out, nil
}

func (r *pshRepo) DeleteSubscription(_ context.Context, userID uuid.UUID, endpoint string) error {
	r.subs = r.filter(func(row *pshRow) bool { return !(row.sub.UserID == userID && row.sub.Endpoint == endpoint) })
	return nil
}

func (r *pshRepo) DeleteSubscriptionByID(_ context.Context, id uuid.UUID) error {
	r.subs = r.filter(func(row *pshRow) bool { return row.sub.ID != id })
	return nil
}

func (r *pshRepo) MarkSubscriptionSuccess(_ context.Context, id uuid.UUID, at time.Time) error {
	for _, row := range r.subs {
		if row.sub.ID == id {
			t := at
			row.sub.LastSuccessAt = &t
		}
	}
	return nil
}

func (r *pshRepo) EnsureKeys(_ context.Context, publicKey, privateKeyEnc string) (string, string, error) {
	r.ensureKeysCalls++
	if !r.hasKeys {
		r.hasKeys = true
		r.pub, r.enc = publicKey, privateKeyEnc
		if r.ensureOverride != nil {
			r.pub, r.enc = r.ensureOverride[0], r.ensureOverride[1]
		}
	}
	return r.pub, r.enc, nil
}

func (r *pshRepo) GetKeys(_ context.Context) (string, string, error) {
	r.getKeysCalls++
	if r.getKeysErr != nil {
		return "", "", r.getKeysErr
	}
	if !r.hasKeys {
		return "", "", model.ErrNotFound
	}
	return r.pub, r.enc, nil
}

// row returns the stored device with this endpoint, nil when there is none.
func (r *pshRepo) row(endpoint string) *model.PushSubscription {
	if row := r.find(endpoint); row != nil {
		cp := row.sub
		return &cp
	}
	return nil
}

type pshCall struct {
	sub     webpush.Subscription
	keys    webpush.Keys
	payload []byte
}

type pshOutcome struct {
	res webpush.Result
	err error
}

// pshSender answers from a queue of results, Delivered/201 once it is empty,
// and records every call.
type pshSender struct {
	queue []pshOutcome
	calls []pshCall
}

func (s *pshSender) Send(_ context.Context, sub webpush.Subscription, keys webpush.Keys, payload []byte) (webpush.Result, error) {
	s.calls = append(s.calls, pshCall{sub, keys, payload})
	if len(s.queue) == 0 {
		return webpush.Result{Outcome: webpush.Delivered, Status: 201}, nil
	}
	next := s.queue[0]
	s.queue = s.queue[1:]
	return next.res, next.err
}

func (s *pshSender) answer(o webpush.Outcome, status int) {
	s.queue = append(s.queue, pshOutcome{res: webpush.Result{Outcome: o, Status: status}})
}

// pshCipher marks what it encrypted, so a test can tell a plain key from a stored one.
type pshCipher struct{}

func (pshCipher) Encrypt(plain string) (string, error) { return "enc:" + plain, nil }
func (pshCipher) Decrypt(enc string) (string, error) {
	plain, ok := strings.CutPrefix(enc, "enc:")
	if !ok {
		return "", errors.New("not encrypted by pshCipher")
	}
	return plain, nil
}

// pshSettings is both settings stores: a user's language and the system settings.
type pshSettings struct {
	lang   map[uuid.UUID]json.RawMessage
	system map[string]json.RawMessage
}

func (s *pshSettings) Get(_ context.Context, userID uuid.UUID, _ *uuid.UUID, key string) (*model.UserSetting, error) {
	if v, ok := s.lang[userID]; ok && key == "language" {
		return &model.UserSetting{UserID: userID, Key: key, Value: v}, nil
	}
	return nil, model.ErrNotFound
}

type pshSystemSettings struct{ s *pshSettings }

func (p pshSystemSettings) Get(_ context.Context, key string) (*model.SystemSetting, error) {
	if v, ok := p.s.system[key]; ok {
		return &model.SystemSetting{Key: key, Value: v}, nil
	}
	return nil, model.ErrNotFound
}

type pshFixture struct {
	svc      *PushService
	repo     *pshRepo
	sender   *pshSender
	settings *pshSettings
	now      time.Time
	gens     int
}

const pshBase = "https://w.example"

func newPshFixture(t *testing.T) *pshFixture {
	t.Helper()
	f := &pshFixture{
		repo:     &pshRepo{},
		sender:   &pshSender{},
		settings: &pshSettings{lang: map[uuid.UUID]json.RawMessage{}, system: map[string]json.RawMessage{}},
		now:      time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC),
	}
	f.svc = f.newService()
	return f
}

// newService is another PushService over the same repo, as a second process would be.
func (f *pshFixture) newService() *PushService {
	return NewPushService(PushDeps{
		Repo: f.repo, Sender: f.sender, Cipher: pshCipher{},
		UserSettings: f.settings, SystemSettings: pshSystemSettings{f.settings},
		BaseURL: pshBase,
		Now:     func() time.Time { return f.now },
		GenerateKeys: func() (webpush.Keys, error) {
			f.gens++
			return webpush.Keys{Public: fmt.Sprintf("PUB%d", f.gens), Private: fmt.Sprintf("PRIV%d", f.gens)}, nil
		},
	})
}

func (f *pshFixture) setLanguage(user uuid.UUID, lang string) {
	f.settings.lang[user] = json.RawMessage(fmt.Sprintf("%q", lang))
}

func pshInfo() *model.AuthInfo { return &model.AuthInfo{UserID: uuid.New()} }

func pshEndpoint(n int) string { return fmt.Sprintf("https://web.push.apple.com/device-%d", n) }

// pshInput is a valid subscription for the endpoint.
func pshInput(endpoint string) PushSubscribeInput {
	p256dh := make([]byte, 65)
	p256dh[0] = 0x04
	return PushSubscribeInput{
		Endpoint:  endpoint,
		P256dh:    base64.RawURLEncoding.EncodeToString(p256dh),
		Auth:      base64.RawURLEncoding.EncodeToString(make([]byte, 16)),
		UserAgent: "Mozilla/5.0 (iPhone)",
	}
}

func (f *pshFixture) subscribe(t *testing.T, info *model.AuthInfo, endpoint string) {
	t.Helper()
	if err := f.svc.Subscribe(context.Background(), info, pshInput(endpoint)); err != nil {
		t.Fatalf("Subscribe(%s): %v", endpoint, err)
	}
}

func wantPushKeyed(t *testing.T, err error, key string, sentinel error) map[string]string {
	t.Helper()
	if err == nil {
		t.Fatalf("want error %q, got nil", key)
	}
	got, params := model.ErrorKey(err)
	if got != key {
		t.Fatalf("error key = %q, want %q (err: %v)", got, key, err)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("error %v is not %v", err, sentinel)
	}
	return params
}

func TestPush_PublicKey_GeneratesOnceAndReuses(t *testing.T) {
	f := newPshFixture(t)
	ctx := context.Background()
	first, err := f.svc.PublicKey(ctx)
	if err != nil {
		t.Fatalf("PublicKey: %v", err)
	}
	second, err := f.svc.PublicKey(ctx)
	if err != nil || second != first {
		t.Fatalf("second PublicKey = %q, %v; want %q", second, err, first)
	}
	if f.gens != 1 {
		t.Errorf("GenerateKeys ran %d times, want 1", f.gens)
	}
	if f.repo.pub != "PUB1" || f.repo.enc != "enc:PRIV1" {
		t.Errorf("repo holds %q / %q, want PUB1 / enc:PRIV1", f.repo.pub, f.repo.enc)
	}
	if f.repo.getKeysCalls != 1 {
		t.Errorf("the pair was read %d times, want once per process", f.repo.getKeysCalls)
	}

	other := f.newService()
	got, err := other.PublicKey(ctx)
	if err != nil || got != first {
		t.Fatalf("a second service's PublicKey = %q, %v; want %q", got, err, first)
	}
	if f.gens != 1 {
		t.Errorf("a second service generated a pair: GenerateKeys ran %d times", f.gens)
	}
}

func TestPush_PublicKey_LosingTheRaceUsesTheStoredPair(t *testing.T) {
	f := newPshFixture(t)
	f.repo.ensureOverride = &[2]string{"OTHERPUB", "enc:OTHERPRIV"}
	got, err := f.svc.PublicKey(context.Background())
	if err != nil || got != "OTHERPUB" {
		t.Fatalf("PublicKey = %q, %v; want the stored OTHERPUB", got, err)
	}

	// A send signs with the stored pair's private key, not the one generated here.
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	if err := f.svc.SendTest(context.Background(), info, pshEndpoint(1)); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	if k := f.sender.calls[0].keys; k.Public != "OTHERPUB" || k.Private != "OTHERPRIV" {
		t.Errorf("the send used keys %+v, want the stored pair", k)
	}
}

func TestPush_PublicKey_Errors(t *testing.T) {
	f := newPshFixture(t)
	f.repo.getKeysErr = errors.New("db down")
	if _, err := f.svc.PublicKey(context.Background()); err == nil {
		t.Error("PublicKey with the database down returned no error")
	}
	if f.gens != 0 {
		t.Error("a database error must not make a new pair")
	}

	g := newPshFixture(t)
	g.repo.hasKeys, g.repo.pub, g.repo.enc = true, "P", "not-encrypted"
	if _, err := g.svc.PublicKey(context.Background()); err == nil {
		t.Error("PublicKey with an undecryptable private key returned no error")
	}
}

func TestPush_Subscribe_RefusesUnlistedHost(t *testing.T) {
	f := newPshFixture(t)
	for _, endpoint := range []string{
		"https://evil.example/x",
		"http://web.push.apple.com/x",
		"https://169.254.169.254/latest",
		"",
	} {
		err := f.svc.Subscribe(context.Background(), pshInfo(), pshInput(endpoint))
		wantPushKeyed(t, err, "push_endpoint_not_allowed", model.ErrValidation)
	}
	if len(f.repo.subs) != 0 {
		t.Errorf("%d devices stored, want none", len(f.repo.subs))
	}
}

func TestPush_Subscribe_RefusesBadKeys(t *testing.T) {
	enc := base64.RawURLEncoding.EncodeToString
	point := func(n int, first byte) string {
		b := make([]byte, n)
		b[0] = first
		return enc(b)
	}
	goodP, goodA := point(65, 0x04), enc(make([]byte, 16))
	tests := []struct {
		name  string
		input PushSubscribeInput
	}{
		{"p256dh not base64", PushSubscribeInput{Endpoint: pshEndpoint(1), P256dh: "***not base64***", Auth: goodA}},
		{"p256dh 64 bytes", PushSubscribeInput{Endpoint: pshEndpoint(1), P256dh: point(64, 0x04), Auth: goodA}},
		{"p256dh 65 bytes not starting 0x04", PushSubscribeInput{Endpoint: pshEndpoint(1), P256dh: point(65, 0x02), Auth: goodA}},
		{"p256dh empty", PushSubscribeInput{Endpoint: pshEndpoint(1), Auth: goodA}},
		{"auth 15 bytes", PushSubscribeInput{Endpoint: pshEndpoint(1), P256dh: goodP, Auth: enc(make([]byte, 15))}},
		{"auth not base64", PushSubscribeInput{Endpoint: pshEndpoint(1), P256dh: goodP, Auth: "!!"}},
		{"endpoint 2049 characters", PushSubscribeInput{
			Endpoint: "https://web.push.apple.com/" + strings.Repeat("a", 2049-len("https://web.push.apple.com/")),
			P256dh:   goodP, Auth: goodA,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newPshFixture(t)
			err := f.svc.Subscribe(context.Background(), pshInfo(), tt.input)
			wantPushKeyed(t, err, "push_subscription_invalid", model.ErrValidation)
			if len(f.repo.subs) != 0 {
				t.Errorf("%d devices stored, want none", len(f.repo.subs))
			}
		})
	}
}

func TestPush_Subscribe_AcceptsPaddedAndLongestEndpoint(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	in := pshInput("https://web.push.apple.com/" + strings.Repeat("a", 2048-len("https://web.push.apple.com/")))
	in.P256dh = base64.URLEncoding.EncodeToString(append([]byte{0x04}, make([]byte, 64)...)) // padded
	if err := f.svc.Subscribe(context.Background(), info, in); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if len(f.repo.subs) != 1 {
		t.Errorf("%d devices stored, want 1", len(f.repo.subs))
	}
}

func TestPush_Subscribe_StoresAndKeepsTwenty(t *testing.T) {
	f := newPshFixture(t)
	me, other := pshInfo(), pshInfo()
	f.subscribe(t, other, pshEndpoint(1000))
	for i := 1; i <= 21; i++ {
		in := pshInput(pshEndpoint(i))
		if i == 1 {
			in.UserAgent = strings.Repeat("ü", 300)
		}
		if err := f.svc.Subscribe(context.Background(), me, in); err != nil {
			t.Fatalf("Subscribe %d: %v", i, err)
		}
	}
	mine, _ := f.repo.ListSubscriptions(context.Background(), me.UserID)
	if len(mine) != 20 {
		t.Fatalf("%d devices kept, want 20", len(mine))
	}
	if f.repo.row(pshEndpoint(1)) != nil || f.repo.row(pshEndpoint(21)) == nil {
		t.Error("the oldest device should be the one dropped")
	}
	if f.repo.row(pshEndpoint(1000)) == nil {
		t.Error("another user's device was pruned")
	}
	last := f.repo.pruneCalls[len(f.repo.pruneCalls)-1]
	if last.user != me.UserID || last.keep != 20 {
		t.Errorf("Prune called with %+v, want the caller and 20", last)
	}

	// The long user agent is cut to 255 characters (checked on a fresh device,
	// as the first one was pruned).
	g := newPshFixture(t)
	in := pshInput(pshEndpoint(1))
	in.UserAgent = strings.Repeat("ü", 300)
	if err := g.svc.Subscribe(context.Background(), me, in); err != nil {
		t.Fatal(err)
	}
	stored := g.repo.row(pshEndpoint(1))
	if stored == nil || stored.UserID != me.UserID || len([]rune(stored.UserAgent)) != 255 {
		t.Errorf("stored device = %+v, want the caller's with a 255-character user agent", stored)
	}
	if stored.P256dh == "" || stored.Auth == "" {
		t.Error("the device keys were not stored")
	}
}

func TestPush_Unsubscribe_RemovesOnlyTheCallers(t *testing.T) {
	f := newPshFixture(t)
	a, b := pshInfo(), pshInfo()
	f.subscribe(t, a, pshEndpoint(1))
	f.subscribe(t, a, pshEndpoint(2))

	if err := f.svc.Unsubscribe(context.Background(), b, pshEndpoint(1)); err != nil {
		t.Fatalf("Unsubscribe by another user: %v", err)
	}
	if f.repo.row(pshEndpoint(1)) == nil {
		t.Fatal("another user removed the device")
	}
	if err := f.svc.Unsubscribe(context.Background(), a, pshEndpoint(1)); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	if f.repo.row(pshEndpoint(1)) != nil || f.repo.row(pshEndpoint(2)) == nil {
		t.Error("only the named device should be removed")
	}
	if err := f.svc.Unsubscribe(context.Background(), a, pshEndpoint(1)); err != nil {
		t.Errorf("Unsubscribe of a missing device: %v", err)
	}
}

func TestPush_SendTest_Delivered(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.settings.system["brand_name"] = json.RawMessage(`"Acme"`)
	f.setLanguage(info.UserID, "de")
	f.subscribe(t, info, pshEndpoint(1))

	if err := f.svc.SendTest(context.Background(), info, pshEndpoint(1)); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	if len(f.sender.calls) != 1 {
		t.Fatalf("sender saw %d calls, want 1", len(f.sender.calls))
	}
	want, _ := webpush.Payload(webpush.Notification{
		Title:    "Acme",
		Body:     "Benachrichtigungen sind für dieses Gerät aktiviert.",
		Navigate: pshBase + "/user/feed",
		Tag:      "test",
	})
	call := f.sender.calls[0]
	if string(call.payload) != string(want) {
		t.Errorf("payload = %s, want %s", call.payload, want)
	}
	if call.sub.Endpoint != pshEndpoint(1) || call.keys.Public != "PUB1" || call.keys.Private != "PRIV1" {
		t.Errorf("sent to %+v with %+v", call.sub, call.keys)
	}
	row := f.repo.row(pshEndpoint(1))
	if row.LastSuccessAt == nil || !row.LastSuccessAt.Equal(f.now) {
		t.Errorf("LastSuccessAt = %v, want %v", row.LastSuccessAt, f.now)
	}
}

func TestPush_SendTest_DefaultsToWeaverInEnglish(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.settings.lang[info.UserID] = json.RawMessage(`{"not":"a string"}`)
	f.settings.system["brand_name"] = json.RawMessage(`""`)
	if err := f.svc.SendTest(context.Background(), info, pshEndpoint(1)); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	want, _ := webpush.Payload(webpush.Notification{
		Title: "Weaver", Body: "Notifications are on for this device.", Navigate: pshBase + "/user/feed", Tag: "test",
	})
	if got := f.sender.calls[0].payload; string(got) != string(want) {
		t.Errorf("payload = %s, want %s", got, want)
	}
}

func TestPush_SendTest_Gone(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.sender.answer(webpush.Gone, 410)
	err := f.svc.SendTest(context.Background(), info, pshEndpoint(1))
	wantPushKeyed(t, err, "push_subscription_gone", model.ErrNotFound)
	if f.repo.row(pshEndpoint(1)) != nil {
		t.Error("a gone device should be deleted")
	}
}

func TestPush_SendTest_Failed(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.sender.answer(webpush.Failed, 403)
	err := f.svc.SendTest(context.Background(), info, pshEndpoint(1))
	params := wantPushKeyed(t, err, "push_send_failed", model.ErrUnavailable)
	if params["status"] != "403" {
		t.Errorf("params = %v, want status 403", params)
	}
	row := f.repo.row(pshEndpoint(1))
	if row == nil || row.LastSuccessAt != nil {
		t.Errorf("a refused device stays, unstamped; got %+v", row)
	}
}

func TestPush_TrailingSlashBaseURLGivesSingleSlashLinks(t *testing.T) {
	f := newPshFixture(t)
	svc := NewPushService(PushDeps{
		Repo: f.repo, Sender: f.sender, Cipher: pshCipher{},
		UserSettings: f.settings, SystemSettings: pshSystemSettings{f.settings},
		BaseURL: pshBase + "/",
		Now:     func() time.Time { return f.now },
		GenerateKeys: func() (webpush.Keys, error) {
			return webpush.Keys{Public: "PUB", Private: "PRIV"}, nil
		},
	})
	info := pshInfo()
	if err := svc.Subscribe(context.Background(), info, pshInput(pshEndpoint(1))); err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	f.sender.answer(webpush.Delivered, 201)
	if err := svc.SendTest(context.Background(), info, pshEndpoint(1)); err != nil {
		t.Fatalf("SendTest: %v", err)
	}
	want, _ := webpush.Payload(webpush.Notification{
		Title: "Weaver", Body: "Notifications are on for this device.", Navigate: pshBase + "/user/feed", Tag: "test",
	})
	if got := f.sender.calls[0].payload; string(got) != string(want) {
		t.Errorf("payload = %s, want %s", got, want)
	}
}

func TestPush_SendTest_NoAnswer(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.sender.queue = append(f.sender.queue, pshOutcome{
		res: webpush.Result{Outcome: webpush.Failed}, err: errors.New("sending push to web.push.apple.com: timeout"),
	})
	err := f.svc.SendTest(context.Background(), info, pshEndpoint(1))
	params := wantPushKeyed(t, err, "push_send_unreachable", model.ErrUnavailable)
	if len(params) != 0 {
		t.Errorf("params = %v, want none", params)
	}
	if f.repo.row(pshEndpoint(1)) == nil {
		t.Error("a device is kept when no answer came")
	}
}

func TestPush_SendTest_UnknownEndpoint(t *testing.T) {
	f := newPshFixture(t)
	me, other := pshInfo(), pshInfo()
	f.subscribe(t, other, pshEndpoint(1))
	err := f.svc.SendTest(context.Background(), me, pshEndpoint(1)) // another user's device
	wantPushKeyed(t, err, "push_subscription_not_found", model.ErrNotFound)
	if len(f.sender.calls) != 0 {
		t.Errorf("sender saw %d calls, want none", len(f.sender.calls))
	}
}

func TestPush_SendTest_OncePerTenSeconds(t *testing.T) {
	f := newPshFixture(t)
	a, b := pshInfo(), pshInfo()
	f.subscribe(t, a, pshEndpoint(1))
	f.subscribe(t, b, pshEndpoint(2))
	ctx := context.Background()

	if err := f.svc.SendTest(ctx, a, pshEndpoint(1)); err != nil {
		t.Fatalf("first SendTest: %v", err)
	}
	f.now = f.now.Add(9 * time.Second)
	err := f.svc.SendTest(ctx, a, pshEndpoint(1))
	wantPushKeyed(t, err, "push_test_too_soon", model.ErrTooManyRequests)
	if len(f.sender.calls) != 1 {
		t.Errorf("the held-back test reached the sender: %d calls", len(f.sender.calls))
	}
	if err := f.svc.SendTest(ctx, b, pshEndpoint(2)); err != nil {
		t.Errorf("another user was held back: %v", err)
	}
	f.now = f.now.Add(1 * time.Second) // 10s after the first
	if err := f.svc.SendTest(ctx, a, pshEndpoint(1)); err != nil {
		t.Errorf("a test at 10s was refused: %v", err)
	}
	if len(f.sender.calls) != 3 {
		t.Errorf("sender saw %d calls, want 3", len(f.sender.calls))
	}
}

func TestPush_SendTest_ErrorsBeforeSending(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.repo.getKeysErr = errors.New("db down")
	if err := f.svc.SendTest(context.Background(), info, pshEndpoint(1)); err == nil {
		t.Error("SendTest with no key pair returned no error")
	}
	if len(f.sender.calls) != 0 {
		t.Error("nothing should be sent without a key pair")
	}
}

func TestPush_Notify_SendsToEachDevice(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.subscribe(t, info, pshEndpoint(2))
	f.sender.answer(webpush.Delivered, 201)
	f.sender.answer(webpush.Gone, 404)

	n := webpush.Notification{Title: "T", Body: "B", Navigate: pshBase + "/x", Tag: "session-1"}
	if got := f.svc.Notify(context.Background(), info.UserID, n); got != 1 {
		t.Fatalf("Notify = %d, want 1", got)
	}
	if len(f.sender.calls) != 2 || f.sender.calls[0].sub.Endpoint != pshEndpoint(1) || f.sender.calls[1].sub.Endpoint != pshEndpoint(2) {
		t.Errorf("sends = %+v, want device 1 then device 2", f.sender.calls)
	}
	want, _ := webpush.Payload(n)
	if string(f.sender.calls[0].payload) != string(want) {
		t.Errorf("payload = %s, want %s", f.sender.calls[0].payload, want)
	}
	if row := f.repo.row(pshEndpoint(1)); row == nil || row.LastSuccessAt == nil {
		t.Errorf("the delivered device should be stamped, got %+v", row)
	}
	if f.repo.row(pshEndpoint(2)) != nil {
		t.Error("the gone device should be deleted")
	}
}

// cancelOnSend is a sender that ends its context on the first send.
type cancelOnSend struct {
	pshSender
	cancel context.CancelFunc
}

func (s *cancelOnSend) Send(ctx context.Context, sub webpush.Subscription, keys webpush.Keys, payload []byte) (webpush.Result, error) {
	res, err := s.pshSender.Send(ctx, sub, keys, payload)
	s.cancel()
	return res, err
}

func TestPush_Notify_StopsWhenContextEnds(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.subscribe(t, info, pshEndpoint(2))
	ctx, cancel := context.WithCancel(context.Background())
	sender := &cancelOnSend{cancel: cancel}
	f.svc = NewPushService(PushDeps{
		Repo: f.repo, Sender: sender, Cipher: pshCipher{},
		UserSettings: f.settings, SystemSettings: pshSystemSettings{f.settings}, BaseURL: pshBase,
		Now: func() time.Time { return f.now },
	})

	// The first send ends the context: the second device is not tried, and the
	// first, which was accepted, is counted.
	if got := f.svc.Notify(ctx, info.UserID, webpush.Notification{Title: "T"}); got != 1 {
		t.Errorf("Notify = %d, want 1 (what was accepted)", got)
	}
	if len(sender.calls) != 1 {
		t.Errorf("sender saw %d calls, want 1", len(sender.calls))
	}

	// A context that has already ended sends nothing.
	sender.calls = nil
	if got := f.svc.Notify(ctx, info.UserID, webpush.Notification{Title: "T"}); got != 0 || len(sender.calls) != 0 {
		t.Errorf("an ended context: Notify = %d with %d calls, want 0 and none", got, len(sender.calls))
	}
}

func TestPush_Notify_NoDevices(t *testing.T) {
	f := newPshFixture(t)
	if got := f.svc.Notify(context.Background(), uuid.New(), webpush.Notification{Title: "T"}); got != 0 {
		t.Errorf("Notify = %d, want 0", got)
	}
	if len(f.sender.calls) != 0 || f.repo.getKeysCalls != 0 || f.repo.ensureKeysCalls != 0 || f.gens != 0 {
		t.Errorf("nothing should be touched: sends %d, key reads %d, key writes %d, generated %d",
			len(f.sender.calls), f.repo.getKeysCalls, f.repo.ensureKeysCalls, f.gens)
	}
}

func TestPush_Notify_KeepsADeviceThePushServiceRefused(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.sender.answer(webpush.Failed, 403)
	if got := f.svc.Notify(context.Background(), info.UserID, webpush.Notification{Title: "T"}); got != 0 {
		t.Errorf("Notify = %d, want 0", got)
	}
	if row := f.repo.row(pshEndpoint(1)); row == nil || row.LastSuccessAt != nil {
		t.Errorf("a refused device stays, unstamped; got %+v", row)
	}
}

func TestPush_Notify_FailuresAreNotAccepted(t *testing.T) {
	f := newPshFixture(t)
	info := pshInfo()
	f.subscribe(t, info, pshEndpoint(1))
	f.subscribe(t, info, pshEndpoint(2))
	f.sender.queue = append(f.sender.queue, pshOutcome{
		res: webpush.Result{Outcome: webpush.Failed}, err: errors.New("transport"),
	})
	f.sender.answer(webpush.Delivered, 201)
	if got := f.svc.Notify(context.Background(), info.UserID, webpush.Notification{Title: "T"}); got != 1 {
		t.Errorf("Notify = %d, want 1: an error on one device does not stop the next", got)
	}

	f.repo.listErr = errors.New("db down")
	if got := f.svc.Notify(context.Background(), info.UserID, webpush.Notification{Title: "T"}); got != 0 {
		t.Errorf("Notify with the list failing = %d, want 0", got)
	}
	f.repo.listErr = nil

	g := newPshFixture(t)
	g.subscribe(t, info, pshEndpoint(1))
	g.repo.getKeysErr = errors.New("db down")
	if got := g.svc.Notify(context.Background(), info.UserID, webpush.Notification{Title: "T"}); got != 0 {
		t.Errorf("Notify with no key pair = %d, want 0", got)
	}
}

func TestPush_Language(t *testing.T) {
	f := newPshFixture(t)
	user := uuid.New()
	ctx := context.Background()
	if got := pushLanguage(ctx, f.settings, user); got != "en" {
		t.Errorf("unset language = %q, want en", got)
	}
	f.setLanguage(user, "ja")
	if got := pushLanguage(ctx, f.settings, user); got != "ja" {
		t.Errorf("language = %q, want ja", got)
	}
	f.settings.lang[user] = json.RawMessage(`""`)
	if got := pushLanguage(ctx, f.settings, user); got != "en" {
		t.Errorf("empty language = %q, want en", got)
	}
	f.settings.lang[user] = json.RawMessage(`42`)
	if got := pushLanguage(ctx, f.settings, user); got != "en" {
		t.Errorf("unreadable language = %q, want en", got)
	}
}
