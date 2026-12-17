CREATE TABLE push_subscriptions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    endpoint        TEXT NOT NULL UNIQUE,
    p256dh          TEXT NOT NULL,
    auth            TEXT NOT NULL,
    user_agent      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_success_at TIMESTAMPTZ
);
CREATE INDEX idx_push_subscriptions_user ON push_subscriptions(user_id, updated_at);

-- One row, ever: the instance's VAPID key pair. The private key is encrypted.
CREATE TABLE push_vapid_keys (
    singleton   BOOLEAN PRIMARY KEY DEFAULT true CHECK (singleton),
    public_key  TEXT NOT NULL,
    private_key TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE loom_sessions ADD COLUMN wait_since TIMESTAMPTZ, ADD COLUMN wait_notified_at TIMESTAMPTZ;
-- Nothing already waiting buzzes on deploy.
UPDATE loom_sessions SET wait_since = now(), wait_notified_at = now()
 WHERE ended_at IS NULL AND (session_group = 'needs_you' OR (session_group = 'your_turn' AND verdict = 'done'));
CREATE INDEX idx_loom_sessions_wait_due ON loom_sessions (wait_since)
 WHERE wait_since IS NOT NULL AND wait_notified_at IS NULL;

ALTER TABLE assistant_conversations ADD COLUMN attention_notified_at TIMESTAMPTZ;
UPDATE assistant_conversations SET attention_notified_at = now() WHERE attention_verdict IS NOT NULL;
