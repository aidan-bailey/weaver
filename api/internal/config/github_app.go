package config

import (
	"crypto/rsa"
	"errors"
	"fmt"
	"strings"

	"github.com/golang-jwt/jwt/v5"
)

// DefaultGitHubAPIURL is the public GitHub REST API.
const DefaultGitHubAPIURL = "https://api.github.com"

// GitHubApp is this instance's GitHub App registration.
type GitHubApp struct {
	ClientID string // JWT issuer
	Slug     string // the App's URL slug, for the install link
	Key      *rsa.PrivateKey
}

// LoadGitHubApp reads the GITHUB_APP_* variables through getenv, and the key
// file through readFile. It returns nil, nil when none is set, and an error
// for a partial set, both key variables, an unreadable key file, or a key
// that is not an RSA private key (PKCS#1 or PKCS#8 PEM). An inline key
// without newlines may use the two characters `\n` for them.
func LoadGitHubApp(getenv func(string) string, readFile func(string) ([]byte, error)) (*GitHubApp, error) {
	clientID := strings.TrimSpace(getenv("GITHUB_APP_CLIENT_ID"))
	slug := strings.TrimSpace(getenv("GITHUB_APP_SLUG"))
	inline := strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY"))
	file := strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY_FILE"))

	if clientID == "" && slug == "" && inline == "" && file == "" {
		return nil, nil
	}
	if inline != "" && file != "" {
		return nil, errors.New("set only one of GITHUB_APP_PRIVATE_KEY and GITHUB_APP_PRIVATE_KEY_FILE")
	}
	if clientID == "" || slug == "" || (inline == "" && file == "") {
		return nil, errors.New("GITHUB_APP_CLIENT_ID, GITHUB_APP_SLUG and GITHUB_APP_PRIVATE_KEY or GITHUB_APP_PRIVATE_KEY_FILE must all be set")
	}

	keyPEM := []byte(inline)
	if file != "" {
		b, err := readFile(file)
		if err != nil {
			return nil, fmt.Errorf("reading GITHUB_APP_PRIVATE_KEY_FILE: %w", err)
		}
		keyPEM = b
	} else if !strings.Contains(inline, "\n") {
		keyPEM = []byte(strings.ReplaceAll(inline, `\n`, "\n"))
	}

	key, err := jwt.ParseRSAPrivateKeyFromPEM(keyPEM)
	if err != nil {
		return nil, fmt.Errorf("parsing GitHub App private key: %w", err)
	}
	return &GitHubApp{ClientID: clientID, Slug: slug, Key: key}, nil
}
