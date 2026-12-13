package service

import (
	"context"
	"encoding/json"
	"errors"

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
