package modelprovider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// A provider that redirects to another host must not receive the key: the
// second server sees no request at all, whatever the redirect's status.
func TestNoRedirectHTTPClient_NeverFollowsARedirect(t *testing.T) {
	// The client the worker builds: the SDK sends X-Api-Key itself.
	assertRedirectNotFollowed(t, option.WithMaxRetries(0), option.WithHTTPClient(NoRedirectHTTPClient()))
}

// New refuses a redirect with no HTTP client passed in, as the server's
// attention judge builds it, so no caller can forget the option.
func TestNew_NeverFollowsARedirectByDefault(t *testing.T) {
	assertRedirectNotFollowed(t, option.WithMaxRetries(0))
}

func assertRedirectNotFollowed(t *testing.T, opts ...option.RequestOption) {
	t.Helper()
	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var reached atomic.Int32
			var leakedKey atomic.Value
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached.Add(1)
				leakedKey.Store(r.Header.Get("X-Api-Key"))
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(target.Close)
			var redirects atomic.Int32
			redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirects.Add(1)
				http.Redirect(w, r, target.URL+"/v1/messages", status)
			}))
			t.Cleanup(redirector.Close)

			c := New(Config{Model: "claude-haiku-5-5", BaseURL: redirector.URL, APIKey: testKey}, opts...)
			_, _, err := c.JSON(context.Background(), Request{User: "hi", Schema: map[string]any{"type": "object"}, MaxTokens: 10})
			if err == nil {
				t.Fatal("JSON succeeded; a redirect is not an answer")
			}
			if n := redirects.Load(); n != 1 {
				t.Fatalf("the redirecting server got %d requests, want 1", n)
			}
			if n := reached.Load(); n != 0 {
				t.Fatalf("the redirect target got %d requests (X-Api-Key %q), want none", n, leakedKey.Load())
			}
		})
	}
}

// The default client does follow it, which is what the helper exists to stop.
func TestNoRedirectHTTPClient_PlainClientWouldFollow(t *testing.T) {
	var key atomic.Value
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key.Store(r.Header.Get("X-Api-Key"))
	}))
	t.Cleanup(target.Close)
	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirector.Close)

	req, _ := http.NewRequest(http.MethodGet, redirector.URL, nil)
	req.Header.Set("X-Api-Key", testKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if key.Load() != testKey {
		t.Fatalf("default client sent X-Api-Key %v to the redirect target, want it carried along (this is the leak)", key.Load())
	}

	resp, err = NoRedirectHTTPClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect {
		t.Fatalf("status = %d, want the 307 itself", resp.StatusCode)
	}
}
