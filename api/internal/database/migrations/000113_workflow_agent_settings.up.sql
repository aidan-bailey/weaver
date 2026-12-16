-- A workflow can let an agent move the items it works on, and can name the
-- status an item moves to when its pull request merges (NULL: none).
ALTER TABLE workflows ADD COLUMN agent_moves_items BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE workflows ADD COLUMN merged_status TEXT;
