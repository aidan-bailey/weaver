-- The model and effort Weaver asked loom to launch the session with, from the
-- Start dialog; null when it sent none (loom's workspace setting applied).
-- Loom's session reports neither, so Weaver keeps what it sent.
ALTER TABLE loom_sessions
    ADD COLUMN model TEXT,
    ADD COLUMN effort TEXT;
