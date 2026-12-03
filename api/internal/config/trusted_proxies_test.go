package config

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestParseTrustedProxies_DefaultWhenEmpty(t *testing.T) {
	got, err := parseTrustedProxies("  ")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(DefaultTrustedProxies) {
		t.Fatalf("got %d prefixes, want %d", len(got), len(DefaultTrustedProxies))
	}
	for _, addr := range []string{"127.0.0.1", "::1", "172.18.0.5", "10.1.2.3", "192.168.1.1", "fd00::1"} {
		if !containsAddr(got, addr) {
			t.Errorf("default trusted proxies should contain %s", addr)
		}
	}
	for _, addr := range []string{"203.0.113.9", "8.8.8.8", "2001:db8::1"} {
		if containsAddr(got, addr) {
			t.Errorf("default trusted proxies must not contain public %s", addr)
		}
	}
}

func TestParseTrustedProxies_None(t *testing.T) {
	got, err := parseTrustedProxies("None")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no trusted proxies, got %v", got)
	}
}

func TestParseTrustedProxies_List(t *testing.T) {
	got, err := parseTrustedProxies(" 203.0.113.0/24 , 198.51.100.7,, ::ffff:192.0.2.1, 2001:db8::/32,10.1.2.3/8")
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{
		netip.MustParsePrefix("203.0.113.0/24"),
		netip.MustParsePrefix("198.51.100.7/32"),
		netip.MustParsePrefix("192.0.2.1/32"),
		netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("10.0.0.0/8"),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseTrustedProxies_Invalid(t *testing.T) {
	for _, v := range []string{"10.0.0.0/33", "not-an-ip", "10.0.0.0/8,proxy.local"} {
		if _, err := parseTrustedProxies(v); err == nil || !strings.Contains(err.Error(), "TRUSTED_PROXIES") {
			t.Errorf("parseTrustedProxies(%q): expected a TRUSTED_PROXIES error, got %v", v, err)
		}
	}
}

func TestLoad_TrustedProxiesAndLoginThrottle(t *testing.T) {
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("STORAGE_ACCESS_KEY", "a")
	t.Setenv("STORAGE_SECRET_KEY", "b")

	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("LOGIN_MAX_FAILURES", "")
	t.Setenv("LOGIN_FAILURE_WINDOW", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedProxies) != len(DefaultTrustedProxies) {
		t.Errorf("TrustedProxies: got %v, want the defaults", cfg.TrustedProxies)
	}
	if cfg.LoginMaxFailures != DefaultLoginMaxFailures || cfg.LoginFailureWindow != DefaultLoginFailureWindow {
		t.Errorf("login throttle defaults: got %d/%s", cfg.LoginMaxFailures, cfg.LoginFailureWindow)
	}

	t.Setenv("TRUSTED_PROXIES", "10.9.0.0/16")
	t.Setenv("LOGIN_MAX_FAILURES", "3")
	t.Setenv("LOGIN_FAILURE_WINDOW", "1m")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if want := []netip.Prefix{netip.MustParsePrefix("10.9.0.0/16")}; !reflect.DeepEqual(cfg.TrustedProxies, want) {
		t.Errorf("TrustedProxies: got %v, want %v", cfg.TrustedProxies, want)
	}
	if cfg.LoginMaxFailures != 3 || cfg.LoginFailureWindow.String() != "1m0s" {
		t.Errorf("login throttle: got %d/%s, want 3/1m0s", cfg.LoginMaxFailures, cfg.LoginFailureWindow)
	}

	t.Setenv("LOGIN_MAX_FAILURES", "0")
	t.Setenv("LOGIN_FAILURE_WINDOW", "soon")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LoginMaxFailures != DefaultLoginMaxFailures || cfg.LoginFailureWindow != DefaultLoginFailureWindow {
		t.Errorf("invalid login throttle values should fall back to defaults, got %d/%s", cfg.LoginMaxFailures, cfg.LoginFailureWindow)
	}

	t.Setenv("TRUSTED_PROXIES", "proxy.local")
	if _, err := Load(); err == nil {
		t.Fatal("expected Load to reject an invalid TRUSTED_PROXIES")
	}
}

func containsAddr(prefixes []netip.Prefix, addr string) bool {
	a := netip.MustParseAddr(addr)
	for _, p := range prefixes {
		if p.Contains(a) {
			return true
		}
	}
	return false
}
