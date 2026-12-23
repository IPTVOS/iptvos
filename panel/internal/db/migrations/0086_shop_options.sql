-- Shop options set in the panel (sections, devices, announcement, legal
-- links, abandoned-checkout recovery), recovery mails sent once per order,
-- and more reasons in the reward log (a share of a friend's later orders,
-- expiry).
ALTER TABLE billing_config ADD COLUMN shop_options JSONB NOT NULL DEFAULT '{}';
ALTER TABLE orders ADD COLUMN recovery_sent_at TIMESTAMPTZ;
ALTER TABLE reward_log DROP CONSTRAINT reward_log_reason_check;
ALTER TABLE reward_log ADD CONSTRAINT reward_log_reason_check
    CHECK (reason IN ('referral', 'referred', 'loyalty', 'share', 'spent', 'released', 'manual', 'expired'));
