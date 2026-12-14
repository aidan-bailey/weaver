-- The item checks (ADEVT-628): a queue of work items whose checks are due, and
-- the findings a check reports about pairs of items.
--
-- item_check_queue has one row per work item a change has touched. due_at is
-- set by a mark and cleared by a finished check, only while seq is unchanged,
-- so a change made during the check stays queued. attempts, next_attempt_at
-- and last_error are the retry backoff; leased_until is the worker's lease.
CREATE TABLE item_check_queue (
    work_item_id    UUID PRIMARY KEY REFERENCES work_items(id) ON DELETE CASCADE,
    seq             BIGINT NOT NULL DEFAULT 0,
    due_at          TIMESTAMPTZ,
    first_change_at TIMESTAMPTZ,
    leased_until    TIMESTAMPTZ,
    attempts        INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ,
    input_hash      TEXT,
    checked_at      TIMESTAMPTZ,
    last_error      TEXT
);
CREATE INDEX idx_item_check_queue_due ON item_check_queue (due_at) WHERE due_at IS NOT NULL;

-- item_findings has one row per (kind, item_a, item_b). Subject-only kinds
-- (stale, self_stale) store the subject as item_a and the other item as
-- item_b, and self_stale has item_b = item_a. Both-ways kinds (duplicate,
-- overlap, conflict) store the two items in UUID order, so either side's
-- report lands on the same row. reported_by_a and reported_by_b say whose
-- latest check reported it.
-- Work items are soft-deleted (deleted_at), so the cascade on item_a_id and
-- item_b_id never fires for them; findings naming a deleted item are deleted
-- in code.
CREATE TABLE item_findings (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    UUID NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('duplicate', 'overlap', 'conflict', 'stale', 'self_stale')),
    item_a_id     UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    item_b_id     UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    statement_a   TEXT NOT NULL,
    statement_b   TEXT NOT NULL,
    explanation   TEXT NOT NULL,
    confidence    TEXT NOT NULL CHECK (confidence IN ('high', 'medium')),
    reported_by_a BOOLEAN NOT NULL DEFAULT false,
    reported_by_b BOOLEAN NOT NULL DEFAULT false,
    dismissed_at  TIMESTAMPTZ,
    dismissed_by  UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, item_a_id, item_b_id),
    CHECK (kind NOT IN ('duplicate', 'overlap', 'conflict') OR item_a_id < item_b_id),
    CHECK ((kind = 'self_stale') = (item_a_id = item_b_id)),
    CHECK (kind IN ('duplicate', 'overlap', 'conflict') OR NOT reported_by_b)
);
CREATE INDEX idx_item_findings_a ON item_findings (item_a_id);
CREATE INDEX idx_item_findings_b ON item_findings (item_b_id);
