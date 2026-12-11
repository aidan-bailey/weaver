package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aidan-bailey/weaver/internal/codeintel"
)

// settings is what the environment configures: the supervisor's own Config
// and the address it listens on.
type settings struct {
	codeintel.Config
	Addr string
}

// loadSettings reads the supervisor's configuration with getenv. The token is
// read here once; nothing else of the environment is passed on, since the
// supervisor builds every child's environment from scratch.
func loadSettings(getenv func(string) string) (settings, error) {
	val := func(key, def string) string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return v
		}
		return def
	}
	token := strings.TrimSpace(getenv("SERENA_TOKEN"))
	if token == "" {
		return settings{}, errors.New("SERENA_TOKEN must be set")
	}
	mirrors := val("MIRROR_DIR", "")
	if mirrors == "" {
		return settings{}, errors.New("MIRROR_DIR must be set")
	}
	poll, err := time.ParseDuration(val("SERENA_POLL_INTERVAL", "30s"))
	if err != nil || poll <= 0 {
		return settings{}, fmt.Errorf("SERENA_POLL_INTERVAL must be a positive duration such as 30s: %v", err)
	}
	return settings{
		Config: codeintel.Config{
			MirrorDir:    mirrors,
			DataDir:      val("SERENA_DATA_DIR", "/var/lib/serena"),
			Token:        token,
			SerenaBin:    val("SERENA_BIN", "serena"),
			PathEnv:      getenv("PATH"),
			PollInterval: poll,

			LanguageServersDir: val("SERENA_LS_DIR", ""),
		},
		Addr: val("SERENA_ADDR", ":9140"),
	}, nil
}
