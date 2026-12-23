-- The installation's licence (brain/edge split): set by the vendor (the
-- `iptv-core license` command, later the vendor panel), never in the
-- tenant's panel. Its streaming servers get short-lived tokens from it.
CREATE TABLE license (
    id         INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    tenant     TEXT NOT NULL DEFAULT '',
    plan       TEXT NOT NULL DEFAULT '',
    paid_until TIMESTAMPTZ,
    grace_days INT NOT NULL DEFAULT 3 CHECK (grace_days BETWEEN 0 AND 60),
    domains    TEXT[] NOT NULL DEFAULT '{}',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
