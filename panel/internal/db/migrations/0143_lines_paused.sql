-- An account's lines can be paused (Accounts › Pause all lines): no line of
-- the account or of any account below it plays until it is resumed. A flag
-- instead of changing every line's status, so resuming restores exactly what
-- was there (store.SuspendedAccounts).
-- lines_paused_by_staff: the panel team set it, so only the team lifts it
-- (an account in between cannot undo the team's pause).
ALTER TABLE admins ADD COLUMN lines_paused boolean NOT NULL DEFAULT false;
ALTER TABLE admins ADD COLUMN lines_paused_by_staff boolean NOT NULL DEFAULT false;
