package gitmirror

import (
	"context"
	"errors"
	"net"
	"testing"
)

func TestCheckHost(t *testing.T) {
	ctx := context.Background()
	blocked := []struct {
		name, url string
		ips       []string
	}{
		{"loopback v4", "https://evil.example/r", []string{"127.0.0.1"}},
		{"loopback v6", "https://evil.example/r", []string{"::1"}},
		{"metadata", "https://evil.example/r", []string{"169.254.169.254"}},
		{"link-local v6", "https://evil.example/r", []string{"fe80::1"}},
		{"mapped loopback", "https://evil.example/r", []string{"::ffff:127.0.0.1"}},
		{"unspecified", "https://evil.example/r", []string{"0.0.0.0"}},
		{"any blocked address", "https://evil.example/r", []string{"10.0.0.5", "127.0.0.1"}},
		{"literal metadata", "http://169.254.169.254/latest", nil},
		{"literal loopback v6", "https://[::1]/r", nil},
		{"ssh scheme", "ssh://git@example.com/r", []string{"140.82.112.3"}},
	}
	for _, tt := range blocked {
		t.Run(tt.name, func(t *testing.T) {
			_, err := checkHost(ctx, tt.url, staticResolver(tt.ips...))
			if !errors.Is(err, ErrHostBlocked) {
				t.Errorf("checkHost(%s) error = %v, want ErrHostBlocked", tt.url, err)
			}
		})
	}

	allowed := []struct {
		name, url, ip, pin string
	}{
		{"private 10/8", "https://git.internal/r", "10.0.0.5", "git.internal:443:10.0.0.5"},
		{"private 192.168", "https://git.lan/r", "192.168.1.2", "git.lan:443:192.168.1.2"},
		{"public", "https://github.com/a/b", "140.82.112.3", "github.com:443:140.82.112.3"},
		{"explicit port", "http://github-stub:8090/git/a/b", "172.18.0.4", "github-stub:8090:172.18.0.4"},
		{"plain http default port", "http://git.lan/r", "192.168.1.2", "git.lan:80:192.168.1.2"},
		{"ipv6", "https://git6.example/r", "2001:db8::1", "git6.example:443:[2001:db8::1]"},
	}
	for _, tt := range allowed {
		t.Run(tt.name, func(t *testing.T) {
			pin, err := checkHost(ctx, tt.url, staticResolver(tt.ip))
			if err != nil {
				t.Fatalf("checkHost(%s) error = %v", tt.url, err)
			}
			if pin != tt.pin {
				t.Errorf("pin = %q, want %q", pin, tt.pin)
			}
		})
	}
}

func TestCheckHost_LiteralSkipsResolver(t *testing.T) {
	called := false
	resolve := func(context.Context, string) ([]net.IP, error) { called = true; return nil, nil }
	pin, err := checkHost(context.Background(), "https://10.1.2.3/r", resolve)
	if err != nil || pin != "" || called {
		t.Errorf("pin=%q err=%v resolverCalled=%v, want empty pin, nil error, resolver not called", pin, err, called)
	}
}

func TestCheckHost_ResolverError(t *testing.T) {
	resolve := func(context.Context, string) ([]net.IP, error) { return nil, errors.New("no such host") }
	if _, err := checkHost(context.Background(), "https://nowhere.invalid/r", resolve); err == nil {
		t.Error("checkHost with failing resolver: want error")
	}
	empty := func(context.Context, string) ([]net.IP, error) { return nil, nil }
	if _, err := checkHost(context.Background(), "https://nowhere.invalid/r", empty); err == nil {
		t.Error("checkHost with no addresses: want error")
	}
}
