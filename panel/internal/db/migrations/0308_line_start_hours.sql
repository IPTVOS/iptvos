-- Activation codes: a line whose time starts when it is first played. Until
-- then start_hours holds the time it will have, and exp_date the day by which
-- the code has to be used. NULL: an ordinary line (or one that has started).
-- started_at is when that happened.
ALTER TABLE users ADD COLUMN start_hours INT CHECK (start_hours > 0), ADD COLUMN started_at TIMESTAMPTZ;
CREATE INDEX users_start_hours ON users (id) WHERE start_hours IS NOT NULL;
