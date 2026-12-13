-- Weaver's copy of the design document and plan a loom agent session wrote: one row per document,
-- replaced as it changes. The body is in object storage at storage_key.
CREATE TABLE loom_session_documents (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    loom_session_row_id UUID NOT NULL REFERENCES loom_sessions(id) ON DELETE CASCADE,
    kind                TEXT NOT NULL CHECK (kind IN ('design', 'plan')),
    path                TEXT NOT NULL,
    title               TEXT NOT NULL DEFAULT '',
    flow_plan           TEXT NOT NULL,
    loom_updated_at     TIMESTAMPTZ,
    cut                 BOOLEAN NOT NULL DEFAULT false,
    bytes               BIGINT NOT NULL DEFAULT 0,
    storage_key         TEXT NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (loom_session_row_id, kind, path)
);
