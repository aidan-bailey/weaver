package model

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

func TestServerLogEntry_Normalize_CapsAndCleans(t *testing.T) {
	e := ServerLogEntry{
		Time:      time.Date(2026, 12, 13, 14, 0, 0, 0, time.FixedZone("x", 7200)),
		Path:      "/a\x00b\xff" + strings.Repeat("p", 600),
		UserAgent: strings.Repeat("u", 300),
		Name:      strings.Repeat("n", 300),
		Metadata:  map[string]any{"big": strings.Repeat("m", 5000)},
	}
	e.Normalize()
	if e.Time.Location() != time.UTC {
		t.Errorf("time not UTC")
	}
	if !utf8.ValidString(e.Path) || strings.ContainsRune(e.Path, 0) {
		t.Errorf("path not cleaned: %q", e.Path[:8])
	}
	if n := utf8.RuneCountInString(e.Path); n != 512 {
		t.Errorf("path runes = %d, want 512", n)
	}
	if n := len(e.UserAgent); n != 256 {
		t.Errorf("user agent = %d, want 256", n)
	}
	if n := len(e.Name); n != 255 {
		t.Errorf("name = %d, want 255", n)
	}
	if e.Metadata["truncated"] != true || len(e.Metadata) != 1 {
		t.Errorf("metadata = %v, want only truncated", e.Metadata)
	}
}

func TestServerLogEntry_Normalize_CapsByRunesNotBytes(t *testing.T) {
	e := ServerLogEntry{Name: strings.Repeat("é", 300), UserEmail: strings.Repeat("日", 300)}
	e.Normalize()
	if n := utf8.RuneCountInString(e.Name); n != 255 || !utf8.ValidString(e.Name) {
		t.Errorf("name runes = %d valid=%v, want 255 valid", n, utf8.ValidString(e.Name))
	}
	if n := utf8.RuneCountInString(e.UserEmail); n != 255 || !utf8.ValidString(e.UserEmail) {
		t.Errorf("email runes = %d, want 255 valid", n)
	}
}

func TestServerLogEntry_Normalize_CleansMetadataStrings(t *testing.T) {
	e := ServerLogEntry{Metadata: map[string]any{
		"a\x00k": "v\x00\xff",
		"nested": map[string]any{"s": "x\x00"},
		"list":   []any{"y\x00", 3},
	}}
	e.Normalize()
	raw, err := json.Marshal(e.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `\u0000`) || strings.ContainsRune(string(raw), 0) {
		t.Errorf("metadata still holds a NUL: %q", raw)
	}
	if e.Metadata["ak"] != "v\uFFFD" {
		t.Errorf("metadata = %#v, want key ak with a cleaned value", e.Metadata)
	}
	if got := e.Metadata["nested"].(map[string]any)["s"]; got != "x" {
		t.Errorf("nested s = %q, want x", got)
	}
	list := e.Metadata["list"].([]any)
	if list[0] != "y" || list[1] != 3 {
		t.Errorf("list = %#v, want [y 3]", list)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			if !utf8.ValidString(v) {
				t.Errorf("invalid UTF-8 string %q", v)
			}
		case map[string]any:
			for k, x := range v {
				walk(k)
				walk(x)
			}
		case []any:
			for _, x := range v {
				walk(x)
			}
		}
	}
	walk(e.Metadata)
}

func TestServerLogEntry_Normalize_UncleanableMetadataNulReplaced(t *testing.T) {
	// A type the cleaner does not walk still must not let a NUL through.
	e := ServerLogEntry{Metadata: map[string]any{"s": struct{ V string }{"a\x00b"}}}
	e.Normalize()
	if e.Metadata["truncated"] != true || len(e.Metadata) != 1 {
		t.Errorf("metadata = %v, want only truncated", e.Metadata)
	}
}

func TestServerLogEntry_Normalize_KeepsSmallMetadata(t *testing.T) {
	e := ServerLogEntry{Metadata: map[string]any{"k": "v", "n": 3}}
	e.Normalize()
	if len(e.Metadata) != 2 || e.Metadata["k"] != "v" {
		t.Errorf("metadata = %v, want unchanged", e.Metadata)
	}
}

// Cleaning runs before the size check: the NULs alone encode to 6,000 bytes,
// over the limit, and clean to nothing.
func TestServerLogEntry_Normalize_CleansMetadataBeforeTheSizeCheck(t *testing.T) {
	e := ServerLogEntry{Metadata: map[string]any{"k": "a" + strings.Repeat("\x00", 1000) + "b"}}
	e.Normalize()
	if len(e.Metadata) != 1 || e.Metadata["k"] != "ab" {
		t.Errorf("metadata = %v, want the cleaned string kept", e.Metadata)
	}
}

// A metadata string has no cap of its own, as the entry's fields have: only
// the whole encoding has one.
func TestServerLogEntry_Normalize_KeepsALongMetadataStringUnderTheLimit(t *testing.T) {
	long := strings.Repeat("x", serverLogMetadataMax-100)
	if len(long) <= serverLogStringMax {
		t.Fatalf("the string must be longer than a field's cap (%d) to show anything", serverLogStringMax)
	}
	e := ServerLogEntry{Metadata: map[string]any{"k": long}}
	e.Normalize()
	if e.Metadata["k"] != long {
		t.Errorf("a %d-byte metadata string under the %d-byte limit was changed", len(long), serverLogMetadataMax)
	}
}

// Two keys that clean to the same key keep one value, the same on every run:
// the last key in sorted order ("ab" sorts after "a\x00b") wins, at the top
// level and in nested maps of both kinds.
func TestServerLogEntry_Normalize_CollidingKeysKeepTheSameValue(t *testing.T) {
	for i := 0; i < 50; i++ {
		e := ServerLogEntry{Metadata: map[string]any{
			"a\x00b": "x", "ab": "y",
			"any": map[string]any{"a\x00b": "x", "ab": "y"},
			"str": map[string]string{"a\x00b": "x", "ab": "y"},
		}}
		e.Normalize()
		if got := e.Metadata["ab"]; got != "y" {
			t.Fatalf("run %d: top-level ab = %v, want y", i, got)
		}
		if got := e.Metadata["any"].(map[string]any)["ab"]; got != "y" {
			t.Fatalf("run %d: nested map[string]any ab = %v, want y", i, got)
		}
		if got := e.Metadata["str"].(map[string]string)["ab"]; got != "y" {
			t.Fatalf("run %d: nested map[string]string ab = %v, want y", i, got)
		}
	}
}

// A string holding the six characters \u0000 is text, not a NUL: it encodes
// as \\u0000 and is kept, while a real NUL the cleaner cannot reach still
// replaces the metadata.
func TestServerLogEntry_Normalize_LiteralEscapeTextIsKept(t *testing.T) {
	for _, s := range []string{`\u0000`, `\\u0000`, `a\u0000b`} {
		e := ServerLogEntry{Metadata: map[string]any{"s": s}}
		e.Normalize()
		if e.Metadata["s"] != s || len(e.Metadata) != 1 {
			t.Errorf("metadata for %q = %v, want it kept", s, e.Metadata)
		}
	}
	// A literal backslash before a real NUL: the NUL's escape follows an
	// escaped backslash, so it is a real one.
	e := ServerLogEntry{Metadata: map[string]any{"s": struct{ V string }{`\` + "\x00"}}}
	e.Normalize()
	if e.Metadata["truncated"] != true || len(e.Metadata) != 1 {
		t.Errorf("metadata = %v, want only truncated", e.Metadata)
	}
}

func TestServerLogEntry_Normalize_UnencodableMetadataReplaced(t *testing.T) {
	e := ServerLogEntry{Metadata: map[string]any{"f": func() {}}}
	e.Normalize()
	if e.Metadata["truncated"] != true || len(e.Metadata) != 1 {
		t.Errorf("metadata = %v, want only truncated", e.Metadata)
	}
}

func TestServerLogEntry_JSONRoundTrip(t *testing.T) {
	uid := uuid.Must(uuid.NewV7())
	full := ServerLogEntry{
		ID: uuid.Must(uuid.NewV7()), Time: time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC),
		Kind: ServerLogKindAPI, Source: ServerLogSourceAPI, Name: "GET /x", Trigger: ServerLogTriggerRequest,
		Outcome: ServerLogOutcomeOK, DurationMS: 12, Method: "GET", Path: "/x", Status: 200,
		ActorType: ServerLogActorUser, UserID: &uid, UserEmail: "a@b.c", Metadata: map[string]any{"k": "v"},
		SizeBytes: 100,
	}
	sparse := ServerLogEntry{ID: uuid.Must(uuid.NewV7()), Time: time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC),
		Kind: ServerLogKindTask, Source: ServerLogSourceWorker, Name: "t", Outcome: ServerLogOutcomeError,
		ActorType: ServerLogActorSystem}
	for name, in := range map[string]ServerLogEntry{"full": full, "sparse": sparse} {
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatalf("%s: marshal: %v", name, err)
		}
		var out ServerLogEntry
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("%s: unmarshal: %v", name, err)
		}
		if !reflect.DeepEqual(in, out) {
			t.Errorf("%s: round trip differs:\n in  %+v\n out %+v", name, in, out)
		}
	}
	if out := func() ServerLogEntry {
		raw, _ := json.Marshal(sparse)
		var o ServerLogEntry
		_ = json.Unmarshal(raw, &o)
		return o
	}(); out.UserID != nil || out.KeyID != nil || out.NamespaceID != nil || out.ProjectID != nil ||
		out.WorkItemID != nil || out.SessionID != nil || out.ConversationID != nil {
		t.Errorf("nil pointers did not stay nil: %+v", out)
	}
}

func TestServerLogRetention_Validate(t *testing.T) {
	tests := []struct {
		name string
		in   ServerLogRetention
		ok   bool
	}{
		{"defaults", ServerLogRetention{30, 1024}, true},
		{"lower bounds", ServerLogRetention{MinServerLogAgeDays, MinServerLogSizeMB}, true},
		{"upper bounds", ServerLogRetention{MaxServerLogAgeDays, MaxServerLogSizeMB}, true},
		{"age zero", ServerLogRetention{0, 1024}, false},
		{"age too high", ServerLogRetention{3651, 1024}, false},
		{"size too low", ServerLogRetention{30, 15}, false},
		{"size too high", ServerLogRetention{30, 1048577}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.in.Validate()
			if tt.ok && err != nil {
				t.Fatalf("Validate() = %v, want nil", err)
			}
			if !tt.ok && !errors.Is(err, ErrValidation) {
				t.Fatalf("Validate() = %v, want ErrValidation", err)
			}
		})
	}
}

func TestParseServerLogRetention_Accepts(t *testing.T) {
	got, err := ParseServerLogRetention(json.RawMessage(`{"max_age_days":30,"max_size_mb":1024}`))
	if err != nil || got != (ServerLogRetention{30, 1024}) {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestParseServerLogRetention_Rejects(t *testing.T) {
	for _, raw := range []string{
		`{}`,
		`{"max_age_days":30}`,
		`{"max_size_mb":1024}`,
		`{"max_age_days":30,"max_size_mb":1024,"extra":1}`,
		`"x"`,
		`{"max_age_days":30.5,"max_size_mb":1024}`,
		`{"max_age_days":30,"max_size_mb":1024} {}`,
	} {
		if _, err := ParseServerLogRetention(json.RawMessage(raw)); !errors.Is(err, ErrValidation) {
			t.Errorf("%s: err = %v, want ErrValidation", raw, err)
		}
	}
}

func TestNewServerLogID_IsAV7StampedWithTheTime(t *testing.T) {
	at := time.Date(2026, 12, 13, 14, 5, 6, 789_000_000, time.FixedZone("x", 7200))
	id := NewServerLogID(at)
	if id.Version() != 7 || id.Variant() != uuid.RFC4122 {
		t.Errorf("id %s: version %d variant %v, want a v7 RFC 4122 UUID", id, id.Version(), id.Variant())
	}
	if got := ServerLogIDTime(id); !got.Equal(at.Truncate(time.Millisecond)) {
		t.Errorf("ServerLogIDTime = %s, want %s", got, at)
	}
	// Parses back the way Postgres hands it over.
	if back, err := uuid.Parse(id.String()); err != nil || back != id {
		t.Errorf("round trip: %v %v", back, err)
	}
}

func TestServerLogIDFloor_OrdersAgainstIDsAtKnownTimes(t *testing.T) {
	base := time.Date(2026, 12, 13, 14, 0, 0, 0, time.UTC)
	floor := ServerLogIDFloor(base)
	if floor.Version() != 7 {
		t.Errorf("floor %s is version %d", floor, floor.Version())
	}
	// An ID stamped at the floor's own millisecond, whatever its random bits,
	// is not below it; one stamped a millisecond earlier is below it.
	for i := 0; i < 200; i++ {
		if id := NewServerLogID(base); bytes.Compare(id[:], floor[:]) < 0 {
			t.Fatalf("id %s at the floor's time sorts below the floor %s", id, floor)
		}
		if id := NewServerLogID(base.Add(-time.Millisecond)); bytes.Compare(id[:], floor[:]) >= 0 {
			t.Fatalf("id %s a millisecond before the floor's time sorts at or above %s", id, floor)
		}
	}
	// The string form (what Postgres compares) orders the same way.
	later := ServerLogIDFloor(base.Add(time.Second))
	if !(floor.String() < later.String()) {
		t.Errorf("floor at +1s %s does not sort after %s", later, floor)
	}
}

func TestServerLogIDFloor_ExtremeTimesDoNotPanic(t *testing.T) {
	for name, at := range map[string]time.Time{
		"zero time":   {},
		"far past":    time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC),
		"epoch":       time.Unix(0, 0),
		"far future":  time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC),
		"year 300000": time.Date(300000, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		t.Run(name, func(t *testing.T) {
			floor := ServerLogIDFloor(at)
			if floor.Version() != 7 {
				t.Errorf("floor %s is version %d", floor, floor.Version())
			}
			_ = NewServerLogID(at)
		})
	}
	if got := ServerLogIDTime(ServerLogIDFloor(time.Time{})); !got.Equal(time.UnixMilli(0)) {
		t.Errorf("a time before 1970 reads back as %s, want the epoch", got)
	}
}
