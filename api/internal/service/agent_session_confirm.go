package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// errLookupUnsupported is loom too old to look sessions up (it answers the
// lookup 404 or 405). It is joined to the keyed loom_unreachable error, the
// reason such a start fails with.
var errLookupUnsupported = errors.New("loom cannot look sessions up")

// errLookupFailed is a lookup of loom's sessions that failed for any other
// reason (never connected, no clear answer, refused): a failed try, unlike a
// refused create. It is joined to loom's keyed error.
var errLookupFailed = errors.New("looking loom's sessions up failed")

// ConfirmCreate is what ConfirmStart needs to create the session again when
// loom has none: the mover, the item, and the start's input, as for Start.
// LookupOnly makes it a lookup that never creates: only In.ContinueBranch is
// read, so that an adopted session of a continuing start takes the branch's
// pull request.
type ConfirmCreate struct {
	Info       *model.AuthInfo
	ProjectKey string
	ItemNumber int
	In         StartAgentInput
	LookupOnly bool
}

// lookupOnly is a ConfirmCreate that only looks up, for a start that
// continues the item's branch or not.
func lookupOnly(continueBranch bool) *ConfirmCreate {
	return &ConfirmCreate{LookupOnly: true, In: StartAgentInput{ContinueBranch: continueBranch}}
}

// ConfirmStart confirms with loom a start whose create got no clear answer.
// row is the start's marked row, with no loom ID. It looks up loom's sessions
// with the row's workspace and title, created no earlier than the row's
// created_at (to the second, as loom may truncate it) and held by no other
// row. One found is adopted: its ID is stored on the row and every key is kept,
// since Weaver can't tell which the session carries. None found and create nil
// or LookupOnly: nothing happens. None found and any other create: Start's
// checks run for create (a failed one returns its keyed error) and loom is
// asked again, on the same row under its title and workspace, with a new key,
// recorded as pending before the create is sent:
//   - answered: the new key becomes the row's and every earlier key is revoked;
//   - refused 409: the new key is revoked and loom looked up once more, a
//     session found then being adopted; none found fails with loom_rejected;
//   - never connected: the new key is revoked, and errStartNotSent returned;
//   - no clear answer: the new key stays pending, and errStartUnconfirmed
//     returned;
//   - refused otherwise: the new key is revoked.
//
// A revoked new key leaves the pending list.
//
// When create continues the item's branch (create.In.ContinueBranch), the
// create sends it, and the branch's open pull request moves to the row once
// loom has the session by any of these paths: created again, or adopted (a
// LookupOnly create included). With create nil nothing moves: a row's branch
// is unknown until loom reports it, so Weaver can't tell whether the start
// continued.
//
// A failed lookup, the first or the one after a 409, returns
// errLookupUnsupported for a loom without the lookup, else errLookupFailed
// joined to loom's keyed error. A session loom has but the row failed to record
// returns errStartUnconfirmed, so the next try looks it up again. No session
// is ever killed.
func (s *AgentSessionService) ConfirmStart(ctx context.Context, row *model.LoomSession, create *ConfirmCreate) (adopted bool, err error) {
	if !s.Enabled() {
		return false, errLoomNotConfigured()
	}
	adopted, err = s.confirm(ctx, row, create)
	if adopted || err != nil {
		// Neither means loom has nothing and nothing was asked of it.
		s.recordRow(ctx, "session.start_confirmed", model.ServerLogTriggerQueuedStart, row, startedBy(row), err)
	}
	return adopted, err
}

// confirm is ConfirmStart's work.
func (s *AgentSessionService) confirm(ctx context.Context, row *model.LoomSession, create *ConfirmCreate) (bool, error) {
	loomID, err := s.findStarted(ctx, row)
	if err != nil {
		return false, err
	}
	if loomID != nil {
		if err := s.adopt(ctx, row, *loomID); err != nil {
			return false, err
		}
		if create != nil && create.In.ContinueBranch {
			s.takeAdoptedPullRequest(ctx, row)
		}
		return true, nil
	}
	if create == nil || create.LookupOnly {
		return false, nil
	}
	return s.createAgain(ctx, row, create)
}

// DiscardUnconfirmed drops a marked row loom never confirmed: it revokes the
// row's key and every pending key, then deletes the row. Failures are logged.
// It runs on a context detached from ctx's cancellation, as undoStart does.
func (s *AgentSessionService) DiscardUnconfirmed(ctx context.Context, row *model.LoomSession) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)
	defer cancel()
	s.revokeKeys(ctx, row)
	if err := s.sessions.Delete(ctx, row.ID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("deleting an unconfirmed agent session")
		return
	}
	s.recordRow(ctx, "session.start_discarded", model.ServerLogTriggerQueuedStart, row, startedBy(row), nil)
}

// findStarted returns the ID of the loom session row's start made, or nil when
// loom has none: of the sessions with the row's workspace and title, those
// created no earlier than the row's created_at truncated to the second and
// held by no other row, the earliest created (the lower ID on a tie).
func (s *AgentSessionService) findStarted(ctx context.Context, row *model.LoomSession) (*int64, error) {
	found, err := s.loom.FindSessions(ctx, row.LoomWorkspace, row.Title)
	if err != nil {
		if errors.Is(err, loom.ErrLookupUnsupported) {
			return nil, fmt.Errorf("%w: %w", errLookupUnsupported, errLoomUnreachable())
		}
		return nil, fmt.Errorf("%w: %w", errLookupFailed, loomError(err))
	}
	since := row.CreatedAt.Truncate(time.Second)
	var best *loom.FoundSession
	for i := range found {
		c := &found[i]
		if c.CreatedAt.Before(since) {
			continue
		}
		if best != nil && (c.CreatedAt.After(best.CreatedAt) || (c.CreatedAt.Equal(best.CreatedAt) && c.ID > best.ID)) {
			continue
		}
		held, err := s.sessions.LoomSessionIDHeld(ctx, c.ID, row.ID)
		if err != nil {
			return nil, fmt.Errorf("checking whether loom session %d is taken: %w", c.ID, err)
		}
		if !held {
			best = c
		}
	}
	if best == nil {
		return nil, nil
	}
	return &best.ID, nil
}

// adopt stores loomID on row, leaving every key as it is.
func (s *AgentSessionService) adopt(ctx context.Context, row *model.LoomSession, loomID int64) error {
	if err := s.sessions.SetLoomSessionID(ctx, row.ID, loomID); err != nil {
		return fmt.Errorf("%w: recording the found loom session id: %w", errStartUnconfirmed, err)
	}
	row.LoomSessionID = &loomID
	return nil
}

// takeAdoptedPullRequest moves the open pull request of the branch an adopted
// continuing start runs on to row's session. The adopted session was created
// by an earlier try, whose branch pick isn't kept, so it is picked again from
// the row's repository. A failed pick is logged: the session is adopted
// either way. When the row's branch is known and isn't the picked one (a newer
// session of the item pushed another), nothing moves: the pull request would
// go to a session on another branch.
func (s *AgentSessionService) takeAdoptedPullRequest(ctx context.Context, row *model.LoomSession) {
	if row.SourceRepositoryID == nil {
		return
	}
	cont, err := s.continueBranch(ctx, row.WorkItemID, *row.SourceRepositoryID)
	if err != nil {
		log.Ctx(ctx).Warn().Err(err).Str("loom_session_row", row.ID.String()).
			Msg("finding the adopted start's pull request to move to its session")
		return
	}
	if cont != nil && cont.PullRequest != nil && row.Branch != nil && *row.Branch != "" && *row.Branch != cont.Branch {
		log.Ctx(ctx).Warn().Str("loom_session_row", row.ID.String()).Str("branch", *row.Branch).
			Str("continued_branch", cont.Branch).Str("pull_request_id", cont.PullRequest.ID.String()).
			Msg("the adopted start runs on another branch; leaving the continued branch's pull request where it is")
		return
	}
	s.takePullRequest(ctx, row, cont)
}

// createAgain runs Start's checks for create and asks loom to create the
// session on row, under the row's title and workspace, with a new key; see
// ConfirmStart.
func (s *AgentSessionService) createAgain(ctx context.Context, row *model.LoomSession, create *ConfirmCreate) (bool, error) {
	plan, err := s.planStart(ctx, create.Info, create.ProjectKey, create.ItemNumber, create.In)
	if err != nil {
		return false, err
	}
	// The row keeps the model and effort its first try sent; the re-plan may
	// see an agent edited since, and the row must stay true to the session.
	plan.model, plan.effort = deref(row.Model), deref(row.Effort)
	key, secret, err := s.mintAgentKey(ctx, plan)
	if err != nil {
		return false, err
	}
	// Record the key before loom can hold it: a try that dies mid-create
	// leaves the next try a session carrying it, which it adopts.
	if err := s.sessions.AddPendingKey(ctx, row.ID, key.ID); err != nil {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)
		defer cancel()
		s.revoke(cctx, key.ID)
		return false, fmt.Errorf("recording the agent key of a start being confirmed: %w", err)
	}
	row.PendingKeyIDs = append(slices.Clone(row.PendingKeyIDs), key.ID)
	loomID, err := s.createInLoom(ctx, plan, row, secret)
	if err == nil {
		if err := s.takeCreated(ctx, row, loomID, key.ID); err != nil {
			return false, err
		}
		s.takePullRequest(ctx, row, plan.continued)
		return true, nil
	}

	// The writes below run on a context the create's deadline has not spent:
	// a create cut short by it fails most often.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)
	defer cancel()
	var rej *loom.RejectedError
	switch {
	case errors.As(err, &rej) && rej.Status == 409:
		// Loom refuses a taken title: an earlier attempt may have landed late.
		s.dropPending(cctx, row, key.ID)
		found, ferr := s.findStarted(ctx, row)
		if ferr != nil {
			return false, ferr
		}
		if found == nil {
			return false, loomError(err)
		}
		if err := s.adopt(cctx, row, *found); err != nil {
			return false, err
		}
		s.takePullRequest(cctx, row, plan.continued)
		return true, nil
	case errors.Is(err, loom.ErrNotSent):
		s.dropPending(cctx, row, key.ID)
		return false, fmt.Errorf("%w: %w", errStartNotSent, loomError(err))
	case errors.Is(err, loom.ErrUnreachable):
		// The session may carry this key: it stays pending beside the earlier ones.
		return false, fmt.Errorf("%w: %w", errStartUnconfirmed, loomError(err))
	}
	s.dropPending(cctx, row, key.ID)
	return false, loomError(err)
}

// takeCreated records an answered create on row: loomID, and keyID (pending
// since before the create) as the row's key, revoking every earlier key. A
// failed write leaves keyID pending, so it is revoked with the others when the
// session ends.
func (s *AgentSessionService) takeCreated(ctx context.Context, row *model.LoomSession, loomID int64, keyID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agentCleanupTimeout)
	defer cancel()
	if err := s.sessions.SetLoomSessionID(ctx, row.ID, loomID); err != nil {
		// Loom has the session; the next try's lookup finds it.
		return fmt.Errorf("%w: recording the loom session id: %w", errStartUnconfirmed, err)
	}
	row.LoomSessionID = &loomID
	if err := s.sessions.SetAPIKey(ctx, row.ID, keyID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).
			Msg("recording the agent key of a confirmed start; keeping every key until the session ends")
		return nil
	}
	earlier := *row
	earlier.PendingKeyIDs = withoutKey(row.PendingKeyIDs, keyID) // the session's own key is never revoked
	row.APIKeyID = &keyID
	s.revokeKeys(ctx, &earlier)
	if err := s.sessions.ClearPendingKeys(ctx, row.ID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Msg("clearing a confirmed start's revoked keys")
		return nil
	}
	row.PendingKeyIDs = nil
	return nil
}

// dropPending revokes keyID, a new key loom never took, and removes it from
// row's pending keys. A key that can't be revoked stays pending, so it is
// revoked with the others when the session ends; failures are logged.
func (s *AgentSessionService) dropPending(ctx context.Context, row *model.LoomSession, keyID uuid.UUID) {
	if err := s.keyRevoker.DeleteByID(ctx, keyID); err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("api_key_id", keyID.String()).Msg("revoking an agent key loom never took; it stays pending")
		return
	}
	if err := s.sessions.RemovePendingKey(ctx, row.ID, keyID); err != nil {
		log.Ctx(ctx).Error().Err(err).Str("loom_session_row", row.ID.String()).Str("api_key_id", keyID.String()).
			Msg("removing a revoked agent key from a start's pending keys")
		return
	}
	row.PendingKeyIDs = withoutKey(row.PendingKeyIDs, keyID)
}

// withoutKey returns a copy of keys without keyID.
func withoutKey(keys []uuid.UUID, keyID uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(keys))
	for _, k := range keys {
		if k != keyID {
			out = append(out, k)
		}
	}
	return out
}
