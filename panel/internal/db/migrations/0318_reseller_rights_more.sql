-- Three reseller rights bind an account rather than allow it something:
-- two-factor sign-in, the credits before test lines, the fee for a
-- sub-reseller. An account's own setting may raise them above its group's
-- for anybody who manages the account; below the group's value only the
-- panel's team sets them. rights_team_keys names the keys of
-- rights_override the team set last.
ALTER TABLE admins ADD COLUMN rights_team_keys TEXT[] NOT NULL DEFAULT '{}';

-- The kept answer of an API write with an Idempotency-Key is stored sealed
-- (like line passwords) and repeated only for the API key that made the
-- call. Rows from before stay as they are until they expire (48 hours).
ALTER TABLE api_idempotency
    ADD COLUMN api_key_id BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN sealed     BOOLEAN NOT NULL DEFAULT false;
