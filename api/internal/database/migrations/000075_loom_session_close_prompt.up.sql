ALTER TABLE loom_sessions
    ADD COLUMN close_prompt          TEXT,
    ADD COLUMN close_prompt_sent_at  TIMESTAMPTZ,
    ADD COLUMN close_prompt_since    TEXT;
