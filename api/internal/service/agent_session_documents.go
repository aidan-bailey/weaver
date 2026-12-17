package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// Document relays one document of the active session's flow, its design
// ("spec") or its plan ("plan"), loom's JSON unchanged. plan is the path of the
// plan file the flow runs. Requires owner/admin/member/viewer.
//
// It never ends the row, and does not use relayError, for Diff's reason: a 404
// here may be a loom that lacks the flow-document route while the session is
// live. loom.ErrNotFound is agent_document_unavailable; a body that isn't valid
// JSON is agent_document_unreadable; a session that is really gone is ended by
// the session read the page polls. The access check comes first, so a caller
// with no access learns nothing of the query's shape.
func (s *AgentSessionService) Document(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, plan, doc string) (json.RawMessage, error) {
	row, err := s.active(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	if plan == "" || (doc != "spec" && doc != "plan") {
		return nil, errAgentDocumentInvalid()
	}
	raw, err := s.loom.FlowDoc(ctx, *row.LoomSessionID, plan, doc)
	switch {
	case errors.Is(err, loom.ErrNotFound):
		return nil, errAgentDocumentUnavailable()
	case errors.Is(err, loom.ErrInvalidBody):
		return nil, errAgentDocumentUnreadable()
	case err != nil:
		return nil, loomError(err)
	}
	return raw, nil
}

// sessionDocument is one document loom reports for a session.
type sessionDocument struct{ Kind, Path, Title, FlowPlan, Doc, Updated string }

// sessionDocuments works out the documents a session's JSON reports, in
// loom's order: per readable flow its design (the spec file), then its plan
// once the flow is past the design stage. A document already reported by an
// earlier flow (a spec two plans share) is skipped. JSON that has no flows
// array reports none, and an entry that does not decode is skipped on its own.
func sessionDocuments(raw json.RawMessage) []sessionDocument {
	var body struct {
		Flows []json.RawMessage `json:"flows"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil
	}
	type flow struct {
		Plan       string `json:"plan"`
		Spec       string `json:"spec"`
		Title      string `json:"title"`
		Stage      string `json:"stage"`
		Updated    string `json:"updated"`
		Unreadable string `json:"unreadable"`
	}
	var out []sessionDocument
	seen := map[[2]string]bool{}
	add := func(d sessionDocument) {
		k := [2]string{d.Kind, d.Path}
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, d)
	}
	for _, entry := range body.Flows {
		var f flow
		if json.Unmarshal(entry, &f) != nil {
			continue // one malformed entry must not hide the others
		}
		if f.Unreadable != "" {
			continue
		}
		if f.Spec != "" {
			add(sessionDocument{Kind: model.LoomDocumentDesign, Path: f.Spec, Title: f.Title, FlowPlan: f.Plan, Doc: "spec", Updated: f.Updated})
		}
		if f.Stage != "design" && f.Plan != "" {
			add(sessionDocument{Kind: model.LoomDocumentPlan, Path: f.Plan, Title: f.Title, FlowPlan: f.Plan, Doc: "plan", Updated: f.Updated})
		}
	}
	return out
}

// docSkips remembers the documents loom refused to give (a 4xx other than
// not-found, or a body it could not read), by the stamp they were refused at
// and when, so a run does not ask again until the document changes or
// agentDocumentRefusalTTL has passed: loom's 409 covers states that pass. The
// worker task and a close run on different goroutines, so it has its own lock.
type docSkips struct {
	mu   sync.Mutex
	seen map[docSkipKey]docRefusal
}

// docRefusal is the stamp a document was refused at and when.
type docRefusal struct {
	updated string
	at      time.Time
}

type docSkipKey struct {
	row        uuid.UUID
	kind, path string
}

func newDocSkips() *docSkips { return &docSkips{seen: map[docSkipKey]docRefusal{}} }

// skip reports whether the document was refused at this stamp less than
// agentDocumentRefusalTTL before now.
func (d *docSkips) skip(rowID uuid.UUID, kind, path, updated string, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	at, ok := d.seen[docSkipKey{rowID, kind, path}]
	return ok && at.updated == updated && now.Sub(at.at) < agentDocumentRefusalTTL
}

func (d *docSkips) remember(rowID uuid.UUID, kind, path, updated string, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.seen[docSkipKey{rowID, kind, path}] = docRefusal{updated: updated, at: now}
}

func (d *docSkips) forget(rowID uuid.UUID, kind, path string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.seen, docSkipKey{rowID, kind, path})
}

// keep drops what is remembered for rows outside active.
func (d *docSkips) keep(active map[uuid.UUID]bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for k := range d.seen {
		if !active[k.row] {
			delete(d.seen, k)
		}
	}
}

// docInflight is the set of session rows being copied. The worker task and a
// close reach copyDocuments for the same row on different goroutines, and an
// interleaving of their puts and upserts could leave an older body stored
// under a newer stamp, which later runs would never correct.
type docInflight struct {
	mu   sync.Mutex
	rows map[uuid.UUID]bool
}

func newDocInflight() *docInflight { return &docInflight{rows: map[uuid.UUID]bool{}} }

// acquire marks the row and reports true, or reports false when it is already
// marked. It never waits.
func (d *docInflight) acquire(rowID uuid.UUID) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.rows[rowID] {
		return false
	}
	d.rows[rowID] = true
	return true
}

func (d *docInflight) release(rowID uuid.UUID) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.rows, rowID)
}

// copyDocuments copies the session's changed documents into storage, one row
// each, until deadline. A document loom stops reporting keeps its stored copy.
// It reports false only when loom could not be reached, which ends the run.
// It never writes the session's row. A row another call is copying is left to
// that call: this one returns true at once, never waiting, so a close's best
// effort copy cannot be delayed by the worker's. A refusal remembered by an
// earlier run is honoured unless force is set (the close's last copy), which
// asks anyway; a refusal met under force is remembered all the same.
func (s *AgentSessionService) copyDocuments(ctx context.Context, row *model.LoomSession, raw json.RawMessage, deadline time.Time, force bool) bool {
	if s.documents == nil || s.storage == nil || row.LoomSessionID == nil {
		return true
	}
	if !s.docInflight.acquire(row.ID) {
		return true
	}
	defer s.docInflight.release(row.ID)
	docs := sessionDocuments(raw)
	if len(docs) == 0 {
		return true
	}
	stored, err := s.documents.ListBySession(ctx, row.ID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).Msg("listing the stored session documents")
		return true
	}
	for _, d := range docs {
		if !s.now().Before(deadline) {
			return true
		}
		lg := log.Ctx(ctx).With().Str("loom_session_row", row.ID.String()).Str("kind", d.Kind).Str("path", d.Path).Logger()
		var have *model.LoomSessionDocument
		for i := range stored {
			if stored[i].Kind == d.Kind && stored[i].Path == d.Path {
				have = &stored[i]
				break
			}
		}
		at := parseLoomTime(d.Updated)
		if at != nil {
			// Postgres rounds a timestamp to the microsecond; sending the
			// truncated one makes what is stored equal what is compared.
			t := at.Truncate(time.Microsecond)
			at = &t
		}
		if have != nil && (at == nil || (have.LoomUpdatedAt != nil && have.LoomUpdatedAt.Truncate(time.Microsecond).Equal(*at))) {
			continue
		}
		if !force && s.docSkips.skip(row.ID, d.Kind, d.Path, d.Updated, s.now()) {
			continue
		}
		body, err := s.loom.FlowDoc(ctx, *row.LoomSessionID, d.FlowPlan, d.Doc)
		switch {
		case errors.Is(err, loom.ErrUnreachable), errors.Is(err, loom.ErrUnauthorized):
			lg.Warn().Err(err).Msg("copying session documents stopped: loom could not be read")
			return false
		case err != nil:
			var rejected *loom.RejectedError
			if errors.As(err, &rejected) || errors.Is(err, loom.ErrInvalidBody) {
				s.docSkips.remember(row.ID, d.Kind, d.Path, d.Updated, s.now())
			}
			lg.Debug().Err(err).Msg("loom gave no document")
			continue
		}
		var meta struct {
			Cut bool `json:"cut"`
		}
		_ = json.Unmarshal(body, &meta) // a body without the flag is not cut
		key := documentKey(row.ID, d.Kind, d.Path)
		doc := &model.LoomSessionDocument{
			LoomSessionRowID: row.ID, Kind: d.Kind, Path: d.Path, Title: d.Title, FlowPlan: d.FlowPlan,
			LoomUpdatedAt: at, Cut: meta.Cut, Bytes: int64(len(body)), StorageKey: key,
		}
		if _, err := s.storage.Put(ctx, key, bytes.NewReader(body), doc.Bytes, "application/json"); err != nil {
			lg.Warn().Err(err).Msg("storing a session document")
			s.recordDocumentCopy(ctx, row, doc, force, err)
			continue
		}
		if err := s.documents.Upsert(ctx, doc); err != nil {
			lg.Warn().Err(err).Msg("recording a stored session document")
			s.recordDocumentCopy(ctx, row, doc, force, err)
			continue
		}
		s.docSkips.forget(row.ID, d.Kind, d.Path)
		s.recordDocumentCopy(ctx, row, doc, force, nil)
	}
	return true
}

// agentDocumentCopyFailed is the error key of a document copy whose storage put
// or row upsert failed.
const agentDocumentCopyFailed = "agent_document_copy_failed"

// recordDocumentCopy records the session.document_copied entry of the copy of
// doc on row's session: stored (err nil), or failed with
// agent_document_copy_failed. A close's copy (force) is on behalf of who asked
// for the close, the worker's on behalf of who started the session. It carries
// the document's kind, size and cut flag, never its title or path.
func (s *AgentSessionService) recordDocumentCopy(ctx context.Context, row *model.LoomSession, doc *model.LoomSessionDocument, force bool, err error) {
	by := startedBy(row)
	if force {
		by = closedBy(row)
	}
	e := sessionEntry("session.document_copied", model.ServerLogTriggerSchedule, row, by)
	if err != nil {
		e = withErrorKey(e, agentDocumentCopyFailed)
	}
	e.Metadata = map[string]any{"kind": doc.Kind, "bytes": doc.Bytes, "cut": doc.Cut}
	s.record(ctx, e)
}

// SyncDocuments copies the documents of every active session from loom (the
// worker's loom.documents task), until agentDocumentsBudget has elapsed; what
// is left waits for the next run. A session loom no longer has is left to
// Sync to end. When loom cannot be read the run stops. It writes nothing to
// the session rows.
func (s *AgentSessionService) SyncDocuments(ctx context.Context) error {
	if !s.Enabled() || s.documents == nil || s.storage == nil {
		return nil
	}
	rows, err := s.sessions.ListActive(ctx)
	if err != nil {
		return fmt.Errorf("listing active agent sessions: %w", err)
	}
	active := make(map[uuid.UUID]bool, len(rows))
	for i := range rows {
		active[rows[i].ID] = true
	}
	s.docSkips.keep(active)
	deadline := s.now().Add(agentDocumentsBudget)
	for i := range rows {
		row := &rows[i]
		if row.LoomSessionID == nil {
			continue
		}
		if !s.now().Before(deadline) {
			return nil
		}
		raw, _, err := s.loom.Session(ctx, *row.LoomSessionID)
		switch {
		case errors.Is(err, loom.ErrNotFound):
			continue // ending the row is Sync's
		case err != nil:
			log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).Msg("copying session documents stopped: loom could not be read")
			return nil
		}
		if !s.copyDocuments(ctx, row, raw, deadline, false) {
			return nil
		}
	}
	return nil
}

// AgentSessionDocuments is one of an item's sessions with the documents Weaver
// keeps of it.
type AgentSessionDocuments struct {
	Session   model.LoomSession
	Documents []model.LoomSessionDocument
}

// errAgentDocumentNotFound is a stored document the item's sessions don't own.
func errAgentDocumentNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_document_not_found", "no such stored document", nil)
}

// ListDocuments returns the item's sessions that have stored documents,
// newest session first, each with its documents (design before plan). It works
// whether or not the integration is enabled: stored documents outlive the
// setting.
func (s *AgentSessionService) ListDocuments(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]AgentSessionDocuments, error) {
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	out := []AgentSessionDocuments{}
	if s.documents == nil {
		return out, nil
	}
	docs, err := s.documents.ListForItem(ctx, item.ID)
	if err != nil {
		return nil, fmt.Errorf("listing stored session documents: %w", err)
	}
	for _, d := range docs {
		if n := len(out); n > 0 && out[n-1].Session.ID == d.LoomSessionRowID {
			out[n-1].Documents = append(out[n-1].Documents, d)
			continue
		}
		row, err := s.sessions.GetForItem(ctx, d.LoomSessionRowID, item.ID)
		if err != nil {
			return nil, fmt.Errorf("resolving the session of a stored document: %w", err)
		}
		out = append(out, AgentSessionDocuments{Session: *row, Documents: []model.LoomSessionDocument{d}})
	}
	return out, nil
}

// StoredDocument opens Weaver's copy of one document of the item's sessions,
// loom's JSON as it was stored. The caller closes the reader.
func (s *AgentSessionService) StoredDocument(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, documentID uuid.UUID) (io.ReadCloser, error) {
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	if s.documents == nil {
		return nil, errAgentDocumentNotFound()
	}
	doc, err := s.documents.GetForItem(ctx, documentID, item.ID)
	if errors.Is(err, model.ErrNotFound) {
		return nil, errAgentDocumentNotFound()
	}
	if err != nil {
		return nil, fmt.Errorf("resolving stored document: %w", err)
	}
	rc, _, err := s.openArchiveObject(ctx, doc.StorageKey)
	return rc, err
}
