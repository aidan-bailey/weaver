DROP INDEX IF EXISTS idx_loom_sessions_wait_due;
ALTER TABLE loom_sessions DROP COLUMN IF EXISTS wait_since, DROP COLUMN IF EXISTS wait_notified_at;
ALTER TABLE assistant_conversations DROP COLUMN IF EXISTS attention_notified_at;
DROP TABLE IF EXISTS push_vapid_keys;
DROP TABLE IF EXISTS push_subscriptions;
