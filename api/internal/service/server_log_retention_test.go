package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/aidan-bailey/weaver/internal/model"
)

var serverLogRetentionDefaults = model.ServerLogRetention{MaxAgeDays: 30, MaxSizeMB: 1024}

func saveServerLogRetention(repo *mockSystemSettingRepo, raw string) {
	repo.settings[model.SettingServerLogRetention] = &model.SystemSetting{Key: model.SettingServerLogRetention, Value: json.RawMessage(raw)}
}

func TestServerLogRetentionReader_DefaultsWhenNothingSaved(t *testing.T) {
	r := NewServerLogRetentionReader(newMockSystemSettingRepo(), serverLogRetentionDefaults, zerolog.Nop())
	got, err := r.Effective(context.Background())
	if err != nil || got != serverLogRetentionDefaults {
		t.Fatalf("Effective() = %+v, %v; want the defaults", got, err)
	}
}

func TestServerLogRetentionReader_SavedWins(t *testing.T) {
	repo := newMockSystemSettingRepo()
	saveServerLogRetention(repo, `{"max_age_days":7,"max_size_mb":64}`)
	r := NewServerLogRetentionReader(repo, serverLogRetentionDefaults, zerolog.Nop())
	got, err := r.Effective(context.Background())
	want := model.ServerLogRetention{MaxAgeDays: 7, MaxSizeMB: 64}
	if err != nil || got != want {
		t.Fatalf("Effective() = %+v, %v; want %+v", got, err, want)
	}
}

func TestServerLogRetentionReader_InvalidStoredValueReadsAsDefaults(t *testing.T) {
	for name, raw := range map[string]string{
		"age below the range":  `{"max_age_days":0,"max_size_mb":1024}`,
		"size below the range": `{"max_age_days":30,"max_size_mb":8}`,
		"a string":             `"on"`,
		"an empty object":      `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			repo := newMockSystemSettingRepo()
			saveServerLogRetention(repo, raw)
			var buf bytes.Buffer
			r := NewServerLogRetentionReader(repo, serverLogRetentionDefaults, zerolog.New(&buf))
			got, err := r.Effective(context.Background())
			if err != nil || got != serverLogRetentionDefaults {
				t.Fatalf("Effective() = %+v, %v; want the defaults and no error", got, err)
			}
			lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
			if len(lines) != 1 || !strings.Contains(lines[0], `"level":"warn"`) || !strings.Contains(lines[0], model.SettingServerLogRetention) {
				t.Fatalf("log = %q, want one warn line naming %s", buf.String(), model.SettingServerLogRetention)
			}
		})
	}
}

func TestServerLogRetentionReader_ReadErrorIsReturned(t *testing.T) {
	boom := errors.New("db down")
	r := NewServerLogRetentionReader(settingGetFails{newMockSystemSettingRepo(), boom}, serverLogRetentionDefaults, zerolog.Nop())
	got, err := r.Effective(context.Background())
	if !errors.Is(err, boom) || got != (model.ServerLogRetention{}) {
		t.Fatalf("Effective() = %+v, %v; want the zero value and an error wrapping the read error", got, err)
	}
}

// --- Trimmer ---

type fakeLogRow struct {
	loggedAt time.Time
	size     int64
}

// fakeTrimStore keeps rows in id order (oldest first), as the table does, and
// counts calls. A DeleteOldest call advances the clock by step.
type fakeTrimStore struct {
	rows  []fakeLogRow
	clock *trimClock
	step  time.Duration

	totalCalls, olderCalls, oldestCalls int
	limits                              []int
	lastMinBytes                        int64
	err                                 error // returned by every call when set
	// Each fails its one call when set.
	totalErr, olderErr, oldestErr error
}

type trimClock struct{ t time.Time }

func (c *trimClock) now() time.Time { return c.t }

func (s *fakeTrimStore) total() int64 {
	var n int64
	for _, r := range s.rows {
		n += r.size
	}
	return n
}

func (s *fakeTrimStore) TotalBytes(context.Context) (int64, error) {
	s.totalCalls++
	if s.totalErr != nil {
		return 0, s.totalErr
	}
	return s.total(), s.err
}

// DeleteOlderThan looks at the oldest limit rows only, as the repository does.
func (s *fakeTrimStore) DeleteOlderThan(_ context.Context, cutoff time.Time, limit int) (int, error) {
	s.olderCalls++
	s.limits = append(s.limits, limit)
	if s.err != nil || s.olderErr != nil {
		return 0, errors.Join(s.err, s.olderErr)
	}
	look := min(limit, len(s.rows))
	kept := make([]fakeLogRow, 0, len(s.rows))
	deleted := 0
	for i, r := range s.rows {
		if i < look && r.loggedAt.Before(cutoff) {
			deleted++
			continue
		}
		kept = append(kept, r)
	}
	s.rows = kept
	return deleted, nil
}

// DeleteOldest follows the repository's rule: at most limit rows, stopping with
// the row whose removal brings the freed size to minBytes. It records the
// largest minBytes asked for in lastMinBytes.
func (s *fakeTrimStore) DeleteOldest(_ context.Context, limit int, minBytes int64) (int, int64, error) {
	s.oldestCalls++
	s.limits = append(s.limits, limit)
	s.lastMinBytes = minBytes
	if s.err != nil || s.oldestErr != nil {
		return 0, 0, errors.Join(s.err, s.oldestErr)
	}
	n := 0
	var freed int64
	for n < len(s.rows) && n < limit && freed < minBytes {
		freed += s.rows[n].size
		n++
	}
	s.rows = s.rows[n:]
	s.clock.t = s.clock.t.Add(s.step)
	return n, freed, nil
}

const mb = int64(1) << 20

var trimEpoch = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

func newTrimmerFixture(rows []fakeLogRow, saved string) (*ServerLogTrimmer, *fakeTrimStore, *mockSystemSettingRepo) {
	repo := newMockSystemSettingRepo()
	if saved != "" {
		saveServerLogRetention(repo, saved)
	}
	clock := &trimClock{t: trimEpoch}
	store := &fakeTrimStore{rows: rows, clock: clock}
	reader := NewServerLogRetentionReader(repo, serverLogRetentionDefaults, zerolog.Nop())
	return NewServerLogTrimmer(store, reader, clock.now, ServerLogTrimBudget), store, repo
}

func daysAgo(d int) time.Time { return trimEpoch.Add(-time.Duration(d) * 24 * time.Hour) }

func TestServerLogTrimmer_DeletesPastAge(t *testing.T) {
	rows := []fakeLogRow{{daysAgo(40), 1}, {daysAgo(31), 1}, {daysAgo(29), 1}, {daysAgo(1), 1}}
	tr, store, _ := newTrimmerFixture(rows, `{"max_age_days":30,"max_size_mb":1024}`)
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if len(store.rows) != 2 || !store.rows[0].loggedAt.Equal(daysAgo(29)) {
		t.Fatalf("rows left = %+v, want the 29 and 1 day old ones", store.rows)
	}
}

func TestServerLogTrimmer_DeletesPastAgeInBatches(t *testing.T) {
	var rows []fakeLogRow
	for range 12000 {
		rows = append(rows, fakeLogRow{daysAgo(40), 1})
	}
	rows = append(rows, fakeLogRow{daysAgo(1), 1})
	tr, store, _ := newTrimmerFixture(rows, "")
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if len(store.rows) != 1 {
		t.Fatalf("rows left = %d, want 1", len(store.rows))
	}
	for _, l := range store.limits {
		if l != serverLogTrimBatch {
			t.Errorf("a call asked for %d rows, want %d", l, serverLogTrimBatch)
		}
	}
	if store.olderCalls != 3 {
		t.Errorf("DeleteOlderThan calls = %d, want 3 (5000, 5000, 2000)", store.olderCalls)
	}
}

// recentRows returns n rows of size bytes, logged a day ago, one second apart,
// oldest first.
func recentRows(n int, size int64) []fakeLogRow {
	rows := make([]fakeLogRow, n)
	for i := range rows {
		rows[i] = fakeLogRow{daysAgo(1).Add(time.Duration(i) * time.Second), size}
	}
	return rows
}

func TestServerLogTrimmer_DeletesOldestPastSize(t *testing.T) {
	rows := recentRows(20, mb)
	oldestKept := rows[4].loggedAt
	tr, store, _ := newTrimmerFixture(rows, `{"max_age_days":30,"max_size_mb":16}`)
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if len(store.rows) != 16 || !store.rows[0].loggedAt.Equal(oldestKept) {
		t.Fatalf("rows left = %d, first at %v; want the 4 oldest gone and 16 left", len(store.rows), store.rows[0].loggedAt)
	}
	if store.lastMinBytes != 4*mb {
		t.Errorf("DeleteOldest asked to free %d bytes, want the excess, %d", store.lastMinBytes, 4*mb)
	}
}

func TestServerLogTrimmer_UnderTheSizeLimitDeletesNothing(t *testing.T) {
	tr, store, _ := newTrimmerFixture(recentRows(8, mb), `{"max_age_days":30,"max_size_mb":16}`)
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if len(store.rows) != 8 || store.oldestCalls != 0 {
		t.Fatalf("rows left = %d after %d DeleteOldest calls; want all 8 and no call", len(store.rows), store.oldestCalls)
	}
}

func TestServerLogTrimmer_SlightlyOverTheLimitDeletesOnlyTheExcess(t *testing.T) {
	const rowSize = 4096
	rows := recentRows(16*1024*1024/rowSize+3, rowSize) // 3 rows (12 KB) over 16 MB
	tr, store, _ := newTrimmerFixture(rows, `{"max_age_days":30,"max_size_mb":16}`)
	want := len(rows) - 3
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if len(store.rows) != want || store.total() != 16*mb {
		t.Fatalf("rows left = %d (%d bytes), want %d (exactly 16 MB): only the excess goes", len(store.rows), store.total(), want)
	}
}

func TestServerLogTrimmer_AgeThenSize(t *testing.T) {
	rows := append([]fakeLogRow{{daysAgo(40), mb}, {daysAgo(35), mb}}, recentRows(20, mb)...)
	tr, store, _ := newTrimmerFixture(rows, `{"max_age_days":30,"max_size_mb":16}`)
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	// The two old rows leave by age; the 20 MB left shed their 4 oldest by size.
	if len(store.rows) != 16 || store.total() != 16*mb {
		t.Fatalf("rows left = %d (%d bytes), want 16 rows of 1 MB", len(store.rows), store.total())
	}
	for _, r := range store.rows {
		if r.loggedAt.Before(daysAgo(30)) {
			t.Fatalf("a row past the age limit is left: %v", r.loggedAt)
		}
	}
	if store.olderCalls == 0 || store.oldestCalls == 0 {
		t.Errorf("calls: older %d, oldest %d; want both passes to run", store.olderCalls, store.oldestCalls)
	}
}

func TestServerLogTrimmer_ReadsSettingEveryRun(t *testing.T) {
	tr, store, repo := newTrimmerFixture(recentRows(20, mb), `{"max_age_days":30,"max_size_mb":1024}`)
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("first Trim: %v", err)
	}
	if len(store.rows) != 20 {
		t.Fatalf("rows left after the first run = %d, want 20 (under the limit)", len(store.rows))
	}
	saveServerLogRetention(repo, `{"max_age_days":30,"max_size_mb":16}`)
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("second Trim: %v", err)
	}
	if len(store.rows) != 16 {
		t.Fatalf("rows left after the second run = %d, want 16", len(store.rows))
	}
}

// A limit lowered far below the stored size must not become one huge delete or
// a run that holds the scheduler: each run deletes at most one budget's worth
// in batches and returns, and the next run carries on.
func TestServerLogTrimmer_StopsAtBudgetAndResumes(t *testing.T) {
	const rowSize = 5243 // 20,000 rows are about 100 MB
	var rows []fakeLogRow
	for range 20000 {
		rows = append(rows, fakeLogRow{daysAgo(1), rowSize})
	}
	tr, store, _ := newTrimmerFixture(rows, `{"max_age_days":30,"max_size_mb":16}`)
	store.step = 15 * time.Second

	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("first Trim: %v", err)
	}
	if store.oldestCalls != 2 {
		t.Fatalf("DeleteOldest calls in the first run = %d, want 2", store.oldestCalls)
	}
	if store.total() <= 16*mb {
		t.Fatalf("store is already under the limit after the first run (%d bytes); the budget did not bind", store.total())
	}

	for run := 2; store.total() > 16*mb; run++ {
		if run > 10 {
			t.Fatalf("still %d bytes after %d runs", store.total(), run-1)
		}
		if err := tr.Trim(context.Background()); err != nil {
			t.Fatalf("Trim #%d: %v", run, err)
		}
	}
	for _, l := range store.limits {
		if l > serverLogTrimBatch {
			t.Errorf("a call asked for %d rows, want at most %d", l, serverLogTrimBatch)
		}
	}
}

func TestServerLogTrimmer_StopsWhenContextEnds(t *testing.T) {
	var rows []fakeLogRow
	for range 20000 {
		rows = append(rows, fakeLogRow{daysAgo(1), 5243})
	}
	tr, store, _ := newTrimmerFixture(rows, `{"max_age_days":30,"max_size_mb":16}`)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := tr.Trim(ctx); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if store.oldestCalls != 0 || len(store.rows) != 20000 {
		t.Fatalf("a cancelled context still deleted: %d calls, %d rows left", store.oldestCalls, len(store.rows))
	}
}

func TestServerLogTrimmer_NothingToDelete(t *testing.T) {
	tr, store, _ := newTrimmerFixture(nil, "")
	if err := tr.Trim(context.Background()); err != nil {
		t.Fatalf("Trim: %v", err)
	}
	if store.olderCalls != 1 || store.totalCalls != 1 || store.oldestCalls != 0 {
		t.Fatalf("calls: older %d, total %d, oldest %d; want 1, 1, 0", store.olderCalls, store.totalCalls, store.oldestCalls)
	}
}

func TestServerLogTrimmer_UnreadableSettingDeletesNothing(t *testing.T) {
	boom := errors.New("db down")
	clock := &trimClock{t: trimEpoch}
	store := &fakeTrimStore{rows: []fakeLogRow{{daysAgo(100), mb}}, clock: clock}
	reader := NewServerLogRetentionReader(settingGetFails{newMockSystemSettingRepo(), boom}, serverLogRetentionDefaults, zerolog.Nop())
	err := NewServerLogTrimmer(store, reader, clock.now, ServerLogTrimBudget).Trim(context.Background())
	if !errors.Is(err, boom) {
		t.Fatalf("Trim error = %v, want one wrapping the read error", err)
	}
	if store.olderCalls+store.oldestCalls+store.totalCalls != 0 || len(store.rows) != 1 {
		t.Fatalf("Trim touched the store without limits: %+v", store)
	}
}

func TestServerLogTrimmer_StoreErrorIsReturned(t *testing.T) {
	boom := errors.New("db down")
	tr, store, _ := newTrimmerFixture([]fakeLogRow{{daysAgo(100), mb}}, "")
	store.err = boom
	if err := tr.Trim(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Trim error = %v, want one wrapping the store error", err)
	}
}

// A failed run carries the server_log_trim_failed key for its entry, whichever
// call failed, and keeps the cause.
func TestServerLogTrimmer_FailureIsKeyed(t *testing.T) {
	boom := errors.New("db down")
	over := `{"max_age_days":30,"max_size_mb":16}` // twenty recent 1 MB rows are over it
	for _, tc := range []struct {
		name string
		fail func(*fakeTrimStore)
	}{
		{"deleting by age", func(s *fakeTrimStore) { s.olderErr = boom }},
		{"measuring the log", func(s *fakeTrimStore) { s.totalErr = boom }},
		{"deleting by size", func(s *fakeTrimStore) { s.oldestErr = boom }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, store, _ := newTrimmerFixture(recentRows(20, mb), over)
			tc.fail(store)
			assertTrimFailure(t, tr.Trim(context.Background()), boom)
		})
	}
	t.Run("reading the setting", func(t *testing.T) {
		clock := &trimClock{t: trimEpoch}
		reader := NewServerLogRetentionReader(settingGetFails{newMockSystemSettingRepo(), boom}, serverLogRetentionDefaults, zerolog.Nop())
		tr := NewServerLogTrimmer(&fakeTrimStore{clock: clock}, reader, clock.now, ServerLogTrimBudget)
		assertTrimFailure(t, tr.Trim(context.Background()), boom)
	})
}

func assertTrimFailure(t *testing.T, err, cause error) {
	t.Helper()
	if key, _ := model.ErrorKey(err); key != "server_log_trim_failed" {
		t.Errorf("Trim error = %v with key %q, want key server_log_trim_failed", err, key)
	}
	if !errors.Is(err, cause) {
		t.Errorf("Trim error = %v, want one wrapping %v", err, cause)
	}
}
