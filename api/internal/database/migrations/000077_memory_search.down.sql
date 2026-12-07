DROP INDEX IF EXISTS idx_memory_file_versions_search;
ALTER TABLE memory_file_versions DROP COLUMN IF EXISTS search_vector;
