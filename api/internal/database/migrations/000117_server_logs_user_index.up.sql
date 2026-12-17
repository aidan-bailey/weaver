-- The Logs page's user filter (user_id = $n, newest first by id), like the
-- key, session and conversation filters 000100 indexed.
CREATE INDEX idx_server_logs_user ON server_logs (user_id, id) WHERE user_id IS NOT NULL;
