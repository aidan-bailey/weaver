package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// MemoryRepository persists repository memory files (memory_files) and their
// append-only versions (memory_file_versions).
type MemoryRepository struct {
	db *sql.DB
}

// NewMemoryRepository creates a MemoryRepository.
func NewMemoryRepository(db *sql.DB) *MemoryRepository {
	return &MemoryRepository{db: db}
}

// memoryVersionColumns selects a version with its file's path and its user's
// name; content is the content expression (v.content, or NULL for lists).
func memoryVersionColumns(content string) string {
	return `v.id, v.memory_file_id, f.path, v.version, v.deleted, ` + content + `, v.content_hash,
	v.author, v.user_id, u.display_name, v.loom_workspace, v.loom_session, v.agent, v.created_at`
}

const memoryVersionFrom = ` FROM memory_file_versions v
	JOIN memory_files f ON f.id = v.memory_file_id
	LEFT JOIN users u ON u.id = v.user_id`

var (
	listCurrentQuery = `SELECT ` + memoryVersionColumns("v.content") + ` FROM memory_files f
	JOIN memory_file_versions v ON f.current_version_id = v.id
	LEFT JOIN users u ON u.id = v.user_id
	WHERE f.source_repository_id = $1 AND f.deleted_at IS NULL
	ORDER BY f.path`

	// listDeletedQuery selects the tombstone that is the current version of
	// each deleted file, without content.
	listDeletedQuery = `SELECT ` + memoryVersionColumns("NULL") + ` FROM memory_files f
	JOIN memory_file_versions v ON f.current_version_id = v.id
	LEFT JOIN users u ON u.id = v.user_id
	WHERE f.source_repository_id = $1 AND f.deleted_at IS NOT NULL
	ORDER BY f.path`

	// everWrittenQuery reports whether the repository ever held a file. It
	// counts deleted (tombstoned) rows too: never filter it on deleted_at,
	// or an emptied store reads as never written and Loom refills it.
	everWrittenQuery = `SELECT EXISTS (SELECT 1 FROM memory_files WHERE source_repository_id = $1)`

	getCurrentQuery = `SELECT ` + memoryVersionColumns("v.content") + ` FROM memory_files f
	JOIN memory_file_versions v ON f.current_version_id = v.id
	LEFT JOIN users u ON u.id = v.user_id
	WHERE f.source_repository_id = $1 AND f.path = $2 AND f.deleted_at IS NULL`

	getVersionQuery = `SELECT ` + memoryVersionColumns("v.content") + memoryVersionFrom + `
	WHERE f.source_repository_id = $1 AND v.id = $2`

	listVersionsQuery = `SELECT ` + memoryVersionColumns("NULL::text") + memoryVersionFrom + `
	WHERE f.source_repository_id = $1 AND f.path = $2 AND ($3 = 0 OR v.version < $3)
	ORDER BY v.version DESC
	LIMIT $4`
)

// memorySearchAccess is the access predicate of every memory search, over a
// source_repositories row aliased sr. Parameters: $2 repository ID or NULL, $3
// all, $4 namespace IDs, $5 project IDs. File search and fact search share it,
// so neither can read what the other would refuse.
//
// It copies userProjectAccessQuery's `p.namespace_id = sr.namespace_id`: code
// access denies a link from a project that moved to another namespace, and a
// memory search must not read what code access would refuse.
const memorySearchAccess = `(($2::uuid IS NOT NULL AND sr.id = $2::uuid)
	    OR ($2::uuid IS NULL AND ($3
	      OR sr.namespace_id = ANY($4)
	      OR EXISTS (SELECT 1 FROM project_source_repositories psr
	                 JOIN projects p ON p.id = psr.project_id
	                 WHERE psr.source_repository_id = sr.id AND psr.project_id = ANY($5)
	                   AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id))))`

// searchMemoriesQuery finds the memory files whose any version matches the
// search ($1), one row per file: the version that represents it, the current
// one if it matches, else its newest match. Parameters: $1 query text, $2
// repository ID or NULL, $3 all, $4 namespace IDs, $5 project IDs, $6 limit.
//
// The access predicate is memorySearchAccess. ts_headline is costly, so it
// runs only on the page.
// A tombstone has an empty vector, which satisfies a negation-only query such
// as `-foo`, so the join leaves tombstones out (NOT v.deleted); the COALESCE
// keeps a NULL snippet from ever reaching the scan.
const searchMemoriesQuery = `WITH q AS (SELECT websearch_to_tsquery('english', $1) AS tsq),
best AS (
	SELECT DISTINCT ON (v.memory_file_id)
		v.id, v.memory_file_id, f.path, v.version, v.content, v.author, v.user_id, v.agent, v.created_at,
		f.source_repository_id, sr.name AS repo_name, ns.slug AS namespace_slug,
		cv.version AS current_version, f.deleted_at, (v.id = f.current_version_id) AS is_current,
		ts_rank(v.search_vector, q.tsq, 1) AS rank
	FROM q
	JOIN memory_file_versions v ON v.search_vector @@ q.tsq AND NOT v.deleted
	JOIN memory_files f ON f.id = v.memory_file_id
	JOIN memory_file_versions cv ON cv.id = f.current_version_id
	JOIN source_repositories sr ON sr.id = f.source_repository_id
	JOIN namespaces ns ON ns.id = sr.namespace_id
	WHERE sr.deleted_at IS NULL
	  AND ` + memorySearchAccess + `
	ORDER BY v.memory_file_id, (v.id = f.current_version_id) DESC, v.version DESC
),
page AS (SELECT * FROM best ORDER BY rank DESC, created_at DESC, id DESC LIMIT $6)
SELECT page.id, page.memory_file_id, page.path, page.version, page.author, page.user_id, u.display_name,
	page.agent, page.created_at, page.source_repository_id, page.repo_name, page.namespace_slug,
	page.current_version, page.deleted_at, page.is_current, page.rank,
	COALESCE(ts_headline('english', page.content, q.tsq, 'StartSel=**, StopSel=**, MaxWords=35, MinWords=15, MaxFragments=2, FragmentDelimiter=" … "'), '')
FROM page CROSS JOIN q
LEFT JOIN users u ON u.id = page.user_id
ORDER BY page.rank DESC, page.created_at DESC, page.id DESC`

const (
	upsertFileQuery = `INSERT INTO memory_files (source_repository_id, path) VALUES ($1, $2)
	ON CONFLICT (source_repository_id, path) DO NOTHING`

	// lockFileQuery serializes writers to one path. It reads nothing but the
	// file row: a locking statement that waited re-checks only the locked
	// row, so a version joined here would be the one from before the wait.
	lockFileQuery = `SELECT id, current_version_id, deleted_at IS NOT NULL
	FROM memory_files
	WHERE source_repository_id = $1 AND path = $2
	FOR UPDATE`

	// currentHashQuery reads the current version's hash after the lock, in
	// its own statement, so it sees the version a writer just committed.
	currentHashQuery = `SELECT content_hash FROM memory_file_versions WHERE id = $1`

	countLiveQuery = `SELECT COUNT(*) FROM memory_files
	WHERE source_repository_id = $1 AND deleted_at IS NULL AND current_version_id IS NOT NULL`

	nextVersionQuery = `SELECT COALESCE(MAX(version), 0) + 1 FROM memory_file_versions WHERE memory_file_id = $1`

	insertVersionQuery = `INSERT INTO memory_file_versions
	(id, memory_file_id, version, content, content_hash, deleted, author, user_id, loom_workspace, loom_session, agent)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`

	setLiveQuery = `UPDATE memory_files SET current_version_id = $2, deleted_at = NULL, updated_at = now() WHERE id = $1`

	// acceptProposalQuery moves a proposal from open to accepted, and is the
	// first statement of PutCuration so that its row lock serializes two
	// accepts of one proposal: the loser sees it no longer open.
	acceptProposalQuery = `UPDATE memory_proposals SET status = 'accepted', decided_by = $2, decided_at = now()
	WHERE id = $1 AND source_repository_id = $3 AND status = 'open'`

	setProposalFileResultQuery = `UPDATE memory_proposal_files SET result_version_id = $3
	WHERE proposal_id = $1 AND path = $2`

	setDeletedQuery = `UPDATE memory_files SET current_version_id = $2, deleted_at = now(), updated_at = now() WHERE id = $1`
)

type memoryScanner interface {
	Scan(dest ...any) error
}

func scanMemoryVersion(s memoryScanner) (*model.MemoryVersion, error) {
	var v model.MemoryVersion
	var content, hash, userName, ws, session, agent sql.NullString
	var userID uuid.NullUUID
	if err := s.Scan(&v.ID, &v.FileID, &v.Path, &v.Version, &v.Deleted, &content, &hash,
		&v.Author, &userID, &userName, &ws, &session, &agent, &v.CreatedAt); err != nil {
		return nil, err
	}
	v.Content = sourceRepoNullString(content)
	v.ContentHash = sourceRepoNullString(hash)
	v.UserDisplayName = sourceRepoNullString(userName)
	v.LoomWorkspace = sourceRepoNullString(ws)
	v.LoomSession = sourceRepoNullString(session)
	v.Agent = sourceRepoNullString(agent)
	if userID.Valid {
		v.UserID = &userID.UUID
	}
	v.CreatedAt = v.CreatedAt.UTC()
	return &v, nil
}

func scanMemoryVersions(rows *sql.Rows) ([]model.MemoryVersion, error) {
	defer rows.Close()
	out := []model.MemoryVersion{}
	for rows.Next() {
		v, err := scanMemoryVersion(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning memory version: %w", err)
		}
		out = append(out, *v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating memory versions: %w", err)
	}
	return out, nil
}

// ListCurrent returns the current version, with content, of every live file
// of a repository, by path.
func (r *MemoryRepository) ListCurrent(ctx context.Context, repoID uuid.UUID) ([]model.MemoryVersion, error) {
	rows, err := r.db.QueryContext(ctx, listCurrentQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing memory files: %w", err)
	}
	return scanMemoryVersions(rows)
}

// ListDeleted returns the current version, a tombstone with no content, of
// every deleted file of a repository, by path. The set has no row cap and no
// partial index on deleted_at: add one if it grows.
func (r *MemoryRepository) ListDeleted(ctx context.Context, repoID uuid.UUID) ([]model.MemoryVersion, error) {
	rows, err := r.db.QueryContext(ctx, listDeletedQuery, repoID)
	if err != nil {
		return nil, fmt.Errorf("listing deleted memory files: %w", err)
	}
	return scanMemoryVersions(rows)
}

// EverWritten reports whether any file was ever written to the repository,
// deleted files included. Put creates a file row only in the transaction
// that writes its first version, so a row means a version was committed.
func (r *MemoryRepository) EverWritten(ctx context.Context, repoID uuid.UUID) (bool, error) {
	var ever bool
	if err := r.db.QueryRowContext(ctx, everWrittenQuery, repoID).Scan(&ever); err != nil {
		return false, fmt.Errorf("checking whether memories were ever written: %w", err)
	}
	return ever, nil
}

// GetCurrent returns a live file's current version, with content;
// model.ErrNotFound when the file is missing or deleted.
func (r *MemoryRepository) GetCurrent(ctx context.Context, repoID uuid.UUID, path string) (*model.MemoryVersion, error) {
	v, err := scanMemoryVersion(r.db.QueryRowContext(ctx, getCurrentQuery, repoID, path))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting memory file: %w", err)
	}
	return v, nil
}

// GetVersion returns one version, with content; model.ErrNotFound unless its
// file belongs to the repository.
func (r *MemoryRepository) GetVersion(ctx context.Context, repoID, versionID uuid.UUID) (*model.MemoryVersion, error) {
	return getMemoryVersion(ctx, r.db, repoID, versionID)
}

type memoryQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func getMemoryVersion(ctx context.Context, q memoryQueryer, repoID, versionID uuid.UUID) (*model.MemoryVersion, error) {
	v, err := scanMemoryVersion(q.QueryRowContext(ctx, getVersionQuery, repoID, versionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting memory version: %w", err)
	}
	return v, nil
}

// ListVersions returns a file's versions newest first, without content:
// those below beforeVersion when it is positive, at most limit.
func (r *MemoryRepository) ListVersions(ctx context.Context, repoID uuid.UUID, path string, beforeVersion, limit int) ([]model.MemoryVersion, error) {
	rows, err := r.db.QueryContext(ctx, listVersionsQuery, repoID, path, beforeVersion, limit)
	if err != nil {
		return nil, fmt.Errorf("listing memory versions: %w", err)
	}
	return scanMemoryVersions(rows)
}

// lockedMemoryFile is a file row held under FOR UPDATE.
type lockedMemoryFile struct {
	id          uuid.UUID
	current     uuid.NullUUID
	deleted     bool
	currentHash sql.NullString
}

func (f lockedMemoryFile) live() bool { return f.current.Valid && !f.deleted }

// lockMemoryFile locks the file row, then reads its current version's hash
// in a second statement (see lockFileQuery). sql.ErrNoRows when the file has
// no row.
func lockMemoryFile(ctx context.Context, tx *sql.Tx, repoID uuid.UUID, path string) (*lockedMemoryFile, error) {
	var f lockedMemoryFile
	if err := tx.QueryRowContext(ctx, lockFileQuery, repoID, path).Scan(&f.id, &f.current, &f.deleted); err != nil {
		return nil, err
	}
	if f.current.Valid {
		if err := tx.QueryRowContext(ctx, currentHashQuery, f.current.UUID).Scan(&f.currentHash); err != nil {
			return nil, fmt.Errorf("reading current memory version hash: %w", err)
		}
	}
	return &f, nil
}

// Put writes a file's content as its next version, last write wins: writers
// to one path serialize on the file row. Content equal to the live current
// version writes nothing and returns that version with created false. A write
// that would add a live file to a repository already holding MaxLiveFiles is
// refused with memory_file_limit_reached. The cap is soft under concurrent
// creates of different paths, since each locks only its own row.
func (r *MemoryRepository) Put(ctx context.Context, w model.MemoryWrite) (*model.MemoryVersion, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("beginning memory write: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	if _, err := tx.ExecContext(ctx, upsertFileQuery, w.RepoID, w.Path); err != nil {
		return nil, false, fmt.Errorf("creating memory file: %w", err)
	}
	f, err := lockMemoryFile(ctx, tx, w.RepoID, w.Path)
	if err != nil {
		return nil, false, fmt.Errorf("locking memory file: %w", err)
	}
	if f.live() && f.currentHash.Valid && f.currentHash.String == w.ContentHash {
		v, err := getMemoryVersion(ctx, tx, w.RepoID, f.current.UUID)
		if err != nil {
			return nil, false, err
		}
		return v, false, nil
	}
	if !f.live() {
		var live int
		if err := tx.QueryRowContext(ctx, countLiveQuery, w.RepoID).Scan(&live); err != nil {
			return nil, false, fmt.Errorf("counting memory files: %w", err)
		}
		if live >= w.MaxLiveFiles {
			return nil, false, model.NewKeyedError(model.ErrConflict, "memory_file_limit_reached",
				"the repository has the maximum number of memory files", nil)
		}
	}
	content, hash := w.Content, w.ContentHash
	id, err := insertMemoryVersion(ctx, tx, f.id, &content, &hash, w.Author, w.UserID, w.Meta)
	if err != nil {
		return nil, false, err
	}
	if _, err := tx.ExecContext(ctx, setLiveQuery, f.id, id); err != nil {
		return nil, false, fmt.Errorf("pointing memory file at its version: %w", err)
	}
	v, err := getMemoryVersion(ctx, tx, w.RepoID, id)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, fmt.Errorf("committing memory write: %w", err)
	}
	return v, true, nil
}

// Delete appends a tombstone version and marks the file deleted;
// model.ErrNotFound when the file is missing or already deleted.
func (r *MemoryRepository) Delete(ctx context.Context, d model.MemoryDelete) (*model.MemoryVersion, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning memory delete: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	f, err := lockMemoryFile(ctx, tx, d.RepoID, d.Path)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("locking memory file: %w", err)
	}
	if !f.live() {
		return nil, model.ErrNotFound
	}
	id, err := insertMemoryVersion(ctx, tx, f.id, nil, nil, d.Author, d.UserID, d.Meta)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, setDeletedQuery, f.id, id); err != nil {
		return nil, fmt.Errorf("marking memory file deleted: %w", err)
	}
	v, err := getMemoryVersion(ctx, tx, d.RepoID, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing memory delete: %w", err)
	}
	return v, nil
}

// PutCuration accepts a proposal in one transaction: it marks the proposal
// accepted, then writes a version of each file with author curation by the
// accepting user and records it as the proposal file's result. A file that is
// no longer live, or whose current version is not the proposal's base, fails
// the whole write with memory_proposal_stale and nothing is written; a
// proposal that is not open, with memory_proposal_not_open. Files are
// processed in path order, so two accepts over overlapping files lock them in
// the same order.
func (r *MemoryRepository) PutCuration(ctx context.Context, w model.MemoryCurationWrite) ([]model.MemoryVersion, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("beginning memory curation write: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit

	res, err := tx.ExecContext(ctx, acceptProposalQuery, w.ProposalID, w.UserID, w.RepoID)
	if err != nil {
		return nil, fmt.Errorf("accepting memory proposal: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, fmt.Errorf("accepting memory proposal: %w", err)
	} else if n == 0 {
		return nil, model.NewKeyedError(model.ErrConflict, "memory_proposal_not_open", "the proposal is no longer open", nil)
	}

	files := append([]model.MemoryCurationFile(nil), w.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	out := make([]model.MemoryVersion, 0, len(files))
	for _, cf := range files {
		f, err := lockMemoryFile(ctx, tx, w.RepoID, cf.Path)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errMemoryProposalStale()
		}
		if err != nil {
			return nil, fmt.Errorf("locking memory file: %w", err)
		}
		if !f.live() || f.current.UUID != cf.BaseVersionID {
			return nil, errMemoryProposalStale()
		}
		content, hash, userID := cf.Content, cf.ContentHash, w.UserID
		id, err := insertMemoryVersion(ctx, tx, f.id, &content, &hash, model.MemoryAuthorCuration, &userID, model.MemoryWriteMeta{})
		if err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, setLiveQuery, f.id, id); err != nil {
			return nil, fmt.Errorf("pointing memory file at its version: %w", err)
		}
		if _, err := tx.ExecContext(ctx, setProposalFileResultQuery, w.ProposalID, cf.Path, id); err != nil {
			return nil, fmt.Errorf("recording memory proposal result: %w", err)
		}
		v, err := getMemoryVersion(ctx, tx, w.RepoID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing memory curation write: %w", err)
	}
	return out, nil
}

func errMemoryProposalStale() error {
	return model.NewKeyedError(model.ErrConflict, "memory_proposal_stale", "the file changed since the proposal was drafted", nil)
}

// insertMemoryVersion appends the file's next version; nil content is a
// tombstone. The UUIDv7 is generated here, under the file row lock, so IDs
// follow version order.
func insertMemoryVersion(ctx context.Context, tx *sql.Tx, fileID uuid.UUID, content, hash *string, author string, userID *uuid.UUID, meta model.MemoryWriteMeta) (uuid.UUID, error) {
	var next int
	if err := tx.QueryRowContext(ctx, nextVersionQuery, fileID).Scan(&next); err != nil {
		return uuid.Nil, fmt.Errorf("numbering memory version: %w", err)
	}
	id := uuid.Must(uuid.NewV7())
	if _, err := tx.ExecContext(ctx, insertVersionQuery, id, fileID, next, content, hash, content == nil,
		author, userID, meta.LoomWorkspace, meta.LoomSession, meta.Agent); err != nil {
		return uuid.Nil, fmt.Errorf("inserting memory version: %w", err)
	}
	return id, nil
}

// memorySearchStatus says where a searched file stands: deleted wins over
// everything, then whether the hit is the file's current version.
func memorySearchStatus(isCurrent bool, deletedAt *time.Time) string {
	switch {
	case deletedAt != nil:
		return model.MemoryStatusDeleted
	case isCurrent:
		return model.MemoryStatusCurrent
	default:
		return model.MemoryStatusSuperseded
	}
}

// Search returns, for each file with a matching version, the version that
// represents it (Content nil, a snippet instead), best rank first, at most
// s.Limit. The caller has already authorized s.
func (r *MemoryRepository) Search(ctx context.Context, s model.MemorySearch) ([]model.MemorySearchHit, error) {
	scope := memorySearchScopeArgs(s)
	args := append(append([]any{s.Query}, scope...), s.Limit)
	rows, err := r.db.QueryContext(ctx, searchMemoriesQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("searching memories: %w", err)
	}
	defer rows.Close()

	hits := []model.MemorySearchHit{}
	for rows.Next() {
		var h model.MemorySearchHit
		var userID uuid.NullUUID
		var userName, agent sql.NullString
		var deletedAt sql.NullTime
		var isCurrent bool
		v := &h.Version
		if err := rows.Scan(&v.ID, &v.FileID, &v.Path, &v.Version, &v.Author, &userID, &userName,
			&agent, &v.CreatedAt, &h.RepoID, &h.RepoName, &h.NamespaceSlug,
			&h.CurrentVersion, &deletedAt, &isCurrent, &h.Rank, &h.Snippet); err != nil {
			return nil, fmt.Errorf("searching memories: scanning row: %w", err)
		}
		if userID.Valid {
			v.UserID = &userID.UUID
		}
		v.UserDisplayName = sourceRepoNullString(userName)
		v.Agent = sourceRepoNullString(agent)
		v.CreatedAt = v.CreatedAt.UTC()
		if deletedAt.Valid {
			t := deletedAt.Time.UTC()
			h.DeletedAt = &t
		}
		h.Status = memorySearchStatus(isCurrent, h.DeletedAt)
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("searching memories: %w", err)
	}
	return hits, nil
}
