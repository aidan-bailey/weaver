package config

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strings"
	"sync"
	"testing"
)

var (
	testKeyOnce sync.Once
	testKey     *rsa.PrivateKey
)

func rsaKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	testKeyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		testKey = k
	})
	return testKey
}

func pkcs1PEM(t *testing.T) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey(t))}))
}

func pkcs8PEM(t *testing.T) string {
	b, err := x509.MarshalPKCS8PrivateKey(rsaKey(t))
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: b}))
}

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func noFile(string) ([]byte, error) { return nil, errors.New("no such file") }

func TestLoadGitHubApp_NotConfigured(t *testing.T) {
	app, err := LoadGitHubApp(envOf(nil), noFile)
	if app != nil || err != nil {
		t.Fatalf("got %+v, %v; want nil, nil", app, err)
	}
}

func TestLoadGitHubApp_InlineKeys(t *testing.T) {
	for name, key := range map[string]string{
		"pkcs1":           pkcs1PEM(t),
		"pkcs8":           pkcs8PEM(t),
		"escaped newline": strings.ReplaceAll(pkcs1PEM(t), "\n", `\n`),
	} {
		t.Run(name, func(t *testing.T) {
			app, err := LoadGitHubApp(envOf(map[string]string{
				"GITHUB_APP_CLIENT_ID": "Iv1.abc", "GITHUB_APP_SLUG": "weaver-test", "GITHUB_APP_PRIVATE_KEY": key,
			}), noFile)
			if err != nil {
				t.Fatalf("LoadGitHubApp: %v", err)
			}
			if app.ClientID != "Iv1.abc" || app.Slug != "weaver-test" || app.Key == nil || !app.Key.Equal(rsaKey(t)) {
				t.Fatalf("app = %+v", app)
			}
		})
	}
}

func TestLoadGitHubApp_KeyFile(t *testing.T) {
	var gotPath string
	read := func(p string) ([]byte, error) { gotPath = p; return []byte(pkcs1PEM(t)), nil }
	app, err := LoadGitHubApp(envOf(map[string]string{
		"GITHUB_APP_CLIENT_ID": "Iv1.abc", "GITHUB_APP_SLUG": "weaver-test", "GITHUB_APP_PRIVATE_KEY_FILE": "/run/key.pem",
	}), read)
	if err != nil || app == nil || gotPath != "/run/key.pem" {
		t.Fatalf("got %+v, %v, path %q", app, err, gotPath)
	}
}

func TestLoadGitHubApp_Errors(t *testing.T) {
	base := map[string]string{"GITHUB_APP_CLIENT_ID": "Iv1.abc", "GITHUB_APP_SLUG": "weaver-test"}
	with := func(extra map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range base {
			m[k] = v
		}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	tests := map[string]map[string]string{
		"slug only":       {"GITHUB_APP_SLUG": "weaver-test"},
		"no key":          base,
		"both key vars":   with(map[string]string{"GITHUB_APP_PRIVATE_KEY": pkcs1PEM(t), "GITHUB_APP_PRIVATE_KEY_FILE": "/k"}),
		"unreadable file": with(map[string]string{"GITHUB_APP_PRIVATE_KEY_FILE": "/missing"}),
		"bad key":         with(map[string]string{"GITHUB_APP_PRIVATE_KEY": "not a key"}),
	}
	for name, env := range tests {
		t.Run(name, func(t *testing.T) {
			if app, err := LoadGitHubApp(envOf(env), noFile); err == nil {
				t.Fatalf("got %+v, want an error", app)
			}
		})
	}
}
