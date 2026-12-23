-- The Servers list's order (#156): the operator drags the rows or moves
-- them with a row's menu. Lower first; equal positions (every server
-- before the first change) keep the old order: Main first, then by id.
ALTER TABLE engine_servers ADD COLUMN position INT NOT NULL DEFAULT 0;
