-- Delivery groups: sets of delivery domains (on the main server and on load
-- balancers). A channel uses the group of its category unless it has its own;
-- channels without one use the default group. Each line sticks to one domain
-- of the group (spread by line), so a blocked domain only moves its lines.
CREATE TABLE delivery_groups (
    id         SERIAL PRIMARY KEY,
    name       TEXT        NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 60),
    note       TEXT        NOT NULL DEFAULT '' CHECK (length(note) <= 300),
    is_default BOOLEAN     NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX delivery_groups_one_default ON delivery_groups (is_default) WHERE is_default;

ALTER TABLE domains    ADD COLUMN group_id INT REFERENCES delivery_groups (id) ON DELETE SET NULL;
ALTER TABLE categories ADD COLUMN delivery_group_id INT REFERENCES delivery_groups (id) ON DELETE SET NULL;
ALTER TABLE streams    ADD COLUMN delivery_group_id INT REFERENCES delivery_groups (id) ON DELETE SET NULL;
