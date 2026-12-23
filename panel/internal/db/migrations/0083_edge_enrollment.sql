-- Enrollment of streaming servers: a one-time code from the panel gives an
-- edge its own credentials (token for the panel, its own key for the
-- secrets the feed sends it). The panel keeps the token sealed (it signs
-- the visitors the edge passes on) and its hash (lookup).
ALTER TABLE edges
    ADD COLUMN name         TEXT NOT NULL DEFAULT '',
    ADD COLUMN token_hash   TEXT,
    ADD COLUMN token_enc    TEXT NOT NULL DEFAULT '',
    ADD COLUMN seal_key_enc TEXT NOT NULL DEFAULT '',
    ADD COLUMN machine      TEXT NOT NULL DEFAULT '',  -- hash of the server's machine id (last enrollment)
    ADD COLUMN enrolled_at  TIMESTAMPTZ,
    ADD COLUMN duplicate_at TIMESTAMPTZ;               -- two servers use these credentials
CREATE UNIQUE INDEX edges_token_hash_idx ON edges (token_hash);

CREATE TABLE edge_enrollments (
    code_hash  TEXT PRIMARY KEY,
    edge_id    TEXT NOT NULL,
    name       TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ
);
