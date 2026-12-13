-- What the session has used, as loom last reported it (its Session object's
-- usage block, in model.LoomSessionUsage's shape): cost at API list prices,
-- tokens and the estimated plan share. Null until loom first reports one; kept
-- when a later read has none, and frozen once the row ends (the final cost).
ALTER TABLE loom_sessions ADD COLUMN usage JSONB;
