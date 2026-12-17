package service

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
	"github.com/aidan-bailey/weaver/internal/storage"
)

// AgentArchive is one archived session of a work item with its stored chats.
type AgentArchive struct {
	Session model.LoomSession
	Chats   []model.LoomSessionChat
}

func errAgentArchiveNotFound() error {
	return model.NewKeyedError(model.ErrNotFound, "agent_archive_not_found", "no such archived chat", nil)
}

// ListArchives returns the work item's archived sessions, newest first, each
// with its chats. It works whether or not the integration is enabled:
// archives outlive the setting.
func (s *AgentSessionService) ListArchives(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]AgentArchive, error) {
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	rows, err := s.sessions.ListArchivedForItem(ctx, item.ID)
	if err != nil {
		return nil, fmt.Errorf("listing archived sessions: %w", err)
	}
	out := make([]AgentArchive, 0, len(rows))
	for _, row := range rows {
		chats, err := s.chats.ListBySession(ctx, row.ID)
		if err != nil {
			return nil, fmt.Errorf("listing archived chats: %w", err)
		}
		if chats == nil {
			chats = []model.LoomSessionChat{}
		}
		out = append(out, AgentArchive{Session: row, Chats: chats})
	}
	sessions := make([]*model.LoomSession, len(out))
	for i := range out {
		sessions[i] = &out[i].Session
	}
	s.attachAgents(ctx, sessions...)
	return out, nil
}

// ArchivedChat opens the stored copy of one archived chat of the item's
// session. The caller closes the reader.
func (s *AgentSessionService) ArchivedChat(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, sessionID, chatID uuid.UUID) (io.ReadCloser, error) {
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, err
	}
	if _, err := s.sessions.GetForItem(ctx, sessionID, item.ID); err != nil {
		return nil, archiveLookupErr(err, "resolving archived session")
	}
	chat, err := s.chats.Get(ctx, sessionID, chatID)
	if err != nil {
		return nil, archiveLookupErr(err, "resolving archived chat")
	}
	rc, _, err := s.openArchiveObject(ctx, chat.StorageKey)
	return rc, err
}

// ArchiveZip opens the stored zip of all of the item's session's chats and
// returns its size as the object store reports it and the session's title,
// for naming the download. The caller closes the reader.
func (s *AgentSessionService) ArchiveZip(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, sessionID uuid.UUID) (io.ReadCloser, int64, string, error) {
	_, item, err := s.itemFor(ctx, info, projectKey, itemNumber, agentReadRoles)
	if err != nil {
		return nil, 0, "", err
	}
	row, err := s.sessions.GetForItem(ctx, sessionID, item.ID)
	if err != nil {
		return nil, 0, "", archiveLookupErr(err, "resolving archived session")
	}
	if row.ArchiveZipKey == nil {
		return nil, 0, "", errAgentArchiveNotFound()
	}
	rc, obj, err := s.openArchiveObject(ctx, *row.ArchiveZipKey)
	if err != nil {
		return nil, 0, "", err
	}
	return rc, obj.Size, row.Title, nil
}

func archiveLookupErr(err error, what string) error {
	if errors.Is(err, model.ErrNotFound) {
		return errAgentArchiveNotFound()
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (s *AgentSessionService) openArchiveObject(ctx context.Context, key string) (io.ReadCloser, *storage.ObjectInfo, error) {
	if s.storage == nil {
		return nil, nil, errors.New("archive storage is not configured")
	}
	rc, info, err := s.storage.Get(ctx, key)
	if err != nil {
		return nil, nil, fmt.Errorf("opening archived object: %w", err)
	}
	return rc, info, nil
}
