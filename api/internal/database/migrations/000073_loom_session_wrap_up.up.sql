ALTER TABLE loom_sessions
    ADD COLUMN close_wrap_up_sent_at TIMESTAMPTZ,
    ADD COLUMN close_wrap_up_since   TEXT,
    ADD COLUMN close_skip_wrap_up    BOOLEAN NOT NULL DEFAULT false;
