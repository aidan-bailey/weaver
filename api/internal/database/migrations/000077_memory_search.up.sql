-- Memory search (ADEVT-231): full-text search over every version. Only the
-- first 100,000 characters are indexed: past the 1 MB tsvector limit,
-- to_tsvector raises and the memory write itself would fail
-- (docs/superpowers/specs/2026-12-06-memory-search-design.md).
ALTER TABLE memory_file_versions ADD COLUMN search_vector tsvector
    GENERATED ALWAYS AS (to_tsvector('english', left(coalesce(content, ''), 100000))) STORED;
CREATE INDEX idx_memory_file_versions_search ON memory_file_versions USING GIN (search_vector);
