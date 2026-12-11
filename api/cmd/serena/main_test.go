package main

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

// freeAddr returns a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func setEnv(t *testing.T, addr string) {
	t.Helper()
	t.Setenv("SERENA_TOKEN", "tok")
	t.Setenv("MIRROR_DIR", t.TempDir())
	t.Setenv("SERENA_DATA_DIR", t.TempDir())
	t.Setenv("SERENA_ADDR", addr)
	t.Setenv("SERENA_POLL_INTERVAL", "50ms")
}

func TestServe_ServesUntilItsContextEnds(t *testing.T) {
	addr := freeAddr(t)
	setEnv(t, addr)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx) }()

	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := http.Get("http://" + addr + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the supervisor never became healthy")
		}
		time.Sleep(10 * time.Millisecond)
	}
	resp, err := http.Get("http://" + addr + "/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("/status without a token = %d", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve returned %v after its context ended", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not return")
	}
}

func TestServe_FailsWhenTheAddressIsTaken(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	setEnv(t, l.Addr().String())
	if err := serve(context.Background()); err == nil {
		t.Error("serve returned nil with its address in use")
	}
}

func TestServe_FailsWithoutAToken(t *testing.T) {
	setEnv(t, freeAddr(t))
	t.Setenv("SERENA_TOKEN", "")
	if err := serve(context.Background()); err == nil {
		t.Error("serve returned nil without a token")
	}
}
