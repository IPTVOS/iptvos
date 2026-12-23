-- Security rules as rows instead of text settings: blocked IPs / networks,
-- blocked networks (ASN), never-block lists (IPs and ASNs) and blocked user
-- agents, each with a note, who added it and an optional expiry.
CREATE TABLE net_rules (
    id         BIGSERIAL PRIMARY KEY,
    kind       TEXT        NOT NULL CHECK (kind IN ('block_ip', 'block_asn', 'allow_ip', 'allow_asn', 'block_ua')),
    value      TEXT        NOT NULL CHECK (length(value) BETWEEN 1 AND 300),
    note       TEXT        NOT NULL DEFAULT '' CHECK (length(note) <= 300),
    created_by TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ,
    UNIQUE (kind, value)
);

-- The old text lists move over (comments and empty lines are dropped).
INSERT INTO net_rules (kind, value, note, created_by)
SELECT 'block_ip', trim(l), 'imported', 'system'
FROM settings, regexp_split_to_table(value, E'\n') AS l
WHERE key = 'ip_blocklist' AND trim(l) <> '' AND trim(l) NOT LIKE '#%'
ON CONFLICT DO NOTHING;
INSERT INTO net_rules (kind, value, note, created_by)
SELECT 'block_ua', trim(l), 'imported', 'system'
FROM settings, regexp_split_to_table(value, E'\n') AS l
WHERE key = 'ua_blocklist' AND trim(l) <> '' AND trim(l) NOT LIKE '#%'
ON CONFLICT DO NOTHING;
DELETE FROM settings WHERE key IN ('ip_blocklist', 'ua_blocklist');
