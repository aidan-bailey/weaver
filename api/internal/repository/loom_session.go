package repository

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/aidan-bailey/weaver/internal/model"
)

// LoomSessionRepository persists loom agent sessions (loom_sessions).
type LoomSessionRepository struct {
	db *sql.DB
}

// NewLoomSessionRepository creates a LoomSessionRepository.
func NewLoomSessionRepository(db *sql.DB) *LoomSessionRepository {
	return &LoomSessionRepository{db: db}
}

const loomSessionColumns = `id, work_item_id, source_repository_id, loom_workspace, loom_session_id, title, model, effort,
	started_by, api_key_id, status, session_group, verdict, wait_reason, status_since, status_label, synced_at, sync_error, ended_at,
	close_requested_at, close_requested_by, close_step, close_error, close_skip_jobs,
	close_wrap_up_sent_at, close_wrap_up_since, close_skip_wrap_up,
	close_prompt, close_prompt_sent_at, close_prompt_since, archive_zip_key, archive_zip_bytes, archived_at,
	queued_start_id, pending_key_ids, usage, branch, merged_at, merge_commit,
	head_commit, ahead, ahead_head, pr_number, pr_url,
	landed_base, landed_head, landed_at, pushed_at, pushed_head,
	loom_push_head, loom_push_at, loom_push_error, loom_push_error_at, agent_id, created_at, updated_at`

type loomSessionScanner interface {
	Scan(dest ...any) error
}

// decodeUsage reads a stored usage column: nil for SQL NULL and for a JSON null (which an
// older SetUsage(nil) wrote), so a session with no figures never reads back as a zero cost.
func decodeUsage(raw []byte) (*model.LoomSessionUsage, error) {
	if raw == nil || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	u := &model.LoomSessionUsage{}
	if err := json.Unmarshal(raw, u); err != nil {
		return nil, fmt.Errorf("decoding loom session usage: %w", err)
	}
	return u, nil
}

// nullInt is n as an *int, nil for SQL NULL.
func nullInt(n sql.NullInt64) *int {
	if !n.Valid {
		return nil
	}
	v := int(n.Int64)
	return &v
}

func scanLoomSession(s loomSessionScanner, r *model.LoomSession) error {
	var srcRepo, startedBy, keyID, closeBy, queuedStart uuid.NullUUID
	var loomID, zipBytes sql.NullInt64
	var branch, mergeCommit sql.NullString
	var launchModel, launchEffort, group, verdict, wait, since, statusLabel, syncErr, closeStep, closeErr, wrapSince, promptText, promptSince, zipKey sql.NullString
	var synced, ended, closeAt, wrapSent, promptSent, archived, mergedAt sql.NullTime
	var pendingKeys []uuid.UUID
	var usage []byte
	var headCommit, aheadHead, prURL, landedBase, landedHead, pushedHead, loomPushHead, loomPushErr sql.NullString
	var ahead, prNumber sql.NullInt64
	var landedAt, pushedAt, loomPushAt, loomPushErrAt sql.NullTime
	var agentID uuid.NullUUID
	if err := s.Scan(&r.ID, &r.WorkItemID, &srcRepo, &r.LoomWorkspace, &loomID, &r.Title, &launchModel, &launchEffort,
		&startedBy, &keyID, &r.Status, &group, &verdict, &wait, &since, &statusLabel, &synced, &syncErr, &ended,
		&closeAt, &closeBy, &closeStep, &closeErr, &r.CloseSkipJobs, &wrapSent, &wrapSince, &r.CloseSkipWrapUp,
		&promptText, &promptSent, &promptSince, &zipKey, &zipBytes, &archived,
		&queuedStart, pq.Array(&pendingKeys), &usage, &branch, &mergedAt, &mergeCommit,
		&headCommit, &ahead, &aheadHead, &prNumber, &prURL, &landedBase, &landedHead, &landedAt, &pushedAt, &pushedHead,
		&loomPushHead, &loomPushAt, &loomPushErr, &loomPushErrAt, &agentID,
		&r.CreatedAt, &r.UpdatedAt); err != nil {
		return err
	}
	r.HeadCommit = nullStringToPtr(headCommit)
	r.Ahead = nullInt(ahead)
	r.AheadHead = nullStringToPtr(aheadHead)
	r.PRNumber = nullInt(prNumber)
	r.PRURL = nullStringToPtr(prURL)
	r.LandedBase = nullStringToPtr(landedBase)
	r.LandedHead = nullStringToPtr(landedHead)
	r.PushedHead = nullStringToPtr(pushedHead)
	r.LoomPushHead = nullStringToPtr(loomPushHead)
	r.LoomPushAt = nullTimeUTC(loomPushAt)
	r.LoomPushError = nullStringToPtr(loomPushErr)
	r.LoomPushErrorAt = nullTimeUTC(loomPushErrAt)
	if landedAt.Valid {
		t := landedAt.Time.UTC()
		r.LandedAt = &t
	}
	if pushedAt.Valid {
		t := pushedAt.Time.UTC()
		r.PushedAt = &t
	}
	if srcRepo.Valid {
		r.SourceRepositoryID = &srcRepo.UUID
	}
	if startedBy.Valid {
		r.StartedBy = &startedBy.UUID
	}
	if keyID.Valid {
		r.APIKeyID = &keyID.UUID
	}
	if loomID.Valid {
		r.LoomSessionID = &loomID.Int64
	}
	r.Model = nullStringToPtr(launchModel)
	r.Effort = nullStringToPtr(launchEffort)
	r.SessionGroup = nullStringToPtr(group)
	r.Verdict = nullStringToPtr(verdict)
	r.WaitReason = nullStringToPtr(wait)
	r.StatusSince = nullStringToPtr(since)
	r.StatusLabel = nullStringToPtr(statusLabel)
	r.SyncError = nullStringToPtr(syncErr)
	if synced.Valid {
		t := synced.Time.UTC()
		r.SyncedAt = &t
	}
	if ended.Valid {
		t := ended.Time.UTC()
		r.EndedAt = &t
	}
	if closeAt.Valid {
		t := closeAt.Time.UTC()
		r.CloseRequestedAt = &t
	}
	if wrapSent.Valid {
		t := wrapSent.Time.UTC()
		r.CloseWrapUpSentAt = &t
	}
	r.CloseWrapUpSince = nullStringToPtr(wrapSince)
	r.ClosePrompt = nullStringToPtr(promptText)
	if promptSent.Valid {
		t := promptSent.Time.UTC()
		r.ClosePromptSentAt = &t
	}
	r.ClosePromptSince = nullStringToPtr(promptSince)
	if closeBy.Valid {
		r.CloseRequestedBy = &closeBy.UUID
	}
	r.CloseStep = nullStringToPtr(closeStep)
	r.CloseError = nullStringToPtr(closeErr)
	r.ArchiveZipKey = nullStringToPtr(zipKey)
	if zipBytes.Valid {
		r.ArchiveZipBytes = &zipBytes.Int64
	}
	u, err := decodeUsage(usage)
	if err != nil {
		return err
	}
	r.Usage = u
	r.Branch = nullStringToPtr(branch)
	r.MergeCommit = nullStringToPtr(mergeCommit)
	if mergedAt.Valid {
		t := mergedAt.Time.UTC()
		r.MergedAt = &t
	}
	if archived.Valid {
		t := archived.Time.UTC()
		r.ArchivedAt = &t
	}
	if queuedStart.Valid {
		r.QueuedStartID = &queuedStart.UUID
	}
	r.PendingKeyIDs = pendingKeys
	if agentID.Valid {
		r.AgentID = &agentID.UUID
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return nil
}

// createLoomSessionQuery inserts a session row as Start records it, with the
// model and effort the start asked loom for.
const createLoomSessionQuery = `INSERT INTO loom_sessions
	(id, work_item_id, source_repository_id, loom_workspace, title, started_by, status, model, effort, env_names,
		queued_start_id, agent_id)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	RETURNING created_at, updated_at`

// Create inserts s. It returns model.ErrConflict when the work item already
// has an active session (the loom_sessions_active index).
func (r *LoomSessionRepository) Create(ctx context.Context, s *model.LoomSession) error {
	envNames := s.EnvNames
	if envNames == nil {
		envNames = []string{}
	}
	err := r.db.QueryRowContext(ctx, createLoomSessionQuery,
		s.ID, s.WorkItemID, s.SourceRepositoryID, s.LoomWorkspace, s.Title, s.StartedBy, s.Status, s.Model, s.Effort, pq.Array(envNames), s.QueuedStartID, s.AgentID,
	).Scan(&s.CreatedAt, &s.UpdatedAt)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" && pqErr.Constraint == "loom_sessions_active" {
			return model.ErrConflict
		}
		return fmt.Errorf("inserting loom session: %w", err)
	}
	s.CreatedAt = s.CreatedAt.UTC()
	s.UpdatedAt = s.UpdatedAt.UTC()
	return nil
}

func (r *LoomSessionRepository) exec(ctx context.Context, what, query string, args ...any) error {
	if _, err := r.db.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// SetAPIKey records the minted agent key.
func (r *LoomSessionRepository) SetAPIKey(ctx context.Context, id, keyID uuid.UUID) error {
	return r.exec(ctx, "recording loom session key",
		`UPDATE loom_sessions SET api_key_id = $2, updated_at = now() WHERE id = $1`, id, keyID)
}

// setUsageQuery writes the session's usage as JSONB, to an active row only: an
// ended row's figures are the final ones. It keeps a newer stored block: $3 is
// the new block's at (NULL when it has none a time can be read from, which
// stores unconditionally), and a stored block with no readable at is replaced.
// SetUsage stores every at in UTC, which Postgres always casts, or as ""; the
// CASE keeps Postgres from casting a stored at an older build wrote that it
// cannot read (a cast of one fails the whole write): one that is not an RFC
// 3339 time of years 1 to 9999 with an offset Postgres takes (up to 15:59),
// or names a day its month lacks.
const setUsageQuery = `UPDATE loom_sessions SET usage = $2::jsonb, updated_at = now()
	WHERE id = $1 AND ended_at IS NULL
	AND CASE
		WHEN $3::timestamptz IS NULL THEN true
		WHEN usage IS NULL OR coalesce(usage->>'at', '') = '' THEN true
		WHEN usage->>'at' !~ '^(000[1-9]|00[1-9]\d|0[1-9]\d\d|[1-9]\d{3})-(0[1-9]|1[0-2])-(0[1-9]|[12]\d|3[01])T([01]\d|2[0-3]):[0-5]\d:[0-5]\d(\.\d+)?(Z|[+-](0\d|1[0-5]):[0-5]\d)$' THEN true
		WHEN substr(usage->>'at', 9, 2)::int > extract(day FROM make_date(substr(usage->>'at', 1, 4)::int, substr(usage->>'at', 6, 2)::int, 1) + interval '1 month - 1 day') THEN true
		ELSE (usage->>'at')::timestamptz <= $3::timestamptz
	END`

// SetUsage stores what loom last reported the session as having used. An ended
// row is left alone, a nil u does nothing (it would store a JSON null, which
// reads back as no figures at all), and a block older than the stored one is
// dropped, so a live read that lands after the close machine's cannot
// replace its final figures.
func (r *LoomSessionRepository) SetUsage(ctx context.Context, id uuid.UUID, u *model.LoomSessionUsage) error {
	if u == nil {
		return nil
	}
	stored, at := usageForStore(u)
	b, err := json.Marshal(stored)
	if err != nil {
		return fmt.Errorf("encoding loom session usage: %w", err)
	}
	return r.exec(ctx, "storing loom session usage", setUsageQuery, id, string(b), at)
}

// usageForStore is the block as SetUsage stores it and the at setUsageQuery
// compares, so no at reaches Postgres that it could fail to cast: an at Go
// reads as an RFC 3339 time of years 1 to 9999 in UTC is stored and compared
// in UTC (Postgres refuses an offset past 15:59 that Go takes); any other is
// stored as "", which the next block replaces, and compared as none.
func usageForStore(u *model.LoomSessionUsage) (model.LoomSessionUsage, *time.Time) {
	stored := *u
	stored.At = ""
	t, err := time.Parse(time.RFC3339, u.At)
	if err != nil {
		return stored, nil
	}
	utc := t.UTC()
	if utc.Year() < 1 || utc.Year() > 9999 {
		return stored, nil
	}
	stored.At = utc.Format(time.RFC3339Nano)
	return stored, &utc
}

// setBranchQuery keeps the first branch stored: a row that has one is left alone.
const setBranchQuery = `UPDATE loom_sessions SET branch = $2, updated_at = now()
	WHERE id = $1 AND branch IS NULL`

// SetBranch stores the session's branch unless it already has one.
func (r *LoomSessionRepository) SetBranch(ctx context.Context, id uuid.UUID, branch string) error {
	return r.exec(ctx, "storing loom session branch", setBranchQuery, id, branch)
}

const pendingMergesQuery = `SELECT ls.id, ls.source_repository_id, ls.branch, ls.created_at
	FROM loom_sessions ls
	JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.branch IS NOT NULL AND ls.merged_at IS NULL AND (ls.ended_at IS NULL OR ls.ended_at > $1)
	ORDER BY ls.source_repository_id, ls.created_at, ls.id`

// PendingMerges lists the sessions whose branch has not been found merged, grouped by
// repository and oldest first within it: those with a branch and a live repository that
// are still running or ended after endedAfter.
func (r *LoomSessionRepository) PendingMerges(ctx context.Context, endedAfter time.Time) ([]model.PendingMerge, error) {
	rows, err := r.db.QueryContext(ctx, pendingMergesQuery, endedAfter.UTC())
	if err != nil {
		return nil, fmt.Errorf("listing loom sessions pending a merge: %w", err)
	}
	defer rows.Close()
	var out []model.PendingMerge
	for rows.Next() {
		var p model.PendingMerge
		if err := rows.Scan(&p.SessionID, &p.RepositoryID, &p.Branch, &p.StartedAt); err != nil {
			return nil, fmt.Errorf("scanning loom session pending a merge: %w", err)
		}
		p.StartedAt = p.StartedAt.UTC()
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing loom sessions pending a merge: %w", err)
	}
	return out, nil
}

const setMergedQuery = `UPDATE loom_sessions SET merged_at = $2, merge_commit = $3, updated_at = now()
	WHERE id = $1 AND merged_at IS NULL`

// SetMerged records the commit that merged the session's branch, unless one is already recorded.
func (r *LoomSessionRepository) SetMerged(ctx context.Context, id uuid.UUID, at time.Time, commit string) error {
	return r.exec(ctx, "storing loom session merge", setMergedQuery, id, at.UTC(), commit)
}

// pushHeadSettle is how long after a push a read of loom's session must be stored before
// its head is taken as the head the push sent: loom's 3 s tick plus a margin. It is
// measured from when Weaver stores the read (SetWhereabouts' at), not from when loom
// answered it, so a read whose HTTP call straddles the push and takes over 4 s could still
// record the old head. That errs toward "later commits weren't pushed", never toward a false
// "pushed".
const pushHeadSettle = 4 * time.Second

// setWhereaboutsQuery stores what one read of loom's session said about where its work is,
// to an active row only. Each value keeps what is stored when the read lacks it ("", or a
// NULL parameter). ahead_head is the head the count was made at, so a count read without a
// head is unusable.
// pushed_head is set once after a push, from the first read whose head came at least
// pushHeadSettle after it ($6 is that read's time less the settle). The loom_push_* columns are
// loom's push block ($7 head, $8 at, $9 error, $10 error_at): a head replaces the stored head and
// its time, an error replaces the stored error and its time, a head with no error clears a
// stored error (loom empties it once a push succeeds), and an empty block keeps everything. The
// branch is not written here: SetBranch stores it once.
const setWhereaboutsQuery = `UPDATE loom_sessions SET
		head_commit = COALESCE(NULLIF($2::text, ''), head_commit),
		ahead       = CASE WHEN $3::integer IS NULL THEN ahead ELSE $3::integer END,
		ahead_head  = CASE WHEN $3::integer IS NULL THEN ahead_head ELSE NULLIF($2::text, '') END,
		pr_number   = CASE WHEN $4::integer IS NULL THEN pr_number ELSE $4::integer END,
		pr_url      = CASE WHEN $4::integer IS NULL THEN pr_url ELSE NULLIF($5::text, '') END,
		pushed_head = CASE WHEN pushed_at IS NOT NULL AND pushed_head IS NULL AND $2::text <> ''
		                        AND pushed_at <= $6::timestamptz
		                   THEN $2::text ELSE pushed_head END,
		loom_push_head     = COALESCE(NULLIF($7::text, ''), loom_push_head),
		loom_push_at       = CASE WHEN $7::text <> '' THEN $8::timestamptz ELSE loom_push_at END,
		loom_push_error    = CASE WHEN $9::text <> '' THEN $9::text WHEN $7::text <> '' THEN NULL ELSE loom_push_error END,
		loom_push_error_at = CASE WHEN $9::text <> '' THEN $10::timestamptz WHEN $7::text <> '' THEN NULL ELSE loom_push_error_at END,
		updated_at  = now()
	WHERE id = $1 AND ended_at IS NULL
	RETURNING head_commit, ahead, ahead_head, pr_number, pr_url, pushed_head,
		loom_push_head, loom_push_at, loom_push_error, loom_push_error_at`

// SetWhereabouts stores what a read of loom's session, taken at `at`, said about where its
// work is (see setWhereaboutsQuery) and returns the row's values after it. It returns nil,
// nil when the row is absent or ended.
func (r *LoomSessionRepository) SetWhereabouts(ctx context.Context, id uuid.UUID, b model.LoomWhereaboutsRead, at time.Time) (*model.LoomSessionWhereabouts, error) {
	var ahead, prNumber any
	if b.Ahead != nil {
		ahead = *b.Ahead
	}
	var prURL string
	if b.PR != nil {
		prNumber, prURL = b.PR.Number, b.PR.URL
	}
	var pushHead, pushErr string
	var pushAt, pushErrAt any
	if p := b.Push; p != nil {
		pushHead, pushErr = p.Head, p.Error
		if p.At != nil {
			pushAt = p.At.UTC()
		}
		if p.ErrorAt != nil {
			pushErrAt = p.ErrorAt.UTC()
		}
	}
	var head, aheadHead, url, pushedHead, loomPushHead, loomPushErr sql.NullString
	var aheadN, prN sql.NullInt64
	var loomPushAt, loomPushErrAt sql.NullTime
	err := r.db.QueryRowContext(ctx, setWhereaboutsQuery, id, b.Head, ahead, prNumber, prURL, at.Add(-pushHeadSettle).UTC(),
		pushHead, pushAt, pushErr, pushErrAt).
		Scan(&head, &aheadN, &aheadHead, &prN, &url, &pushedHead, &loomPushHead, &loomPushAt, &loomPushErr, &loomPushErrAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("storing loom session whereabouts: %w", err)
	}
	return &model.LoomSessionWhereabouts{
		HeadCommit: nullStringToPtr(head), Ahead: nullInt(aheadN), AheadHead: nullStringToPtr(aheadHead),
		PRNumber: nullInt(prN), PRURL: nullStringToPtr(url),
		PushedHead:   nullStringToPtr(pushedHead),
		LoomPushHead: nullStringToPtr(loomPushHead), LoomPushAt: nullTimeUTC(loomPushAt),
		LoomPushError: nullStringToPtr(loomPushErr), LoomPushErrorAt: nullTimeUTC(loomPushErrAt),
	}, nil
}

// setLandedQuery records a land, replacing an earlier one, on an active row only.
const setLandedQuery = `UPDATE loom_sessions
	SET landed_base = $2, landed_head = $3, landed_at = $4, updated_at = now()
	WHERE id = $1 AND ended_at IS NULL`

// SetLanded records that the session's branch was landed onto base at head, at `at`. An
// ended row is left alone.
func (r *LoomSessionRepository) SetLanded(ctx context.Context, id uuid.UUID, base, head string, at time.Time) error {
	return r.exec(ctx, "recording loom session land", setLandedQuery, id, base, head, at.UTC())
}

// setPushedQuery records a push on an active row and forgets the head of an earlier push,
// which the next settled read sets again.
const setPushedQuery = `UPDATE loom_sessions
	SET pushed_at = $2, pushed_head = NULL, updated_at = now()
	WHERE id = $1 AND ended_at IS NULL`

// SetPushed records that the session's branch was pushed at `at`. An ended row is left alone.
func (r *LoomSessionRepository) SetPushed(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "recording loom session push", setPushedQuery, id, at.UTC())
}

// SetLoomSessionID records loom's ID for the session.
func (r *LoomSessionRepository) SetLoomSessionID(ctx context.Context, id uuid.UUID, loomID int64) error {
	return r.exec(ctx, "recording loom session id",
		`UPDATE loom_sessions SET loom_session_id = $2, updated_at = now() WHERE id = $1`, id, loomID)
}

// updateLoomSessionStateQuery stores loom's state and maintains the wait columns. `$6` is loom's
// since as loom wrote it, stored as text in status_since; `$7` is when it was read; `$8` is the
// same since parsed (NULL when none or unparseable, parseLoomSince); `$9` is loom's label, an
// empty one stored as NULL so a loom that sends none leaves nothing stale. A session "waits" by the
// Feed's predicate on group and verdict (needs_you, or your_turn with verdict done). Every
// right-hand side reads the row as it was before the statement, under its row lock, so two
// callers storing the same change agree: the first starts the wait, the second leaves it
// unchanged. A new wait starts at the later of `$8` and the row's previous synced_at, or at `$7`
// when loom sent none. The start is deliberately not capped at `$7`: a since slightly ahead of
// this host's clock must still compare equal to itself at the next store, or `$8 > wait_since`
// would read one wait as two and clear its mark.
//
// The waits predicate appears three times in this repository: twice here, once for each
// column, and in loomSessionWaitsSQL. They change together. Every bare parameter inside a CASE
// carries a cast, for Postgres cannot infer its type there (TestUpdateLoomSessionStateQuery_Shape).
const updateLoomSessionStateQuery = `UPDATE loom_sessions
	SET status = $2, session_group = NULLIF($3, ''), verdict = NULLIF($4, ''), wait_reason = NULLIF($5, ''),
	    status_since = NULLIF($6, ''), status_label = NULLIF($9, ''), synced_at = $7, sync_error = NULL, updated_at = now(),
	    wait_since = CASE
	        WHEN NOT ($3 = 'needs_you' OR ($3 = 'your_turn' AND $4 = 'done')) THEN NULL
	        WHEN wait_since IS NULL
	          OR NOT COALESCE(session_group = 'needs_you' OR (session_group = 'your_turn' AND verdict = 'done'), false)
	          OR $8::timestamptz > wait_since
	        THEN CASE WHEN $8::timestamptz IS NULL THEN $7::timestamptz
	                  ELSE GREATEST($8::timestamptz, synced_at) END
	        ELSE wait_since END,
	    wait_notified_at = CASE
	        WHEN NOT ($3 = 'needs_you' OR ($3 = 'your_turn' AND $4 = 'done')) THEN NULL
	        WHEN wait_since IS NULL
	          OR NOT COALESCE(session_group = 'needs_you' OR (session_group = 'your_turn' AND verdict = 'done'), false)
	          OR $8::timestamptz > wait_since
	        THEN NULL
	        ELSE wait_notified_at END
	WHERE id = $1 AND ended_at IS NULL`

// parseLoomSince reads loom's since (RFC 3339, fractional seconds and offsets included) as a
// time in UTC, or nil when it is blank or does not parse.
func parseLoomSince(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

// UpdateState stores loom's state as read at `at` (its since and label as loom wrote them), clears
// sync_error and records when the current wait began (loom's since is its own start of it). An
// ended row is left alone.
func (r *LoomSessionRepository) UpdateState(ctx context.Context, id uuid.UUID, st model.LoomSessionState, at time.Time) error {
	var since any // SQL NULL when loom sent no since, or one that does not parse
	if t := parseLoomSince(st.Since); t != nil {
		since = *t
	}
	return r.exec(ctx, "updating loom session state", updateLoomSessionStateQuery,
		id, st.Status, st.Group, st.Verdict, st.WaitReason, st.Since, at.UTC(), since, st.Label)
}

// SetSyncError records why loom could not be read at `at`.
func (r *LoomSessionRepository) SetSyncError(ctx context.Context, id uuid.UUID, key string, at time.Time) error {
	return r.exec(ctx, "recording loom session sync error",
		`UPDATE loom_sessions SET sync_error = $2, synced_at = $3, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`, id, key, at.UTC())
}

// End marks the session ended at `at`, forgets its key and its pending keys. Ending an ended
// row changes nothing.
func (r *LoomSessionRepository) End(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "ending loom session",
		`UPDATE loom_sessions SET ended_at = $2, api_key_id = NULL, pending_key_ids = '{}', updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`, id, at.UTC())
}

// RequestClose marks the session as closing from `at`, starting at the
// wrapping_up step with no error and the skip-jobs flag cleared. The
// skip-wrap-up flag is written from `skipWrapUp` in the same statement, so a
// close that skips the wrap-up is never seen waiting for it. A wrap-up message
// sent by an earlier close request stays recorded, so a retried close never
// asks the agent twice. `prompt` is the close's final prompt (nil for a
// person's Close): it is stored as given, and a non-nil one clears what an
// earlier close sent, so it is always sent. A nil prompt keeps the earlier sent
// time and since. It returns model.ErrNotFound when the row is absent or
// already ended.
func (r *LoomSessionRepository) RequestClose(ctx context.Context, id, by uuid.UUID, at time.Time, prompt *string, skipWrapUp bool) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE loom_sessions
		 SET close_requested_at = $2, close_requested_by = $3, close_step = $4, close_error = NULL,
		     close_skip_jobs = false, close_skip_wrap_up = $7,
		     close_prompt = $5,
		     close_prompt_sent_at = CASE WHEN $6 THEN NULL ELSE close_prompt_sent_at END,
		     close_prompt_since = CASE WHEN $6 THEN NULL ELSE close_prompt_since END,
		     updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`,
		id, at.UTC(), by, model.LoomCloseStepWrappingUp, prompt, prompt != nil, skipWrapUp)
	if err != nil {
		return fmt.Errorf("requesting loom session close: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("requesting loom session close: %w", err)
	}
	if n == 0 {
		return model.ErrNotFound
	}
	return nil
}

// The close-state writers below change nothing, and report no error, on a row
// that has ended (or, except FailClose, is no longer closing): the caller read
// the row earlier, and a close that ended or failed meanwhile must stay so.

// SetCloseStep moves a closing session to `step` and clears close_error.
func (r *LoomSessionRepository) SetCloseStep(ctx context.Context, id uuid.UUID, step string, at time.Time) error {
	return r.exec(ctx, "setting loom session close step",
		`UPDATE loom_sessions SET close_step = $2, close_error = NULL, updated_at = $3
		 WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL`,
		id, step, at.UTC())
}

// SetCloseError records the error key of a failed close attempt at `at`.
func (r *LoomSessionRepository) SetCloseError(ctx context.Context, id uuid.UUID, key string, at time.Time) error {
	return r.exec(ctx, "recording loom session close error",
		`UPDATE loom_sessions SET close_error = $2, updated_at = $3
		 WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL`, id, key, at.UTC())
}

// SetWrapUpSent records that the wrap-up message was sent at `sentAt`, with
// loom's `since` read just before it (empty stores NULL).
func (r *LoomSessionRepository) SetWrapUpSent(ctx context.Context, id uuid.UUID, sentAt time.Time, since string, at time.Time) error {
	return r.exec(ctx, "recording loom session wrap-up sent",
		`UPDATE loom_sessions SET close_wrap_up_sent_at = $2, close_wrap_up_since = NULLIF($3, ''), updated_at = $4
		 WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL`,
		id, sentAt.UTC(), since, at.UTC())
}

// SetClosePromptSent records that the close's final prompt was sent at
// `sentAt`, with loom's `since` read just before it (empty stores NULL).
func (r *LoomSessionRepository) SetClosePromptSent(ctx context.Context, id uuid.UUID, sentAt time.Time, since string, at time.Time) error {
	return r.exec(ctx, "recording loom session final prompt sent",
		`UPDATE loom_sessions SET close_prompt_sent_at = $2, close_prompt_since = NULLIF($3, ''), updated_at = $4
		 WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL`,
		id, sentAt.UTC(), since, at.UTC())
}

// SetCloseSkipWrapUp makes the wrapping_up step stop waiting ("Skip wrap-up").
func (r *LoomSessionRepository) SetCloseSkipWrapUp(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "setting loom session close skip-wrap-up",
		`UPDATE loom_sessions SET close_skip_wrap_up = true, updated_at = $2
		 WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL`, id, at.UTC())
}

// SetCloseSkipJobs makes the waiting_jobs step stop waiting ("Copy now").
func (r *LoomSessionRepository) SetCloseSkipJobs(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "setting loom session close skip-jobs",
		`UPDATE loom_sessions SET close_skip_jobs = true, updated_at = $2
		 WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL`, id, at.UTC())
}

// failCloseQuery fails the close and, in the same statement, the queued start
// waiting on the session (ADEVT-746): a start queued behind a close that can
// never finish would otherwise wait forever.
const failCloseQuery = `WITH failed AS (
		UPDATE loom_sessions
		SET close_step = $2, close_error = $3, close_requested_at = NULL, updated_at = $4
		WHERE id = $1 AND ended_at IS NULL
		RETURNING id)
	UPDATE agent_session_queued_starts q
	SET state = 'failed', error = 'queued_start_close_failed', failed_at = $4, updated_at = $4
	FROM failed
	WHERE q.after_session_id = failed.id AND q.state = 'queued' AND q.wait_for = 'closed'`

// FailClose ends a close for good: step failed, error key stored, and the
// request cleared so the session is no longer closing. The queued start waiting
// on the session fails with it, in the same statement.
func (r *LoomSessionRepository) FailClose(ctx context.Context, id uuid.UUID, key string, at time.Time) error {
	return r.exec(ctx, "failing loom session close", failCloseQuery, id, model.LoomCloseStepFailed, key, at.UTC())
}

// SetArchived records the stored zip (nil when none) and archived_at, moves
// the close to the killing step and clears close_error.
func (r *LoomSessionRepository) SetArchived(ctx context.Context, id uuid.UUID, zipKey *string, zipBytes *int64, at time.Time) error {
	return r.exec(ctx, "recording loom session archive",
		`UPDATE loom_sessions
		 SET archive_zip_key = $2, archive_zip_bytes = $3, archived_at = $4, close_step = $5,
		     close_error = NULL, updated_at = $4
		 WHERE id = $1 AND ended_at IS NULL AND close_requested_at IS NOT NULL`,
		id, zipKey, zipBytes, at.UTC(), model.LoomCloseStepKilling)
}

// EndClose ends the session at `at` as the close's last act: it forgets the
// key and the pending keys, stores the final step and error, and changes nothing on an ended row.
func (r *LoomSessionRepository) EndClose(ctx context.Context, id uuid.UUID, step string, closeErr *string, at time.Time) error {
	return r.exec(ctx, "ending closed loom session",
		`UPDATE loom_sessions
		 SET ended_at = $2, api_key_id = NULL, pending_key_ids = '{}', close_step = $3, close_error = $4, updated_at = now()
		 WHERE id = $1 AND ended_at IS NULL`, id, at.UTC(), step, closeErr)
}

// endGoneQuery ends a closing session loom no longer has, deciding the final
// step from the stored archived_at, not from the caller's possibly stale view:
// closed when the chats were already archived, failed (agent_session_gone)
// when not.
const endGoneQuery = `UPDATE loom_sessions
	SET ended_at = $2, api_key_id = NULL, pending_key_ids = '{}',
	    close_step = CASE WHEN archived_at IS NOT NULL THEN 'closed' ELSE 'failed' END,
	    close_error = CASE WHEN archived_at IS NOT NULL THEN NULL ELSE 'agent_session_gone' END,
	    updated_at = now()
	WHERE id = $1 AND ended_at IS NULL`

// EndGone ends the session at `at` because loom no longer has it (see
// endGoneQuery). It changes nothing on an ended row.
func (r *LoomSessionRepository) EndGone(ctx context.Context, id uuid.UUID, at time.Time) error {
	return r.exec(ctx, "ending gone loom session", endGoneQuery, id, at.UTC())
}

// addPendingKeyQuery appends a pending key to a session that has not ended,
// unless it holds the key already.
const addPendingKeyQuery = `UPDATE loom_sessions SET pending_key_ids = array_append(pending_key_ids, $2::uuid), updated_at = now()
	WHERE id = $1 AND ended_at IS NULL AND NOT ($2::uuid = ANY(pending_key_ids))`

// AddPendingKey records an agent key minted for a start loom has not confirmed
// yet, so a retry can revoke it. Adding a key already recorded, or to an ended
// session, changes nothing.
func (r *LoomSessionRepository) AddPendingKey(ctx context.Context, id, keyID uuid.UUID) error {
	return r.exec(ctx, "recording loom session pending key", addPendingKeyQuery, id, keyID)
}

// removePendingKeyQuery drops one pending key from a session.
const removePendingKeyQuery = `UPDATE loom_sessions SET pending_key_ids = array_remove(pending_key_ids, $2::uuid), updated_at = now()
	WHERE id = $1`

// RemovePendingKey forgets one pending key (the caller revoked it). Removing a
// key the session doesn't hold changes nothing.
func (r *LoomSessionRepository) RemovePendingKey(ctx context.Context, id, keyID uuid.UUID) error {
	return r.exec(ctx, "removing loom session pending key", removePendingKeyQuery, id, keyID)
}

// loomSessionIDHeldQuery reports whether a row other than $2, ended or not,
// holds loom session ID $1.
const loomSessionIDHeldQuery = `SELECT EXISTS (
	SELECT 1 FROM loom_sessions WHERE loom_session_id = $1 AND id <> $2)`

// LoomSessionIDHeld reports whether a session row other than exceptRowID,
// ended or not, holds loomID.
func (r *LoomSessionRepository) LoomSessionIDHeld(ctx context.Context, loomID int64, exceptRowID uuid.UUID) (bool, error) {
	var held bool
	if err := r.db.QueryRowContext(ctx, loomSessionIDHeldQuery, loomID, exceptRowID).Scan(&held); err != nil {
		return false, fmt.Errorf("checking who holds loom session %d: %w", loomID, err)
	}
	return held, nil
}

// ClearPendingKeys forgets the session's pending keys (the caller revoked them).
func (r *LoomSessionRepository) ClearPendingKeys(ctx context.Context, id uuid.UUID) error {
	return r.exec(ctx, "clearing loom session pending keys",
		`UPDATE loom_sessions SET pending_key_ids = '{}', updated_at = now() WHERE id = $1`, id)
}

// getByQueuedStartQuery reads the newest session a queued start created, ended
// or not.
const getByQueuedStartQuery = `SELECT ` + loomSessionColumns + `
	FROM loom_sessions WHERE queued_start_id = $1 ORDER BY created_at DESC, id DESC LIMIT 1`

// GetByQueuedStart returns the newest session marked with queuedStartID, ended
// or not; model.ErrNotFound when none is.
func (r *LoomSessionRepository) GetByQueuedStart(ctx context.Context, queuedStartID uuid.UUID) (*model.LoomSession, error) {
	var s model.LoomSession
	if err := scanLoomSession(r.db.QueryRowContext(ctx, getByQueuedStartQuery, queuedStartID), &s); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session by queued start: %w", err)
	}
	return &s, nil
}

// listUnconfirmedQuery lists the sessions a queued start created whose create
// call loom never confirmed: marked, no loom ID, not ended.
const listUnconfirmedQuery = `SELECT ` + loomSessionColumns + `
	FROM loom_sessions
	WHERE queued_start_id IS NOT NULL AND loom_session_id IS NULL AND ended_at IS NULL
	ORDER BY created_at, id
	LIMIT $1`

// ListUnconfirmed returns up to limit sessions that carry a queued start's mark
// but no loom ID and have not ended, oldest first.
func (r *LoomSessionRepository) ListUnconfirmed(ctx context.Context, limit int) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx, listUnconfirmedQuery, limit)
	if err != nil {
		return nil, fmt.Errorf("listing unconfirmed loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing unconfirmed loom sessions: %w", err)
	}
	return out, nil
}

// Delete removes a row (an abandoned start).
func (r *LoomSessionRepository) Delete(ctx context.Context, id uuid.UUID) error {
	return r.exec(ctx, "deleting loom session", `DELETE FROM loom_sessions WHERE id = $1`, id)
}

// LatestForItem returns the work item's active session, else its most
// recently created one; model.ErrNotFound when it never had one.
func (r *LoomSessionRepository) LatestForItem(ctx context.Context, workItemID uuid.UUID) (*model.LoomSession, error) {
	var s model.LoomSession
	err := scanLoomSession(r.db.QueryRowContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE work_item_id = $1
		 ORDER BY (ended_at IS NULL) DESC, created_at DESC LIMIT 1`, workItemID), &s)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session: %w", err)
	}
	return &s, nil
}

// GetForItem returns the session with the given ID on the work item;
// model.ErrNotFound when it is absent or belongs to another item.
func (r *LoomSessionRepository) GetForItem(ctx context.Context, id, workItemID uuid.UUID) (*model.LoomSession, error) {
	var s model.LoomSession
	err := scanLoomSession(r.db.QueryRowContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE id = $1 AND work_item_id = $2`,
		id, workItemID), &s)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session: %w", err)
	}
	return &s, nil
}

// GetByID returns the session with the given ID; model.ErrNotFound when it is absent.
func (r *LoomSessionRepository) GetByID(ctx context.Context, id uuid.UUID) (*model.LoomSession, error) {
	var s model.LoomSession
	err := scanLoomSession(r.db.QueryRowContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE id = $1`, id), &s)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("loading loom session: %w", err)
	}
	return &s, nil
}

// listBranchedForItemQuery lists the item's ($1) sessions that have a
// non-empty branch and a repository, which a pull request needs (Open refuses
// an empty branch), newest first.
const listBranchedForItemQuery = `SELECT ` + loomSessionColumns + `
	FROM loom_sessions
	WHERE work_item_id = $1 AND branch IS NOT NULL AND branch <> '' AND source_repository_id IS NOT NULL
	ORDER BY created_at DESC`

// ListBranchedForItem returns the work item's sessions that have a branch and a
// repository, newest first.
func (r *LoomSessionRepository) ListBranchedForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx, listBranchedForItemQuery, workItemID)
	if err != nil {
		return nil, fmt.Errorf("listing the item's branched loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the item's branched loom sessions: %w", err)
	}
	return out, nil
}

// listArchivedForItemQuery lists the item's ended sessions that kept an
// archive (a stored zip, or at least one copied chat), newest first.
const listArchivedForItemQuery = `SELECT ` + loomSessionColumns + `
	FROM loom_sessions
	WHERE work_item_id = $1 AND ended_at IS NOT NULL
	  AND (archived_at IS NOT NULL OR EXISTS (SELECT 1 FROM loom_session_chats c WHERE c.loom_session_row_id = loom_sessions.id))
	ORDER BY created_at DESC`

// ListArchivedForItem returns the work item's sessions with an archive (see
// listArchivedForItemQuery), newest first.
func (r *LoomSessionRepository) ListArchivedForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx, listArchivedForItemQuery, workItemID)
	if err != nil {
		return nil, fmt.Errorf("listing the item's archived loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the item's archived loom sessions: %w", err)
	}
	return out, nil
}

// ListActive returns every session not yet ended, oldest first.
func (r *LoomSessionRepository) ListActive(ctx context.Context) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+loomSessionColumns+` FROM loom_sessions WHERE ended_at IS NULL ORDER BY created_at`)
	if err != nil {
		return nil, fmt.Errorf("listing active loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing active loom sessions: %w", err)
	}
	return out, nil
}

// latestForProjectQuery picks, per work item in the project that is not
// deleted, the row LatestForItem would: the active session, else the most
// recently created one.
const latestForProjectQuery = `SELECT DISTINCT ON (work_item_id) ` + loomSessionColumns + `
	FROM loom_sessions
	WHERE work_item_id IN (SELECT id FROM work_items WHERE project_id = $1 AND deleted_at IS NULL)
	ORDER BY work_item_id, (ended_at IS NULL) DESC, created_at DESC`

// LatestForProject returns each of the project's work items' latest session
// (as LatestForItem picks it); items that never had one are absent.
func (r *LoomSessionRepository) LatestForProject(ctx context.Context, projectID uuid.UUID) ([]model.LoomSession, error) {
	rows, err := r.db.QueryContext(ctx, latestForProjectQuery, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing the project's loom sessions: %w", err)
	}
	defer rows.Close()
	var out []model.LoomSession
	for rows.Next() {
		var s model.LoomSession
		if err := scanLoomSession(rows, &s); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing the project's loom sessions: %w", err)
	}
	return out, nil
}

// activeByAPIKeyQuery finds the running session an API key was minted for. The
// columns are unprefixed, so the live-item check is a subquery rather than a
// join. A session whose item or project was deleted counts as gone.
const activeByAPIKeyQuery = `SELECT ` + loomSessionColumns + `
	FROM loom_sessions
	WHERE api_key_id = $1 AND ended_at IS NULL
	AND EXISTS (SELECT 1 FROM work_items w
		JOIN projects p ON p.id = w.project_id AND p.deleted_at IS NULL
		WHERE w.id = loom_sessions.work_item_id AND w.deleted_at IS NULL)`

// ActiveByAPIKey returns the active session the API key keyID belongs to, in a
// project that is not deleted. It returns model.ErrNotFound when there is none.
func (r *LoomSessionRepository) ActiveByAPIKey(ctx context.Context, keyID uuid.UUID) (*model.LoomSession, error) {
	var s model.LoomSession
	if err := scanLoomSession(r.db.QueryRowContext(ctx, activeByAPIKeyQuery, keyID), &s); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, model.ErrNotFound
		}
		return nil, fmt.Errorf("finding the loom session of an API key: %w", err)
	}
	return &s, nil
}

// qualifiedLoomSessionColumns is loomSessionColumns with each column prefixed
// "ls.", for queries that join loom_sessions to tables sharing column names.
var qualifiedLoomSessionColumns = func() string {
	cols := strings.Split(loomSessionColumns, ",")
	for i, c := range cols {
		cols[i] = "ls." + strings.TrimSpace(c)
	}
	return strings.Join(cols, ", ")
}()

// activeSessionColumns is what the active-session queries select: the
// session's columns, then its item's project, number and title and its
// repository's names (NULL when the repository is gone).
var activeSessionColumns = qualifiedLoomSessionColumns + ", w.project_id, w.item_number, w.title, sr.name, sr.full_name"

// activeForProjectQuery lists the project's active sessions on items that are
// not deleted, newest first. Repositories are soft-deleted, so the deleted_at
// filter sits in the join, keeping the row.
var activeForProjectQuery = `SELECT ` + activeSessionColumns + `
	FROM loom_sessions ls
	JOIN work_items w ON w.id = ls.work_item_id
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.ended_at IS NULL AND w.project_id = $1 AND w.deleted_at IS NULL
	ORDER BY ls.created_at DESC`

// activeAcrossQuery is activeForProjectQuery over the projects in $1, one
// keyset page: newest first with the session ID as tiebreak. The cursor
// session's own key is read by subquery, so a cursor that has since ended
// still pages correctly, and an unknown cursor matches no rows.
var activeAcrossQuery = `SELECT ` + activeSessionColumns + `
	FROM loom_sessions ls
	JOIN work_items w ON w.id = ls.work_item_id
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.ended_at IS NULL AND w.project_id = ANY($1) AND w.deleted_at IS NULL
	  AND ($2::uuid IS NULL OR (ls.created_at, ls.id) < (
			SELECT c.created_at, c.id FROM loom_sessions c WHERE c.id = $2::uuid))
	ORDER BY ls.created_at DESC, ls.id DESC
	LIMIT $3`

// latestAcrossQuery is activeAcrossQuery over each item's latest session, as
// latestForProjectQuery picks it (the active one, else the most recently
// created), ended sessions included. The DISTINCT ON subquery replaces the
// loom_sessions table, so an item shows once whatever its history; its
// deleted_at filter drops deleted items before the pick. The keyset reads the
// cursor session's own key by subquery, so a cursor that is no longer an
// item's latest still pages correctly.
var latestAcrossQuery = `SELECT ` + activeSessionColumns + `
	FROM (SELECT DISTINCT ON (s.work_item_id) s.* FROM loom_sessions s
	      JOIN work_items wi ON wi.id = s.work_item_id
	      WHERE wi.project_id = ANY($1) AND wi.deleted_at IS NULL
	      ORDER BY s.work_item_id, (s.ended_at IS NULL) DESC, s.created_at DESC) ls
	JOIN work_items w ON w.id = ls.work_item_id
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE w.project_id = ANY($1) AND w.deleted_at IS NULL
	  AND ($2::uuid IS NULL OR (ls.created_at, ls.id) < (
			SELECT c.created_at, c.id FROM loom_sessions c WHERE c.id = $2::uuid))
	ORDER BY ls.created_at DESC, ls.id DESC
	LIMIT $3`

// activeLoomSessionScanner feeds scanLoomSession the session's columns and
// keeps the five joined columns that follow them.
type activeLoomSessionScanner struct {
	rows *sql.Rows
	r    *model.ActiveLoomSession
	repo *sql.NullString
	full *sql.NullString
}

func (a activeLoomSessionScanner) Scan(dest ...any) error {
	return a.rows.Scan(append(dest, &a.r.ProjectID, &a.r.ItemNumber, &a.r.ItemTitle, a.repo, a.full)...)
}

// scanActiveLoomSessions reads every row of an active-session query.
func scanActiveLoomSessions(rows *sql.Rows) ([]model.ActiveLoomSession, error) {
	var out []model.ActiveLoomSession
	for rows.Next() {
		var s model.ActiveLoomSession
		var repo, full sql.NullString
		if err := scanLoomSession(activeLoomSessionScanner{rows: rows, r: &s, repo: &repo, full: &full}, &s.LoomSession); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		s.RepoName = nullStringToPtr(repo)
		s.RepoFullName = nullStringToPtr(full)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating loom sessions: %w", err)
	}
	return out, nil
}

// ActiveForProject returns the project's active sessions (see
// activeForProjectQuery), newest first.
func (r *LoomSessionRepository) ActiveForProject(ctx context.Context, projectID uuid.UUID) ([]model.ActiveLoomSession, error) {
	rows, err := r.db.QueryContext(ctx, activeForProjectQuery, projectID)
	if err != nil {
		return nil, fmt.Errorf("listing the project's active loom sessions: %w", err)
	}
	defer rows.Close()
	out, err := scanActiveLoomSessions(rows)
	if err != nil {
		return nil, fmt.Errorf("listing the project's active loom sessions: %w", err)
	}
	return out, nil
}

// ActiveAcross returns one keyset page of the active sessions on items in
// projectIDs (see activeAcrossQuery), newest first, and whether more follow.
// cursor is the last session of the previous page; a limit below 1 means the
// default and one above the maximum is clamped.
func (r *LoomSessionRepository) ActiveAcross(ctx context.Context, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	out, hasMore, err := r.pageAcross(ctx, activeAcrossQuery, projectIDs, cursor, limit)
	if err != nil {
		return nil, false, fmt.Errorf("listing active loom sessions across projects: %w", err)
	}
	return out, hasMore, nil
}

// LatestAcross returns one keyset page of each item's latest session on items
// in projectIDs, ended ones included (see latestAcrossQuery), newest first,
// and whether more follow. cursor and limit are as for ActiveAcross.
func (r *LoomSessionRepository) LatestAcross(ctx context.Context, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	out, hasMore, err := r.pageAcross(ctx, latestAcrossQuery, projectIDs, cursor, limit)
	if err != nil {
		return nil, false, fmt.Errorf("listing latest loom sessions across projects: %w", err)
	}
	return out, hasMore, nil
}

// pageAcross runs one of the cross-project keyset queries ($1 project IDs, $2
// cursor, $3 limit): it clamps the limit, fetches one row more than it to
// learn whether more follow, and trims that row.
func (r *LoomSessionRepository) pageAcross(ctx context.Context, query string, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error) {
	if limit < 1 {
		limit = model.DefaultAgentSessionPageLimit
	}
	if limit > model.MaxAgentSessionPageLimit {
		limit = model.MaxAgentSessionPageLimit
	}
	var cursorArg interface{}
	if cursor != nil {
		cursorArg = *cursor
	}

	rows, err := r.db.QueryContext(ctx, query, pq.Array(projectIDs), cursorArg, limit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out, err := scanActiveLoomSessions(rows)
	if err != nil {
		return nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	return out, hasMore, nil
}

// assignedActiveSessionsSelect is the SELECT, FROM and WHERE the user's session
// lists share: the active sessions on the user's assigned items. Items and
// projects that are deleted are left out, and so are projects the user is not a
// member of (a role that can read is required, as the Agents page requires). The
// repository join keeps the row when the repository was soft-deleted. It ends
// inside the WHERE, so each list adds its own filters and ORDER BY.
var assignedActiveSessionsSelect = `SELECT ` + qualifiedLoomSessionColumns + `, w.item_number, w.title, sr.name, sr.full_name,
	p.key, p.name, ns.slug, ns.display_name, pm.role
	FROM loom_sessions ls
	JOIN work_items w ON w.id = ls.work_item_id
	JOIN projects p ON p.id = w.project_id
	JOIN namespaces ns ON ns.id = p.namespace_id
	JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1
	LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL
	WHERE ls.ended_at IS NULL AND w.assignee_id = $1
	  AND w.deleted_at IS NULL AND p.deleted_at IS NULL
	  AND pm.role IN ('owner', 'admin', 'member', 'viewer')`

// needsYouForUserQuery lists the active sessions waiting on the user across
// their projects: the session is needs-you, or done and awaiting review, and
// its item is assigned to the user (see assignedActiveSessionsSelect). A session
// being closed is left out, but for the one close that waits on a person: at
// wrapping_up, not skipped, its wrap-up sent by this close (at or after the close
// was requested) and loom's status Prompting, a question the agent asks. Needs-you
// sessions, that close among them, come first, then newest first.
var needsYouForUserQuery = assignedActiveSessionsSelect + `
	  AND (
	    (ls.close_requested_at IS NULL AND ` + loomSessionWaitsSQL + `)
	    OR (ls.close_requested_at IS NOT NULL AND ls.close_step = 'wrapping_up' AND NOT ls.close_skip_wrap_up
	        AND ls.close_wrap_up_sent_at >= ls.close_requested_at AND ls.status = 'Prompting')
	  )
	ORDER BY (ls.session_group = 'needs_you' OR ls.close_requested_at IS NOT NULL) DESC, ls.created_at DESC`

// loomSessionWaitsSQL is the Feed's rule for which sessions wait on a person: needs-you, or
// done and awaiting review. The Feed (needsYouForUserQuery) and the check's claim
// (claimDueWaitsQuery) are built from it; updateLoomSessionStateQuery holds it twice more, in
// the shape its CASE expressions need, and changes with it.
const loomSessionWaitsSQL = `(ls.session_group = 'needs_you' OR (ls.session_group = 'your_turn' AND ls.verdict = 'done'))`

// claimDueWaitsQuery is the Feed's rule (needsYouForUserQuery) for every user at once, less the
// one closing session the Feed lists (a close that waits on a question): a session being closed
// is never told. It is one UPDATE that marks what it finds: `$1` is the latest start of a wait that is due, `$2` is
// now. A wait is claimed whether or not its assignee has a device, so a device added later is
// not buzzed about an old wait. The mark is what makes the check send each wait at most once; a
// new wait clears it in updateLoomSessionStateQuery.
const claimDueWaitsQuery = `UPDATE loom_sessions ls
	SET wait_notified_at = $2
	FROM work_items w, projects p, namespaces ns, project_members pm, users u
	WHERE w.id = ls.work_item_id AND p.id = w.project_id AND ns.id = p.namespace_id
	  AND pm.project_id = p.id AND pm.user_id = w.assignee_id AND pm.role IN ('owner', 'admin', 'member', 'viewer')
	  AND u.id = w.assignee_id AND u.is_active
	  AND ls.ended_at IS NULL AND ls.close_requested_at IS NULL
	  AND ` + loomSessionWaitsSQL + `
	  AND w.deleted_at IS NULL AND p.deleted_at IS NULL
	  AND ls.wait_since <= $1 AND ls.wait_notified_at IS NULL
	RETURNING ls.id, w.assignee_id, ns.slug, p.key, w.item_number, w.title, ls.session_group, COALESCE(ls.wait_reason, ''), ls.wait_since`

// ClaimDueWaits marks every session wait that began at or before startedBy, and that the Feed
// shows its assignee, as told at now, and returns them. Each wait is returned by one call only,
// even across processes: the one UPDATE decides, under the rows' locks.
func (r *LoomSessionRepository) ClaimDueWaits(ctx context.Context, startedBy, now time.Time) ([]model.DueSessionWait, error) {
	rows, err := r.db.QueryContext(ctx, claimDueWaitsQuery, startedBy.UTC(), now.UTC())
	if err != nil {
		return nil, fmt.Errorf("claiming due session waits: %w", err)
	}
	defer rows.Close()
	var out []model.DueSessionWait
	for rows.Next() {
		var w model.DueSessionWait
		if err := rows.Scan(&w.SessionID, &w.UserID, &w.Namespace, &w.ProjectKey, &w.ItemNumber,
			&w.ItemTitle, &w.Group, &w.WaitReason, &w.WaitSince); err != nil {
			return nil, fmt.Errorf("scanning a due session wait: %w", err)
		}
		w.WaitSince = w.WaitSince.UTC()
		out = append(out, w)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("claiming due session waits: %w", err)
	}
	return out, nil
}

// activeForUserQuery lists every active session on the user's assigned items
// (see assignedActiveSessionsSelect), the ones being closed kept, for the Agents
// dock's strip. The sessions waiting on the user come first (needs-you, then
// done and awaiting review), then the rest, oldest first, so a session keeps its
// place in the strip. COALESCE is there because DESC sorts NULLs first in
// Postgres, and a starting session has no group, so it would jump the queue.
var activeForUserQuery = assignedActiveSessionsSelect + `
	ORDER BY COALESCE(ls.session_group = 'needs_you', false) DESC, COALESCE(ls.session_group = 'your_turn' AND ls.verdict = 'done', false) DESC, ls.created_at ASC, ls.id ASC`

// needsYouLoomSessionScanner feeds scanLoomSession the session's columns and
// keeps the nine joined columns that follow them.
type needsYouLoomSessionScanner struct {
	rows *sql.Rows
	r    *model.NeedsYouLoomSession
	repo *sql.NullString
	full *sql.NullString
}

func (n needsYouLoomSessionScanner) Scan(dest ...any) error {
	return n.rows.Scan(append(dest, &n.r.ItemNumber, &n.r.ItemTitle, n.repo, n.full,
		&n.r.ProjectKey, &n.r.ProjectName, &n.r.NamespaceSlug, &n.r.NamespaceName, &n.r.Role)...)
}

// NeedsYouForUser returns the active sessions waiting on the user (see
// needsYouForUserQuery), needs-you first, then newest first.
func (r *LoomSessionRepository) NeedsYouForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error) {
	return r.queryUserSessions(ctx, needsYouForUserQuery, "the user's waiting loom sessions", userID)
}

// ActiveForUser returns every active session on the user's assigned items (see
// activeForUserQuery), the ones waiting on the user first, then oldest first.
func (r *LoomSessionRepository) ActiveForUser(ctx context.Context, userID uuid.UUID) ([]model.NeedsYouLoomSession, error) {
	return r.queryUserSessions(ctx, activeForUserQuery, "the user's agent sessions", userID)
}

// queryUserSessions runs one of the user's session queries, which take the user
// as $1 and select assignedActiveSessionsSelect's columns, and scans its rows.
// what names the list in the errors it wraps.
func (r *LoomSessionRepository) queryUserSessions(ctx context.Context, query, what string, userID uuid.UUID) ([]model.NeedsYouLoomSession, error) {
	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", what, err)
	}
	defer rows.Close()
	var out []model.NeedsYouLoomSession
	for rows.Next() {
		var s model.NeedsYouLoomSession
		var repo, full sql.NullString
		if err := scanLoomSession(needsYouLoomSessionScanner{rows: rows, r: &s, repo: &repo, full: &full}, &s.LoomSession); err != nil {
			return nil, fmt.Errorf("scanning loom session: %w", err)
		}
		s.RepoName = nullStringToPtr(repo)
		s.RepoFullName = nullStringToPtr(full)
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing %s: %w", what, err)
	}
	return out, nil
}
