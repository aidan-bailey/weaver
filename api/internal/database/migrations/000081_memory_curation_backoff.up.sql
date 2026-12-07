-- Memory curation backoff (ADEVT-88): how many drafts in a row failed for a
-- repository. The curation worker defers a repository whose draft fails by a
-- delay that grows with this count; a successful draft or an ingest resets it.
ALTER TABLE memory_graph_repos ADD COLUMN curation_failures INTEGER NOT NULL DEFAULT 0;
