-- Loom's push block for the session's branch (loom pushes on commit and reports it): the last
-- head it pushed and when, and its latest push failure and when. Filled from each read of loom's
-- session: a read that lacks a value keeps the stored one (loom forgets them when its daemon
-- restarts), a successful push clears the stored failure, and an ended row never changes. A new
-- loom_push_head is what requests a mirror sync of the session's repository. These are loom's
-- reports; pushed_at and pushed_head (000103) stay what Weaver's own Push recorded.
ALTER TABLE loom_sessions
    ADD COLUMN loom_push_head     TEXT,
    ADD COLUMN loom_push_at       TIMESTAMPTZ,
    ADD COLUMN loom_push_error    TEXT,
    ADD COLUMN loom_push_error_at TIMESTAMPTZ;
