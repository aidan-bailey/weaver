-- ADEVT-921: an item chat's stored verdict from the background judgement of its
-- last turn (needs_you, done or stopped), a one-line gist and when the judged
-- turn ended. attention_turn counts the turns that start: every reply, New chat,
-- close and run bumps it and drops the verdict, and a judgement is stored only
-- while the turn it judged is still the current one, so a late answer for an
-- old turn never lands after the user has already moved on.
ALTER TABLE assistant_conversations
    ADD COLUMN attention_verdict TEXT NULL CHECK (attention_verdict IN ('needs_you', 'done', 'stopped')),
    ADD COLUMN attention_gist TEXT NULL,
    ADD COLUMN attention_at TIMESTAMPTZ NULL,
    ADD COLUMN attention_turn BIGINT NOT NULL DEFAULT 0;
