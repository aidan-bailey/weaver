DROP INDEX IF EXISTS idx_memory_facts_unembedded;
DROP INDEX IF EXISTS idx_memory_facts_search;
ALTER TABLE memory_facts
    DROP CONSTRAINT IF EXISTS memory_facts_embedding_pair,
    DROP COLUMN IF EXISTS embedding_model,
    DROP COLUMN IF EXISTS embedding,
    DROP COLUMN IF EXISTS search_vector;
