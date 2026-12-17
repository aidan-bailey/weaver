package service

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/model"
)

// ServerLogNoNamespace is the namespace value that selects the entries that
// belong to no namespace.
const ServerLogNoNamespace = "none"

// errServerLogIDInvalid answers a log entry ID that does not parse. Its text
// is the whole message the handler sends with the 400.
var errServerLogIDInvalid error = serverLogIDInvalidError{}

type serverLogIDInvalidError struct{}

func (serverLogIDInvalidError) Error() string        { return "invalid log entry ID" }
func (serverLogIDInvalidError) Is(target error) bool { return target == model.ErrValidation }

// parseServerLogID parses a log entry ID taken from a URL. Callers parse it
// only after their access check, so the shape of an ID tells a caller who
// may not read the entry nothing.
func parseServerLogID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, errServerLogIDInvalid
	}
	return id, nil
}

// ServerLogStore is the stored log, as the read API sees it.
type ServerLogStore interface {
	List(ctx context.Context, f model.ServerLogFilter) (*model.ServerLogPage, error)
	Get(ctx context.Context, id uuid.UUID) (*model.ServerLogEntry, error)
	Stats(ctx context.Context) (model.ServerLogStats, error)
}

// ServerLogQueue is the stream entries wait in before they are written.
type ServerLogQueue interface {
	Pending(ctx context.Context) (int64, error)
}

// ServerLogDeps are the collaborators of ServerLogService.
type ServerLogDeps struct {
	Store      ServerLogStore
	Namespaces SourceRepoNamespaceLookup
	NSMembers  SourceRepoNamespaceMembers
	Queue      ServerLogQueue // nil without NATS
}

// ServerLogService reads the server activity log for the people allowed to:
// system administrators see all of it, a namespace's owners and
// administrators see that namespace's entries and no others.
type ServerLogService struct{ d ServerLogDeps }

// NewServerLogService creates a ServerLogService.
func NewServerLogService(d ServerLogDeps) *ServerLogService {
	return &ServerLogService{d: d}
}

// ListSystem lists the log for a system administrator. namespace is "" for
// every entry, "none" for those without a namespace, else a namespace slug.
func (s *ServerLogService) ListSystem(ctx context.Context, info *model.AuthInfo, f model.ServerLogFilter, namespace string) (*model.ServerLogPage, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	f.NamespaceID, f.NoNamespace = nil, false
	switch namespace {
	case "":
	case ServerLogNoNamespace:
		f.NoNamespace = true
	default:
		ns, err := s.d.Namespaces.GetBySlug(ctx, namespace)
		if err != nil {
			return nil, fmt.Errorf("resolving namespace: %w", err)
		}
		f.NamespaceID = &ns.ID
	}
	page, err := s.d.Store.List(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("listing server log: %w", err)
	}
	return page, nil
}

// GetSystem returns one entry, with its metadata, for a system administrator.
// rawID is the ID as the URL carries it; one that does not parse is a
// validation error, for an administrator only.
func (s *ServerLogService) GetSystem(ctx context.Context, info *model.AuthInfo, rawID string) (*model.ServerLogEntry, error) {
	if err := requireAdmin(info); err != nil {
		return nil, err
	}
	id, err := parseServerLogID(rawID)
	if err != nil {
		return nil, err
	}
	e, err := s.d.Store.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getting server log entry: %w", err)
	}
	return e, nil
}

// Stats returns what the log holds, and how many entries still wait in the
// queue when there is one. A queue that cannot be read leaves Pending nil.
func (s *ServerLogService) Stats(ctx context.Context, info *model.AuthInfo) (model.ServerLogStats, error) {
	if err := requireAdmin(info); err != nil {
		return model.ServerLogStats{}, err
	}
	stats, err := s.d.Store.Stats(ctx)
	if err != nil {
		return model.ServerLogStats{}, fmt.Errorf("reading server log stats: %w", err)
	}
	if s.d.Queue != nil {
		n, err := s.d.Queue.Pending(ctx)
		if err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("reading the server log queue's backlog failed")
		} else {
			stats.Pending = &n
		}
	}
	return stats, nil
}

// ListNamespace lists the entries of the namespace slug names, for its owners
// and administrators and for system administrators. The namespace comes from
// slug alone: whatever f says about a namespace is overwritten with the
// resolved namespace's ID, and entries are matched on that ID, never on the
// slug an entry stored (a namespace can be renamed and its old slug reused).
func (s *ServerLogService) ListNamespace(ctx context.Context, info *model.AuthInfo, slug string, f model.ServerLogFilter) (*model.ServerLogPage, error) {
	ns, err := s.namespaceReader(ctx, info, slug)
	if err != nil {
		return nil, err
	}
	f.NamespaceID, f.NoNamespace = &ns.ID, false
	page, err := s.d.Store.List(ctx, f)
	if err != nil {
		return nil, fmt.Errorf("listing server log: %w", err)
	}
	return page, nil
}

// GetNamespace returns one entry of the namespace slug names. An entry of
// another namespace, one with no namespace and one that does not exist are
// all model.ErrNotFound, so the answer does not reveal that an entry exists.
// rawID is the ID as the URL carries it, parsed only for a caller who may
// read the namespace's log.
func (s *ServerLogService) GetNamespace(ctx context.Context, info *model.AuthInfo, slug, rawID string) (*model.ServerLogEntry, error) {
	ns, err := s.namespaceReader(ctx, info, slug)
	if err != nil {
		return nil, err
	}
	id, err := parseServerLogID(rawID)
	if err != nil {
		return nil, err
	}
	e, err := s.d.Store.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("getting server log entry: %w", err)
	}
	if e.NamespaceID == nil || *e.NamespaceID != ns.ID {
		return nil, model.ErrNotFound
	}
	return e, nil
}

// namespaceReader resolves slug for a caller who owns or administers the
// namespace (a system administrator passes): ErrNotFound for a non-member,
// ErrForbidden for a member without the role.
func (s *ServerLogService) namespaceReader(ctx context.Context, info *model.AuthInfo, slug string) (*model.Namespace, error) {
	if info == nil {
		return nil, model.ErrForbidden
	}
	return resolveNamespace(ctx, s.d.Namespaces, s.d.NSMembers, info, slug, model.NamespaceRoleOwner, model.NamespaceRoleAdmin)
}
