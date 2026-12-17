-- Undo 000121: only the row with the seed's fixed id, so an admin's agent of the key
-- epic-runner, which the up skipped, survives a rollback. Comments, chats, runs, sessions,
-- queued starts and transition actions reference an agent with no delete action, so a row that
-- any of them names can't be removed: it is soft-deleted, as the admin's own delete does.
DO $$
BEGIN
    DELETE FROM assistant_agents WHERE id = '4b052c12-8b56-4851-9b65-8617a9883aea';
EXCEPTION WHEN foreign_key_violation THEN
    UPDATE assistant_agents SET deleted_at = now(), updated_at = now()
    WHERE id = '4b052c12-8b56-4851-9b65-8617a9883aea' AND deleted_at IS NULL;
END
$$;
