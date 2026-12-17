package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// What an entry in the server activity log records.
const (
	ServerLogKindAPI, ServerLogKindAction, ServerLogKindTask = "api", "action", "task"
	ServerLogSourceAPI, ServerLogSourceWorker                = "api", "worker"
	ServerLogOutcomeOK, ServerLogOutcomeError                = "ok", "error"

	ServerLogTriggerRequest     = "request"
	ServerLogTriggerTransition  = "transition"
	ServerLogTriggerQueuedStart = "queued_start"
	ServerLogTriggerSchedule    = "schedule"
	ServerLogTriggerEvent       = "event"
	ServerLogTriggerStartup     = "startup"

	ServerLogActorUser         = "user"
	ServerLogActorAPIKey       = "api_key"
	ServerLogActorSystemKey    = "system_key"
	ServerLogActorAgentSession = "agent_session"
	ServerLogActorAssistant    = "assistant"
	ServerLogActorSystem       = "system"
	ServerLogActorAnonymous    = "anonymous"

	DefaultServerLogPageLimit = 50
	MaxServerLogPageLimit     = 200
)

// The caps Normalize applies: strings by runes, metadata by its JSON size.
const (
	serverLogPathMax      = 512
	serverLogUserAgentMax = 256
	serverLogStringMax    = 255
	serverLogMetadataMax  = 4096
)

// ServerLogEntry is one thing the server did: an API request, an automated
// action or a worker task run.
type ServerLogEntry struct {
	ID             uuid.UUID      `json:"id"`
	Time           time.Time      `json:"time"`
	Kind           string         `json:"kind"`
	Source         string         `json:"source"`
	Name           string         `json:"name"`
	Trigger        string         `json:"trigger,omitempty"`
	Outcome        string         `json:"outcome"`
	ErrorKey       string         `json:"error_key,omitempty"`
	DurationMS     int64          `json:"duration_ms"`
	RequestID      string         `json:"request_id,omitempty"`
	Method         string         `json:"method,omitempty"`
	Path           string         `json:"path,omitempty"`
	Status         int            `json:"status,omitempty"`
	RemoteAddr     string         `json:"remote_addr,omitempty"`
	UserAgent      string         `json:"user_agent,omitempty"`
	Attempt        int            `json:"attempt,omitempty"`
	ActorType      string         `json:"actor_type"`
	UserID         *uuid.UUID     `json:"user_id,omitempty"`
	UserEmail      string         `json:"user_email,omitempty"`
	KeyType        string         `json:"key_type,omitempty"`
	KeyID          *uuid.UUID     `json:"key_id,omitempty"`
	KeyName        string         `json:"key_name,omitempty"`
	NamespaceID    *uuid.UUID     `json:"namespace_id,omitempty"`
	NamespaceSlug  string         `json:"namespace_slug,omitempty"`
	ProjectID      *uuid.UUID     `json:"project_id,omitempty"`
	WorkItemID     *uuid.UUID     `json:"work_item_id,omitempty"`
	ItemDisplayID  string         `json:"item_display_id,omitempty"`
	SessionID      *uuid.UUID     `json:"session_id,omitempty"`
	ConversationID *uuid.UUID     `json:"conversation_id,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	SizeBytes      int            `json:"size_bytes,omitempty"`
}

// maxServerLogIDMillis is the largest timestamp a UUIDv7 holds: 48 bits of
// milliseconds.
const maxServerLogIDMillis = 1<<48 - 1

// serverLogIDMillis is t as the millisecond count of a UUIDv7, held to the
// 48 bits it has room for (a time before 1970 reads as 0).
func serverLogIDMillis(t time.Time) uint64 {
	ms := t.UnixMilli()
	if ms < 0 {
		return 0
	}
	return min(uint64(ms), maxServerLogIDMillis)
}

func stampServerLogID(id uuid.UUID, t time.Time) uuid.UUID {
	ms := serverLogIDMillis(t)
	for i := 0; i < 6; i++ {
		id[i] = byte(ms >> (8 * (5 - i)))
	}
	return id
}

// NewServerLogID returns a UUIDv7 whose timestamp is t, so IDs sort by the
// time of the entry they name. Pipeline.Record mints an entry's ID from the
// entry's own Time with it, and the list's time filter narrows by ID bound
// (ServerLogIDFloor) on the strength of that.
func NewServerLogID(t time.Time) uuid.UUID {
	return stampServerLogID(uuid.Must(uuid.NewV7()), t)
}

// ServerLogIDFloor returns the smallest UUIDv7 stamped t: every ID NewServerLogID
// makes for a time at or after t is greater than or equal to it.
func ServerLogIDFloor(t time.Time) uuid.UUID {
	var id uuid.UUID
	id[6] = 0x70 // version 7
	id[8] = 0x80 // RFC 4122 variant
	return stampServerLogID(id, t)
}

// ServerLogIDTime is the time a UUIDv7 is stamped with, to the millisecond.
func ServerLogIDTime(id uuid.UUID) time.Time {
	var ms int64
	for i := 0; i < 6; i++ {
		ms = ms<<8 | int64(id[i])
	}
	return time.UnixMilli(ms).UTC()
}

// Normalize makes the entry safe to store: UTC time, valid UTF-8 with no NUL
// bytes, every string capped, oversized metadata replaced.
func (e *ServerLogEntry) Normalize() {
	e.Time = e.Time.UTC()
	for _, f := range []*string{
		&e.Kind, &e.Source, &e.Name, &e.Trigger, &e.Outcome, &e.ErrorKey, &e.RequestID, &e.Method,
		&e.RemoteAddr, &e.ActorType, &e.UserEmail, &e.KeyType, &e.KeyName, &e.NamespaceSlug, &e.ItemDisplayID,
	} {
		*f = cleanServerLogString(*f, serverLogStringMax)
	}
	e.Path = cleanServerLogString(e.Path, serverLogPathMax)
	e.UserAgent = cleanServerLogString(e.UserAgent, serverLogUserAgentMax)
	if len(e.Metadata) > 0 {
		e.Metadata = cleanServerLogMetadata(e.Metadata)
		// A NUL a value of some other type still carries encodes as \u0000,
		// which Postgres jsonb rejects and which would fail a whole batch.
		raw, err := json.Marshal(e.Metadata)
		if err != nil || len(raw) > serverLogMetadataMax || hasEncodedNUL(raw) {
			e.Metadata = map[string]any{"truncated": true}
		}
	}
}

// hasEncodedNUL reports whether JSON text holds the escape \u0000. A
// backslash run before the u decides it: an odd run ends in the escape's own
// backslash, while an even one is escaped backslashes followed by the text
// "u0000", as a string holding the six characters \u0000 encodes.
func hasEncodedNUL(raw []byte) bool {
	const esc = `\u0000`
	for i := 0; ; {
		j := bytes.Index(raw[i:], []byte(esc))
		if j < 0 {
			return false
		}
		at := i + j
		run := 0
		for k := at - 1; k >= 0 && raw[k] == '\\'; k-- {
			run++
		}
		if run%2 == 0 {
			return true
		}
		i = at + 1
	}
}

// cleanServerLogMetadata returns m with every key and string value, at any
// depth, made valid UTF-8 without NUL bytes. Values of types other than
// string, map[string]any, []any, map[string]string and []string pass through.
// Keys are visited in sorted order, so of two keys that clean to the same key
// the value of the last in that order is kept, the same on every run.
func cleanServerLogMetadata(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out[scrubServerLogString(k)] = cleanServerLogValue(m[k])
	}
	return out
}

func cleanServerLogValue(v any) any {
	switch v := v.(type) {
	case string:
		return scrubServerLogString(v)
	case map[string]any:
		return cleanServerLogMetadata(v)
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = cleanServerLogValue(x)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(v))
		for _, k := range slices.Sorted(maps.Keys(v)) { // sorted, as in cleanServerLogMetadata
			out[scrubServerLogString(k)] = scrubServerLogString(v[k])
		}
		return out
	case []string:
		out := make([]string, len(v))
		for i, x := range v {
			out[i] = scrubServerLogString(x)
		}
		return out
	default:
		return v
	}
}

// scrubServerLogString makes s valid UTF-8 without NUL bytes.
func scrubServerLogString(s string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", "")
}

// cleanServerLogString makes s valid UTF-8 without NUL bytes and keeps its
// first limit runes.
func cleanServerLogString(s string, limit int) string {
	s = scrubServerLogString(s)
	if len(s) <= limit { // a rune takes at least one byte
		return s
	}
	n := 0
	for i := range s {
		if n == limit {
			return s[:i]
		}
		n++
	}
	return s
}

// ServerLogFilter narrows a listing of the log. Zero fields do not filter.
type ServerLogFilter struct {
	From, To      *time.Time
	Kinds         []string
	ActorTypes    []string
	UserID, KeyID *uuid.UUID
	Method        string
	StatusClasses []int // 2, 3, 4, 5
	Q             string
	RequestID     string
	Item          string     // a display ID
	SessionID     *uuid.UUID // matches session_id or conversation_id
	Outcome       string
	NamespaceID   *uuid.UUID
	NoNamespace   bool
	Cursor        *uuid.UUID
	Limit         int
}

// ServerLogPage is one page of a listing, newest first.
type ServerLogPage struct {
	Entries []ServerLogEntry
	HasMore bool
}

// ServerLogStats is what the log holds and what waits to be written to it.
type ServerLogStats struct {
	TotalBytes int64      `json:"total_bytes"`
	Entries    int64      `json:"entries"`
	OldestAt   *time.Time `json:"oldest_at"`
	Pending    *int64     `json:"pending"` // nil without NATS
}

// SettingServerLogRetention is the system setting (a ServerLogRetention
// object) an administrator saves to override the SERVER_LOG_* variables.
const SettingServerLogRetention = "server_log_retention"

// The range an administrator may set the log's retention in.
const (
	MinServerLogAgeDays, MaxServerLogAgeDays = 1, 3650
	MinServerLogSizeMB, MaxServerLogSizeMB   = 16, 1048576
)

// ServerLogRetention is how long and how large the log may grow.
type ServerLogRetention struct {
	MaxAgeDays int `json:"max_age_days"`
	MaxSizeMB  int `json:"max_size_mb"`
}

// Validate checks both limits against their bounds.
func (s ServerLogRetention) Validate() error {
	if s.MaxAgeDays < MinServerLogAgeDays || s.MaxAgeDays > MaxServerLogAgeDays {
		return fmt.Errorf("%w: max_age_days must be between %d and %d", ErrValidation, MinServerLogAgeDays, MaxServerLogAgeDays)
	}
	if s.MaxSizeMB < MinServerLogSizeMB || s.MaxSizeMB > MaxServerLogSizeMB {
		return fmt.Errorf("%w: max_size_mb must be between %d and %d", ErrValidation, MinServerLogSizeMB, MaxServerLogSizeMB)
	}
	return nil
}

// ParseServerLogRetention reads the setting's JSON. Both fields are required
// and must be integers, unknown fields are refused; it does not check the
// range (Validate does).
func ParseServerLogRetention(raw json.RawMessage) (ServerLogRetention, error) {
	var in struct {
		MaxAgeDays *int `json:"max_age_days"`
		MaxSizeMB  *int `json:"max_size_mb"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return ServerLogRetention{}, fmt.Errorf("%w: invalid server log retention: %v", ErrValidation, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return ServerLogRetention{}, fmt.Errorf("%w: invalid server log retention: unexpected data after the object", ErrValidation)
	}
	switch {
	case in.MaxAgeDays == nil:
		return ServerLogRetention{}, fmt.Errorf("%w: max_age_days is required", ErrValidation)
	case in.MaxSizeMB == nil:
		return ServerLogRetention{}, fmt.Errorf("%w: max_size_mb is required", ErrValidation)
	}
	return ServerLogRetention{MaxAgeDays: *in.MaxAgeDays, MaxSizeMB: *in.MaxSizeMB}, nil
}
