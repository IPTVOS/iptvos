-- API keys may expire (owner, 20 Dec 2026, K-259: "default bitmez. 30 gün
-- 60 gün 90 gün 1 yıl vs."). NULL = never, the default; a key past its
-- expires_at is refused (key_expired). expiry_noticed_at: when the account
-- was told by e-mail that the key ends within 7 days (once per expiry).
ALTER TABLE api_keys ADD COLUMN expires_at TIMESTAMPTZ;
ALTER TABLE api_keys ADD COLUMN expiry_noticed_at TIMESTAMPTZ;
