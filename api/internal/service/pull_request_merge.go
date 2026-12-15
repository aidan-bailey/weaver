package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// PullRequestMerge is Merge's answer: the pull request, and loom's answer to
// the land, unchanged. Land is nil when the pull request was already merged.
type PullRequestMerge struct {
	Detail *PullRequestDetail
	Land   json.RawMessage
}

func pullRequestClosed() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_closed",
		"this pull request is closed; reopen it to merge", nil)
}

func pullRequestHeadMoved() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_head_moved",
		"the pull request's head moved since the page loaded", nil)
}

func pullRequestSessionEnded() error {
	return model.NewKeyedError(model.ErrConflict, "pull_request_session_ended",
		"the session has ended, and Merge needs a live session", nil)
}

// Merge lands an open pull request's own session through loom and records the
// merge. head is the commit the caller reviewed; it must be the stored head,
// and loom lands exactly it. Merging a merged pull request answers it
// unchanged, landing nothing. Owners, admins and members may merge.
//
// The land is loom's, so a loom error passes through and records nothing. When
// a concurrent Merge recorded the merge first, the answer is the current row
// with loom's answer for this call.
func (s *PullRequestService) Merge(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int, head string) (*PullRequestMerge, error) {
	_, pr, err := s.load(ctx, info, projectKey, repoID, number, true)
	if err != nil {
		return nil, err
	}
	switch pr.State {
	case model.PullRequestMerged:
		d, err := s.detail(ctx, pr)
		if err != nil {
			return nil, err
		}
		return &PullRequestMerge{Detail: d}, nil
	case model.PullRequestClosed:
		return nil, pullRequestClosed()
	}
	if pr.HeadCommit == nil {
		return nil, pullRequestNotInMirror()
	}
	if head != *pr.HeadCommit {
		return nil, pullRequestHeadMoved()
	}
	if pr.SessionID == nil {
		return nil, pullRequestSessionEnded()
	}
	row, err := s.sessions.GetByID(ctx, *pr.SessionID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return nil, pullRequestSessionEnded()
		}
		return nil, fmt.Errorf("loading pull request session: %w", err)
	}
	if row.EndedAt != nil || row.LoomSessionID == nil {
		return nil, pullRequestSessionEnded()
	}
	if s.lander == nil {
		return nil, errLoomNotConfigured()
	}
	raw, err := s.lander.LandSession(ctx, row, head)
	if err != nil {
		return nil, err
	}
	// Loom has landed the work. From here the record must not depend on the
	// request: a client that disconnected while the land ran cancelled ctx, and
	// a merge that stays unrecorded leaves the work on main under an open pull request.
	ctx = context.WithoutCancel(ctx)
	var landed struct {
		Base    string `json:"base"`
		Already bool   `json:"already"`
	}
	_ = json.Unmarshal(raw, &landed) // an answer without them records zero values
	ev := &model.PullRequestEvent{
		ID:        uuid.Must(uuid.NewV7()),
		ActorID:   &info.UserID,
		EventType: model.PullRequestEventMerged,
		Metadata:  map[string]any{"commit": head, "base": landed.Base, "already": landed.Already},
	}
	// The bool is dropped: false means a concurrent Merge or a close got there
	// first, and the answer below reads whatever the row now is.
	if _, err := s.prs.SetMerged(ctx, pr.ID, head, ev); err != nil {
		return nil, fmt.Errorf("recording pull request merge: %w", err)
	}
	d, err := s.get(ctx, repoID, number)
	if err != nil {
		return nil, err
	}
	return &PullRequestMerge{Detail: d, Land: raw}, nil
}
