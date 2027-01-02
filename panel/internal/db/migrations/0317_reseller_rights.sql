-- More for reseller groups (2.1.0). The new rights (two-factor sign-in,
-- line passwords, line restrictions, credits for test lines, the fee for a
-- sub-reseller) live in reseller_groups.rights like the others and need no
-- column: a group without the key behaves as before.

-- A notice the resellers of a group read in their panel: plain text, until
-- a day (null: until it is taken away), dismissable or not. notice_at is
-- when the text last changed; an account that dismissed it before then
-- sees the new one.
ALTER TABLE reseller_groups
    ADD COLUMN notice             TEXT NOT NULL DEFAULT '' CHECK (length(notice) <= 2000),
    ADD COLUMN notice_until       TIMESTAMPTZ,
    ADD COLUMN notice_dismissable BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN notice_at          TIMESTAMPTZ;
ALTER TABLE admins ADD COLUMN notice_seen_at TIMESTAMPTZ;

-- A maintenance window may leave the reseller panel open for reading only
-- while it runs.
ALTER TABLE status_maintenance ADD COLUMN reseller_read_only BOOLEAN NOT NULL DEFAULT false;
