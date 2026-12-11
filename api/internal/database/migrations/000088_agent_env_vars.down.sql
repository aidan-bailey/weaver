DROP INDEX IF EXISTS idx_loom_sessions_api_key;
ALTER TABLE loom_sessions DROP COLUMN IF EXISTS env_names;
DROP TABLE IF EXISTS agent_env_defaults;
DROP TABLE IF EXISTS agent_env_vars;
