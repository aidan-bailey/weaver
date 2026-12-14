package config

import (
	"strconv"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ServerLog configures the server activity log.
type ServerLog struct {
	MaxAgeDays int // SERVER_LOG_MAX_AGE_DAYS: entries older than this are deleted
	MaxSizeMB  int // SERVER_LOG_MAX_SIZE_MB: the oldest entries are deleted past this size
	QueueMaxMB int // SERVER_LOG_QUEUE_MAX_MB: cap on the stream that carries entries to the writer
}

// Retention is the retention the environment sets, which an administrator's
// saved setting overrides.
func (c ServerLog) Retention() model.ServerLogRetention {
	return model.ServerLogRetention{MaxAgeDays: c.MaxAgeDays, MaxSizeMB: c.MaxSizeMB}
}

// maxQueueMB bounds QueueMaxMB where it becomes bytes, so a huge setting
// cannot overflow int64 (1,048,576 MB is 1 TiB).
const maxQueueMB = 1 << 20

// QueueMaxBytes is QueueMaxMB in bytes, with QueueMaxMB clamped to
// maxQueueMB so the shift cannot overflow.
func (c ServerLog) QueueMaxBytes() int64 {
	return int64(min(c.QueueMaxMB, maxQueueMB)) << 20
}

// LoadServerLog reads the SERVER_LOG_* variables. A value that is not a
// positive integer, or that is outside the range an administrator may set
// (age and size), keeps its default.
func LoadServerLog(getenv func(string) string) ServerLog {
	c := ServerLog{MaxAgeDays: 30, MaxSizeMB: 1024, QueueMaxMB: 256}
	number := func(key string, dst *int, lo, hi int) {
		if n, err := strconv.Atoi(getenv(key)); err == nil && n >= lo && n <= hi {
			*dst = n
		}
	}
	number("SERVER_LOG_MAX_AGE_DAYS", &c.MaxAgeDays, model.MinServerLogAgeDays, model.MaxServerLogAgeDays)
	number("SERVER_LOG_MAX_SIZE_MB", &c.MaxSizeMB, model.MinServerLogSizeMB, model.MaxServerLogSizeMB)
	number("SERVER_LOG_QUEUE_MAX_MB", &c.QueueMaxMB, 1, int(^uint(0)>>1))
	return c
}
