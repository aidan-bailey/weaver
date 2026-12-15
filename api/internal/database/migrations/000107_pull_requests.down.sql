DROP TABLE pull_request_events;
DROP TABLE pull_request_comments;
DROP TABLE pull_request_work_items;
DROP TABLE pull_requests;
ALTER TABLE source_repositories DROP COLUMN pull_request_counter;
