-- Where a session's work went, as loom's reads and Weaver's own Land and Push
-- actions report it. head_commit, ahead (the commits ahead of the base branch,
-- counted at ahead_head), pr_number and pr_url are filled from each read of
-- loom's session and kept when a later read lacks them. landed_base,
-- landed_head and landed_at are filled by Land. pushed_at is filled by Push,
-- and pushed_head is the head a later read showed once the push had settled.
-- All are null until set, and frozen once the row ends. The session's branch
-- is 000101_loom_session_merge's column, written once.
ALTER TABLE loom_sessions
    ADD COLUMN head_commit TEXT,
    ADD COLUMN ahead       INTEGER,
    ADD COLUMN ahead_head  TEXT,
    ADD COLUMN pr_number   INTEGER,
    ADD COLUMN pr_url      TEXT,
    ADD COLUMN landed_base TEXT,
    ADD COLUMN landed_head TEXT,
    ADD COLUMN landed_at   TIMESTAMPTZ,
    ADD COLUMN pushed_at   TIMESTAMPTZ,
    ADD COLUMN pushed_head TEXT;
