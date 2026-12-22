-- Links between work items and copied GitHub issues. A link outlives its
-- repository's assignment to the item's project; it goes with the item or the issue.
CREATE TABLE work_item_github_issues (
    work_item_id    UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    github_issue_id UUID NOT NULL REFERENCES github_issues(id) ON DELETE CASCADE,
    created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (work_item_id, github_issue_id)
);
CREATE INDEX idx_work_item_github_issues_issue ON work_item_github_issues (github_issue_id);
