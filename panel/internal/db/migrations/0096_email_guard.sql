-- Throwaway e-mail protection of the shop's free trial (internal/emailblock):
-- the domains of the lists (synced daily), the owner's own rules (block, or
-- allow over every list) and the attempts refused (domain and reason, 90 days).
CREATE TABLE IF NOT EXISTS disposable_domains (
    domain   TEXT PRIMARY KEY,
    source   TEXT NOT NULL,
    added_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS disposable_domains_source_idx ON disposable_domains (source);

CREATE TABLE IF NOT EXISTS email_rules (
    domain     TEXT PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('block', 'allow')),
    note       TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS email_blocks (
    id      BIGSERIAL PRIMARY KEY,
    domain  TEXT NOT NULL,
    reason  TEXT NOT NULL,                -- list | rule | mx | mx-list
    detail  TEXT NOT NULL DEFAULT '',
    context TEXT NOT NULL,                -- shop
    at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS email_blocks_at_idx ON email_blocks (at DESC);
