package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/aidan-bailey/weaver/internal/loom"
	"github.com/aidan-bailey/weaver/internal/model"
)

// LoomMemorySyncKeyName names the Loom Agent's API key that loom's memory
// sync uses. Each API start mints a new one and, once loom holds it, revokes
// the agent's other keys of this name.
const LoomMemorySyncKeyName = "loom memory sync"

const (
	loomWeaverMinBackoff    = time.Second
	loomWeaverMaxBackoff    = 30 * time.Second
	loomWeaverRevokeTimeout = 10 * time.Second
)

// LoomWeaverClient gives loom Weaver's origin and the memory sync key
// (*loom.Client).
type LoomWeaverClient interface {
	ConnectWeaver(ctx context.Context, weaverURL, apiKey string) error
}

// LoomWeaverKeys lists and revokes the Loom Agent's user keys
// (*repository.APIKeyRepository).
type LoomWeaverKeys interface {
	ListByUserID(ctx context.Context, userID uuid.UUID) ([]model.APIKey, error)
	DeleteByID(ctx context.Context, id uuid.UUID) error
}

// LoomWeaverDeps are the collaborators of LoomWeaverConnector. Sleep waits d
// or until ctx ends, then returning ctx's error; it defaults to a timer.
type LoomWeaverDeps struct {
	Loom           LoomWeaverClient
	Users          AgentUsers
	KeyMinter      AgentKeyMinter
	Keys           LoomWeaverKeys
	AgentUserEmail string // LOOM_AGENT_USER
	WeaverURL      string // LOOM_AGENT_WEAVER_URL: Weaver's origin as loom reaches it
	Sleep          func(ctx context.Context, d time.Duration) error
}

// LoomWeaverConnector gives loom the Weaver URL and a long-lived read+write
// key of the Loom Agent user, which loom's memory sync calls Weaver with
// (loom's PUT /api/v1/weaver). Only the API runs it, once per start: two
// processes would revoke each other's keys.
type LoomWeaverConnector struct {
	loom       LoomWeaverClient
	users      AgentUsers
	keyMinter  AgentKeyMinter
	keys       LoomWeaverKeys
	agentEmail string
	weaverURL  string
	sleep      func(ctx context.Context, d time.Duration) error
}

// NewLoomWeaverConnector creates a LoomWeaverConnector.
func NewLoomWeaverConnector(d LoomWeaverDeps) *LoomWeaverConnector {
	sleep := d.Sleep
	if sleep == nil {
		sleep = sleepCtx
	}
	return &LoomWeaverConnector{
		loom: d.Loom, users: d.Users, keyMinter: d.KeyMinter, keys: d.Keys,
		agentEmail: d.AgentUserEmail, weaverURL: d.WeaverURL, sleep: sleep,
	}
}

// sleepCtx waits d, or returns ctx's error once it ends first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// mintedKey is the key this start minted. It is kept across retries, so a
// retry re-sends the same key: a PUT loom stored but whose answer was lost
// leaves no second key behind.
type mintedKey struct {
	id     uuid.UUID
	userID uuid.UUID
	secret string
}

// Run delivers the URL and a new key to loom, retrying with backoff (1 s,
// doubling to 30 s) until loom answers 2xx or ctx ends, and returns nil once
// loom holds the key. A failure loom may get over (it is down, a 5xx, a 401
// or a 404) and a missing or inactive agent user are retried; a 400 is not,
// since the URL and key it refused are fixed for the process, and its key is
// revoked. Once delivered, the agent's previous memory sync keys are revoked:
// after, not before, because loom pauses its sync on a 401. Neither a log
// line nor the returned error carries the key.
func (c *LoomWeaverConnector) Run(ctx context.Context) error {
	var key mintedKey
	delay := loomWeaverMinBackoff
	for {
		err := c.attempt(ctx, &key)
		if err == nil {
			c.revokePrevious(ctx, key)
			log.Ctx(ctx).Info().Str("url", c.weaverURL).Msg("gave loom the weaver URL and memory sync key")
			return nil
		}
		var rej *loom.RejectedError
		if errors.As(err, &rej) && rej.Status == http.StatusBadRequest {
			c.revoke(ctx, key.id)
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		log.Ctx(ctx).Warn().Err(err).Dur("retry_in", delay).Msg("could not give loom its memory sync key; retrying")
		if err := c.sleep(ctx, delay); err != nil {
			return err
		}
		delay = min(delay*2, loomWeaverMaxBackoff)
	}
}

// attempt mints the key unless this start already has one, then sends it.
func (c *LoomWeaverConnector) attempt(ctx context.Context, key *mintedKey) error {
	if key.secret == "" {
		u, err := c.users.GetByEmail(ctx, c.agentEmail)
		if errors.Is(err, model.ErrNotFound) {
			return fmt.Errorf("the loom agent user %s was not found", c.agentEmail)
		}
		if err != nil {
			return fmt.Errorf("looking up the loom agent user: %w", err)
		}
		if !u.IsActive {
			return fmt.Errorf("the loom agent user %s is inactive", c.agentEmail)
		}
		k, secret, err := c.keyMinter.CreateAPIKey(ctx, u.ID, LoomMemorySyncKeyName,
			[]string{model.PermissionRead, model.PermissionWrite}, nil)
		if err != nil {
			return fmt.Errorf("minting the memory sync key: %w", err)
		}
		*key = mintedKey{id: k.ID, userID: u.ID, secret: secret}
	}
	if err := c.loom.ConnectWeaver(ctx, c.weaverURL, key.secret); err != nil {
		return fmt.Errorf("giving loom the memory sync key: %w", err)
	}
	return nil
}

// revokePrevious revokes the agent's memory sync keys other than key: the
// previous start's, and any a start left undelivered. A failure is logged;
// loom already holds the new key. It runs on a context detached from ctx's
// cancellation, so a shutdown starting now cannot leave the old key valid.
func (c *LoomWeaverConnector) revokePrevious(ctx context.Context, key mintedKey) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loomWeaverRevokeTimeout)
	defer cancel()
	keys, err := c.keys.ListByUserID(ctx, key.userID)
	if err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("listing the loom agent's keys to revoke the previous memory sync key")
		return
	}
	for _, k := range keys {
		if k.Name == LoomMemorySyncKeyName && k.ID != key.id {
			c.revoke(ctx, k.ID)
		}
	}
}

// revoke deletes a key, logging a failure.
func (c *LoomWeaverConnector) revoke(ctx context.Context, id uuid.UUID) {
	if err := c.keys.DeleteByID(ctx, id); err != nil && !errors.Is(err, model.ErrNotFound) {
		log.Ctx(ctx).Error().Err(err).Str("api_key_id", id.String()).Msg("revoking a memory sync key")
	}
}
