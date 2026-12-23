-- Account pool (hosted panels): Usenet and indexer accounts the vendor
-- assigned to this panel, as last applied. The secret (password / API key)
-- is sealed; applied lists the download clients a Usenet account runs on.
CREATE TABLE IF NOT EXISTS vendor_pool (
    ref         TEXT PRIMARY KEY,
    kind        TEXT NOT NULL,                 -- usenet | indexer
    provider    TEXT NOT NULL DEFAULT '',
    label       TEXT NOT NULL DEFAULT '',
    host        TEXT NOT NULL DEFAULT '',      -- usenet: server host; indexer: API URL
    username    TEXT NOT NULL DEFAULT '',
    data_enc    TEXT NOT NULL DEFAULT '',
    port        INT NOT NULL DEFAULT 563,
    tls         BOOLEAN NOT NULL DEFAULT true,
    connections INT NOT NULL DEFAULT 0,
    max_servers INT NOT NULL DEFAULT 0,
    expires_at  TIMESTAMPTZ,
    applied     JSONB NOT NULL DEFAULT '[]',
    error       TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Indexers the vendor manages: read-only in the panel, removed with the ref.
ALTER TABLE indexers ADD COLUMN IF NOT EXISTS vendor_ref TEXT NOT NULL DEFAULT '';
