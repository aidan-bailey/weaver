package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/aidan-bailey/weaver/internal/model"
)

// PushRepository persists the devices Web Push sends to (push_subscriptions)
// and the instance's one VAPID key pair (push_vapid_keys).
type PushRepository struct {
	db *sql.DB
}

// NewPushRepository creates a PushRepository.
func NewPushRepository(db *sql.DB) *PushRepository {
	return &PushRepository{db: db}
}

const pushSubscriptionColumns = `id, user_id, endpoint, p256dh, auth, user_agent, created_at, last_success_at`

// An endpoint names one device's browser, so storing it again, even for
// another user, takes the row over: the new keys and owner, and updated_at
// moved to now. The row keeps its id and created_at.
const upsertPushSubscriptionQuery = `
	INSERT INTO push_subscriptions (user_id, endpoint, p256dh, auth, user_agent)
	VALUES ($1, $2, $3, $4, $5)
	ON CONFLICT (endpoint) DO UPDATE SET user_id = EXCLUDED.user_id, p256dh = EXCLUDED.p256dh,
		auth = EXCLUDED.auth, user_agent = EXCLUDED.user_agent, updated_at = now()
	RETURNING id, created_at`

// Ordered by updated_at, not created_at: a device that moves from another user
// keeps its old created_at and must not be the row the prune drops.
const prunePushSubscriptionsQuery = `
	DELETE FROM push_subscriptions
	WHERE user_id = $1
	  AND id NOT IN (
		SELECT id FROM push_subscriptions WHERE user_id = $1
		ORDER BY updated_at DESC, id DESC LIMIT $2)`

const getPushSubscriptionQuery = `SELECT ` + pushSubscriptionColumns + `
	FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`

const listPushSubscriptionsQuery = `SELECT ` + pushSubscriptionColumns + `
	FROM push_subscriptions WHERE user_id = $1 ORDER BY created_at, id`

const deletePushSubscriptionQuery = `DELETE FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`

const deletePushSubscriptionByIDQuery = `DELETE FROM push_subscriptions WHERE id = $1`

const markPushSubscriptionSuccessQuery = `UPDATE push_subscriptions SET last_success_at = $2 WHERE id = $1`

const ensurePushKeysQuery = `
	INSERT INTO push_vapid_keys (public_key, private_key) VALUES ($1, $2)
	ON CONFLICT (singleton) DO NOTHING`

const getPushKeysQuery = `SELECT public_key, private_key FROM push_vapid_keys`

func scanPushSubscription(s interface{ Scan(dest ...any) error }, sub *model.PushSubscription) error {
	var last sql.NullTime
	if err := s.Scan(&sub.ID, &sub.UserID, &sub.Endpoint, &sub.P256dh, &sub.Auth, &sub.UserAgent, &sub.CreatedAt, &last); err != nil {
		return err
	}
	sub.CreatedAt = sub.CreatedAt.UTC()
	sub.LastSuccessAt = nil
	if last.Valid {
		t := last.Time.UTC()
		sub.LastSuccessAt = &t
	}
	return nil
}

// UpsertSubscription stores sub by endpoint: the same endpoint again takes the
// new keys, user agent and owner, and updated_at = now(). It fills sub.ID and
// sub.CreatedAt (those of the existing row on a conflict).
func (r *PushRepository) UpsertSubscription(ctx context.Context, sub *model.PushSubscription) error {
	err := r.db.QueryRowContext(ctx, upsertPushSubscriptionQuery,
		sub.UserID, sub.Endpoint, sub.P256dh, sub.Auth, sub.UserAgent).Scan(&sub.ID, &sub.CreatedAt)
	if err != nil {
		return fmt.Errorf("storing push subscription: %w", err)
	}
	sub.CreatedAt = sub.CreatedAt.UTC()
	return nil
}

// PruneSubscriptions keeps the user's `keep` most recently stored rows
// (updated_at DESC, id DESC).
func (r *PushRepository) PruneSubscriptions(ctx context.Context, userID uuid.UUID, keep int) error {
	if _, err := r.db.ExecContext(ctx, prunePushSubscriptionsQuery, userID, keep); err != nil {
		return fmt.Errorf("pruning push subscriptions: %w", err)
	}
	return nil
}

// GetSubscription returns the user's device with this endpoint, or
// model.ErrNotFound.
func (r *PushRepository) GetSubscription(ctx context.Context, userID uuid.UUID, endpoint string) (*model.PushSubscription, error) {
	var sub model.PushSubscription
	err := scanPushSubscription(r.db.QueryRowContext(ctx, getPushSubscriptionQuery, userID, endpoint), &sub)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("getting push subscription: %w", err)
	}
	return &sub, nil
}

// ListSubscriptions returns the user's devices, oldest first.
func (r *PushRepository) ListSubscriptions(ctx context.Context, userID uuid.UUID) ([]model.PushSubscription, error) {
	rows, err := r.db.QueryContext(ctx, listPushSubscriptionsQuery, userID)
	if err != nil {
		return nil, fmt.Errorf("listing push subscriptions: %w", err)
	}
	defer rows.Close()
	var subs []model.PushSubscription
	for rows.Next() {
		var sub model.PushSubscription
		if err := scanPushSubscription(rows, &sub); err != nil {
			return nil, fmt.Errorf("scanning push subscription: %w", err)
		}
		subs = append(subs, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing push subscriptions: %w", err)
	}
	return subs, nil
}

// DeleteSubscription removes the user's device with this endpoint; it is nil
// when there is none, and another user's device with that endpoint stays.
func (r *PushRepository) DeleteSubscription(ctx context.Context, userID uuid.UUID, endpoint string) error {
	if _, err := r.db.ExecContext(ctx, deletePushSubscriptionQuery, userID, endpoint); err != nil {
		return fmt.Errorf("deleting push subscription: %w", err)
	}
	return nil
}

// DeleteSubscriptionByID removes one device by id (the push service said it is gone).
func (r *PushRepository) DeleteSubscriptionByID(ctx context.Context, id uuid.UUID) error {
	if _, err := r.db.ExecContext(ctx, deletePushSubscriptionByIDQuery, id); err != nil {
		return fmt.Errorf("deleting push subscription: %w", err)
	}
	return nil
}

// MarkSubscriptionSuccess records the time a push to the device was accepted.
func (r *PushRepository) MarkSubscriptionSuccess(ctx context.Context, id uuid.UUID, at time.Time) error {
	if _, err := r.db.ExecContext(ctx, markPushSubscriptionSuccessQuery, id, at.UTC()); err != nil {
		return fmt.Errorf("marking push subscription success: %w", err)
	}
	return nil
}

// EnsureKeys stores the pair unless one exists, then returns the stored pair.
func (r *PushRepository) EnsureKeys(ctx context.Context, publicKey, privateKeyEnc string) (string, string, error) {
	if _, err := r.db.ExecContext(ctx, ensurePushKeysQuery, publicKey, privateKeyEnc); err != nil {
		return "", "", fmt.Errorf("storing push key pair: %w", err)
	}
	return r.GetKeys(ctx)
}

// GetKeys returns the stored key pair, or model.ErrNotFound when none exists.
func (r *PushRepository) GetKeys(ctx context.Context) (publicKey, privateKeyEnc string, err error) {
	err = r.db.QueryRowContext(ctx, getPushKeysQuery).Scan(&publicKey, &privateKeyEnc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", model.ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("getting push key pair: %w", err)
	}
	return publicKey, privateKeyEnc, nil
}
