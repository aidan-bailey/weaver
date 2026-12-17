package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/hkdf"
)

// The sender is exercised end to end against httptest TLS servers: the library
// encrypts and posts for real, and the receiver decrypts what arrives. Nothing
// here is skipped; the paths no test reaches are the library's own.

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// device is a push subscriber: the browser's key pair and auth secret.
type device struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newDevice(t *testing.T) device {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	must(t, err)
	auth := make([]byte, 16)
	_, err = io.ReadFull(rand.Reader, auth)
	must(t, err)
	return device{key: key, auth: auth}
}

func (d device) subscription(endpoint string) Subscription {
	return Subscription{
		Endpoint: endpoint,
		P256dh:   base64.RawURLEncoding.EncodeToString(d.key.PublicKey().Bytes()),
		Auth:     base64.RawURLEncoding.EncodeToString(d.auth),
	}
}

// recorded is what a receiver saw of one request.
type recorded struct {
	header http.Header
	body   []byte
}

// receiver is a push service: it answers each request with the next status of
// its script (the last one repeats) and records what it was sent.
type receiver struct {
	srv  *httptest.Server
	mu   sync.Mutex
	seen []recorded
	// script is the status for the 1st, 2nd, ... request.
	script []int
}

func newReceiver(t *testing.T, script ...int) *receiver {
	t.Helper()
	r := &receiver{script: script}
	r.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		i := len(r.seen)
		r.seen = append(r.seen, recorded{header: req.Header.Clone(), body: body})
		r.mu.Unlock()
		if i >= len(r.script) {
			i = len(r.script) - 1
		}
		w.WriteHeader(r.script[i])
	}))
	t.Cleanup(r.srv.Close)
	return r
}

func (r *receiver) requests() []recorded {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recorded(nil), r.seen...)
}

func (r *receiver) endpoint() string { return r.srv.URL + "/push/secret-token" }

// senderFor is a Sender that may post to srv and trusts its certificate.
func senderFor(srv *httptest.Server) *Sender {
	return NewSender(Config{
		Hosts:      []string{srv.Listener.Addr().String()},
		Subject:    "https://weaver.example.com",
		Transport:  srv.Client().Transport,
		RetryPause: time.Millisecond,
	})
}

func newKeys(t *testing.T) Keys {
	t.Helper()
	k, err := GenerateKeys()
	must(t, err)
	return k
}

func TestSender_DeliversEncryptedWithVAPID(t *testing.T) {
	rcv := newReceiver(t, http.StatusCreated)
	dev := newDevice(t)
	keys := newKeys(t)
	payload, err := Payload(Notification{Title: "T", Body: "B", Navigate: "https://w/x", Tag: "t"})
	must(t, err)

	res, err := senderFor(rcv.srv).Send(context.Background(), dev.subscription(rcv.endpoint()), keys, payload)
	must(t, err)

	if res != (Result{Outcome: Delivered, Status: http.StatusCreated}) {
		t.Errorf("result = %+v, want {Delivered 201}", res)
	}
	reqs := rcv.requests()
	if len(reqs) != 1 {
		t.Fatalf("receiver saw %d requests, want 1", len(reqs))
	}
	h := reqs[0].header
	for name, want := range map[string]string{
		"Content-Encoding": "aes128gcm",
		"Ttl":              "43200",
		"Urgency":          "high",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}

	// Authorization: "vapid t=<jwt>, k=<public key>".
	auth := h.Get("Authorization")
	if !strings.HasPrefix(auth, "vapid t=") {
		t.Fatalf("Authorization = %q, want a vapid header", auth)
	}
	token, k, ok := strings.Cut(strings.TrimPrefix(auth, "vapid t="), ", k=")
	if !ok || k != keys.Public {
		t.Fatalf("Authorization carries k=%q, want %q", k, keys.Public)
	}

	// The JWT verifies under the public key and carries the VAPID claims.
	pubBytes, err := base64.RawURLEncoding.DecodeString(keys.Public)
	must(t, err)
	if _, err := ecdh.P256().NewPublicKey(pubBytes); err != nil {
		t.Fatalf("public key is not a P-256 point: %v", err)
	}
	pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(pubBytes[1:33]), Y: new(big.Int).SetBytes(pubBytes[33:65])}
	claims := jwt.MapClaims{}
	_, err = jwt.ParseWithClaims(token, claims, func(*jwt.Token) (any, error) { return pub, nil },
		jwt.WithValidMethods([]string{"ES256"}), jwt.WithExpirationRequired())
	must(t, err)
	if claims["sub"] != "https://weaver.example.com" {
		t.Errorf("sub = %v, want the https subject with no mailto:", claims["sub"])
	}
	if claims["aud"] != rcv.srv.URL {
		t.Errorf("aud = %v, want the receiver's origin %q", claims["aud"], rcv.srv.URL)
	}
	exp, ok := claims["exp"].(float64)
	if !ok || time.Until(time.Unix(int64(exp), 0)) > 24*time.Hour || time.Until(time.Unix(int64(exp), 0)) <= 0 {
		t.Errorf("exp = %v, want within the next 24h", claims["exp"])
	}

	if got := decrypt(t, reqs[0].body, dev.key, dev.auth); !bytes.Equal(got, payload) {
		t.Errorf("decrypted body = %q, want %q", got, payload)
	}
}

func TestSender_GoneOn404And410(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		rcv := newReceiver(t, status)
		res, err := senderFor(rcv.srv).Send(context.Background(), newDevice(t).subscription(rcv.endpoint()), newKeys(t), []byte("x"))
		must(t, err)
		if res != (Result{Outcome: Gone, Status: status}) {
			t.Errorf("status %d: result = %+v, want {Gone %[1]d}", status, res)
		}
		if n := len(rcv.requests()); n != 1 {
			t.Errorf("status %d: %d requests, want 1", status, n)
		}
	}
}

func TestSender_RetriesOn5xxAnd429(t *testing.T) {
	tests := []struct {
		name     string
		script   []int
		want     Result
		requests int
	}{
		{"recovers", []int{503, 503, 201}, Result{Delivered, 201}, 3},
		{"503 throughout", []int{503}, Result{Failed, 503}, 3},
		{"429 throughout", []int{429}, Result{Failed, 429}, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rcv := newReceiver(t, tt.script...)
			res, err := senderFor(rcv.srv).Send(context.Background(), newDevice(t).subscription(rcv.endpoint()), newKeys(t), []byte("x"))
			must(t, err)
			if res != tt.want {
				t.Errorf("result = %+v, want %+v", res, tt.want)
			}
			if n := len(rcv.requests()); n != tt.requests {
				t.Errorf("%d requests, want %d", n, tt.requests)
			}
		})
	}
}

func TestSender_NoRetryOnOtherStatus(t *testing.T) {
	rcv := newReceiver(t, http.StatusForbidden)
	res, err := senderFor(rcv.srv).Send(context.Background(), newDevice(t).subscription(rcv.endpoint()), newKeys(t), []byte("x"))
	must(t, err)
	if res != (Result{Outcome: Failed, Status: 403}) {
		t.Errorf("result = %+v, want {Failed 403}", res)
	}
	if n := len(rcv.requests()); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestSender_RefusesUnlistedHost(t *testing.T) {
	rcv := newReceiver(t, http.StatusCreated)
	for name, s := range map[string]*Sender{
		"DefaultHosts": NewSender(Config{Hosts: DefaultHosts, Subject: "https://weaver.example.com", Transport: rcv.srv.Client().Transport}),
		"nil hosts":    NewSender(Config{Subject: "https://weaver.example.com", Transport: rcv.srv.Client().Transport}),
	} {
		res, err := s.Send(context.Background(), newDevice(t).subscription(rcv.endpoint()), newKeys(t), []byte("x"))
		if !errors.Is(err, ErrEndpointNotAllowed) {
			t.Errorf("%s: err = %v, want ErrEndpointNotAllowed", name, err)
		}
		if res != (Result{Outcome: Failed}) {
			t.Errorf("%s: result = %+v, want {Failed 0}", name, res)
		}
	}
	if n := len(rcv.requests()); n != 0 {
		t.Errorf("the receiver saw %d requests, want 0", n)
	}
}

func TestSender_FollowsNoRedirect(t *testing.T) {
	second := newReceiver(t, http.StatusCreated)
	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, second.endpoint(), http.StatusTemporaryRedirect)
	}))
	t.Cleanup(first.Close)

	res, err := senderFor(first).Send(context.Background(), newDevice(t).subscription(first.URL+"/p"), newKeys(t), []byte("x"))
	must(t, err)
	if res != (Result{Outcome: Failed, Status: http.StatusTemporaryRedirect}) {
		t.Errorf("result = %+v, want {Failed 307}", res)
	}
	if n := len(second.requests()); n != 0 {
		t.Errorf("the redirect target saw %d requests, want 0", n)
	}
}

func TestSender_StopsWhenContextEnds(t *testing.T) {
	release := make(chan struct{})
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := senderFor(srv).Send(ctx, newDevice(t).subscription(srv.URL+"/push/secret-token"), newKeys(t), []byte("x"))
	if took := time.Since(start); took > time.Second {
		t.Errorf("Send took %v after its context ended, want under 1s", took)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a wrapped context.DeadlineExceeded", err)
	}
	if res != (Result{Outcome: Failed}) {
		t.Errorf("result = %+v, want {Failed 0}", res)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("receiver saw %d requests, want 1 (a dead context is not retried)", n)
	}
}

func TestSender_StopsWhenContextEndsBetweenAttempts(t *testing.T) {
	rcv := newReceiver(t, http.StatusServiceUnavailable)
	s := NewSender(Config{
		Hosts:      []string{rcv.srv.Listener.Addr().String()},
		Subject:    "https://weaver.example.com",
		Transport:  rcv.srv.Client().Transport,
		RetryPause: time.Hour,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := s.Send(ctx, newDevice(t).subscription(rcv.endpoint()), newKeys(t), []byte("x"))
	if took := time.Since(start); took > time.Second {
		t.Errorf("Send took %v, want the pause cut short by the context", took)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want a wrapped context.DeadlineExceeded", err)
	}
	if res.Outcome != Failed {
		t.Errorf("outcome = %v, want Failed", res.Outcome)
	}
}

func TestSender_TransportErrorIsRetriedAndHidesTheEndpoint(t *testing.T) {
	rcv := newReceiver(t, http.StatusCreated)
	s := senderFor(rcv.srv)
	endpoint := rcv.endpoint()
	rcv.srv.Close() // nothing listens any more: every attempt is refused

	res, err := s.Send(context.Background(), newDevice(t).subscription(endpoint), newKeys(t), []byte("x"))
	if err == nil {
		t.Fatal("err = nil, want a transport error")
	}
	if res != (Result{Outcome: Failed}) {
		t.Errorf("result = %+v, want {Failed 0}", res)
	}
	if strings.Contains(err.Error(), "secret-token") {
		t.Errorf("error %q carries the endpoint's path, a capability", err)
	}
}

func TestSender_UndecryptableSubscriptionFailsWithoutARequest(t *testing.T) {
	rcv := newReceiver(t, http.StatusCreated)
	sub := newDevice(t).subscription(rcv.endpoint())
	sub.P256dh = "AAAA" // decodes, but is no P-256 point
	res, err := senderFor(rcv.srv).Send(context.Background(), sub, newKeys(t), []byte("x"))
	if err == nil {
		t.Fatal("err = nil, want an encryption error")
	}
	if errors.Is(err, ErrEndpointNotAllowed) {
		t.Errorf("err = %v, want it not to blame the endpoint", err)
	}
	if res != (Result{Outcome: Failed}) {
		t.Errorf("result = %+v, want {Failed 0}", res)
	}
	if n := len(rcv.requests()); n != 0 {
		t.Errorf("the receiver saw %d requests, want 0", n)
	}
}

func TestGenerateKeys(t *testing.T) {
	k, err := GenerateKeys()
	must(t, err)
	pub, err := base64.RawURLEncoding.DecodeString(k.Public)
	must(t, err)
	priv, err := base64.RawURLEncoding.DecodeString(k.Private)
	must(t, err)
	if len(pub) != 65 || len(priv) != 32 {
		t.Errorf("public key is %d bytes and private key %d, want 65 and 32", len(pub), len(priv))
	}
	if other, _ := GenerateKeys(); other == k {
		t.Error("two calls returned the same key pair")
	}
}

// decrypt opens one RFC 8188 record sealed to a user agent as RFC 8291 says.
func decrypt(t *testing.T, body []byte, ua *ecdh.PrivateKey, auth []byte) []byte {
	t.Helper()
	salt, idLen := body[:16], int(body[20])
	asPub := body[21 : 21+idLen]
	pub, err := ecdh.P256().NewPublicKey(asPub)
	must(t, err)
	shared, err := ua.ECDH(pub)
	must(t, err)
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub...)
	ikm := expand(t, shared, auth, info, 32)
	cek := expand(t, ikm, salt, []byte("Content-Encoding: aes128gcm\x00"), 16)
	nonce := expand(t, ikm, salt, []byte("Content-Encoding: nonce\x00"), 12)
	block, err := aes.NewCipher(cek)
	must(t, err)
	gcm, err := cipher.NewGCM(block)
	must(t, err)
	plain, err := gcm.Open(nil, nonce, body[21+idLen:], nil)
	must(t, err)
	plain = bytes.TrimRight(plain, "\x00")
	return plain[:len(plain)-1] // the 0x02 that ends the last record
}

// expand is HKDF-SHA256: extract with salt, expand with info, n bytes.
func expand(t *testing.T, secret, salt, info []byte, n int) []byte {
	t.Helper()
	out := make([]byte, n)
	_, err := io.ReadFull(hkdf.New(sha256.New, secret, salt, info), out)
	must(t, err)
	return out
}
