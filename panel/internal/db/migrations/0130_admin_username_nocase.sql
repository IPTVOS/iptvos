-- Usernames are unique whatever their case: sign-in compares them without
-- case (store.AdminByLogin), so "Owner" and "owner" must not be two accounts.
-- A panel that has such a pair already keeps the older one as it is; the
-- newer one gets its id added ("owner_12") and still signs in with its e-mail.

UPDATE admins a SET username = left(a.username, 31 - length(a.id::text)) || '_' || a.id
WHERE EXISTS (SELECT 1 FROM admins b WHERE lower(b.username) = lower(a.username) AND b.id < a.id);

CREATE UNIQUE INDEX admins_username_lower_idx ON admins (lower(username));
