ALTER TABLE loom_sessions
    DROP COLUMN IF EXISTS branch,
    DROP COLUMN IF EXISTS head_commit,
    DROP COLUMN IF EXISTS ahead,
    DROP COLUMN IF EXISTS ahead_head,
    DROP COLUMN IF EXISTS pr_number,
    DROP COLUMN IF EXISTS pr_url,
    DROP COLUMN IF EXISTS landed_base,
    DROP COLUMN IF EXISTS landed_head,
    DROP COLUMN IF EXISTS landed_at,
    DROP COLUMN IF EXISTS pushed_at,
    DROP COLUMN IF EXISTS pushed_head;
