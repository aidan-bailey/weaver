-- Lossy: the levels have no number, so complexity is cleared again. The up
-- migration's complexity_cleared events stay.
ALTER TABLE work_items DROP CONSTRAINT work_items_complexity_check;
ALTER TABLE work_items ALTER COLUMN complexity TYPE INTEGER USING NULL;
