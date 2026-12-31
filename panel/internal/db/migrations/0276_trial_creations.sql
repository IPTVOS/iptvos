-- Test lines an account created, for its limit per day: a line that was
-- deleted or became a paying one since still counts. Kept for three days.
CREATE TABLE trial_creations (
    account_id BIGINT      NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX trial_creations_account ON trial_creations (account_id, created_at);
INSERT INTO trial_creations (account_id, created_at)
SELECT owner_id, created_at FROM users
 WHERE owner_id IS NOT NULL AND (is_trial OR trial_converted_at IS NOT NULL) AND created_at > now() - interval '3 days';
