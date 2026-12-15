-- assistant_screens (ADEVT-875): a screen an assistant agent showed beside its
-- chat with show_screen. A chat holds up to 100, numbered 1, 2, 3 ... in the
-- order shown; New chat deletes them and deleting the chat cascades.
CREATE TABLE assistant_screens (
    id              UUID PRIMARY KEY,           -- UUIDv7
    conversation_id UUID NOT NULL REFERENCES assistant_conversations(id) ON DELETE CASCADE,
    number          INT  NOT NULL,              -- 1, 2, 3 ... per chat
    title           TEXT NOT NULL,
    html            TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (conversation_id, number)
);
