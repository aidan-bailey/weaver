package config

import (
	"time"

	"github.com/rs/zerolog/log"
)

// envSyncInterval reads the interval variable key into dst, which holds its
// default. A value that does not parse, or is negative, leaves the default
// silently. A value that parses but is not a whole number of seconds from min
// to max, the range the administrator's setting accepts (the settings'
// Validate), leaves the default with a warning: an environment value outside
// that range would give Defaults() a setting Validate rejects, and the
// administrator could not save the page without changing it. allowZero admits
// 0, which turns the sync off.
func envSyncInterval(getenv func(string) string, key string, dst *time.Duration, min, max time.Duration, allowZero bool) {
	raw := getenv(key)
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 || (d == 0 && !allowZero) {
		return
	}
	if d == 0 {
		*dst = 0
		return
	}
	if d%time.Second != 0 || d < min || d > max {
		log.Warn().Str("variable", key).Str("value", raw).Stringer("default", *dst).
			Stringer("min", min).Stringer("max", max).
			Msg("sync interval is not a whole number of seconds in the range an administrator may set; using the default")
		return
	}
	*dst = d
}
