-- Fact search (ADEVT-90): keyword and meaning search over the facts copy.
ALTER TABLE memory_facts
    ADD COLUMN search_vector tsvector GENERATED ALWAYS AS (to_tsvector('english', fact)) STORED,
    ADD COLUMN embedding vector(768),
    ADD COLUMN embedding_model TEXT,
    ADD CONSTRAINT memory_facts_embedding_pair CHECK ((embedding IS NULL) = (embedding_model IS NULL));
CREATE INDEX idx_memory_facts_search ON memory_facts USING gin (search_vector);
CREATE INDEX idx_memory_facts_unembedded ON memory_facts (created_at) WHERE embedding IS NULL;
