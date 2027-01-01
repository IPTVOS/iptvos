-- When a line was first used: an address of it was seen, or its first use
-- started its time. Kept for good, unlike the history of its addresses, so
-- "Delete lines never used" (Tools) can tell a line nobody ever used from
-- one whose history has merely run out. Filled from the history there is.
ALTER TABLE users ADD COLUMN first_used_at TIMESTAMPTZ;
UPDATE users u SET first_used_at = x.at
  FROM (SELECT user_id, min(first_seen) AS at FROM line_ips GROUP BY user_id) x WHERE x.user_id = u.id;
UPDATE users SET first_used_at = started_at WHERE first_used_at IS NULL AND started_at IS NOT NULL;
