-- The server page (#145, K-228): a server's bandwidth limit, its network
-- card's speed (the 90 % hint of plan 21 §3.4) and the operator's "drain"
-- (it takes no new viewers; its viewers stay). 0: not set.
ALTER TABLE engine_servers
    ADD COLUMN max_mbps INT NOT NULL DEFAULT 0,
    ADD COLUMN nic_mbps INT NOT NULL DEFAULT 0,
    ADD COLUMN drain    BOOLEAN NOT NULL DEFAULT false;

-- Each server's load per minute from its reports (protocol 17+), kept for
-- a day: the server page's charts. Percentages 0–100; NULL: not reported.
CREATE TABLE engine_server_load (
    server_id INT NOT NULL REFERENCES engine_servers(id) ON DELETE CASCADE,
    t         TIMESTAMPTZ NOT NULL,
    cpu       REAL,
    mem       REAL,
    disk      REAL,
    net_in    BIGINT,   -- bits per second, averaged over the minute
    net_out   BIGINT,
    viewers   INT NOT NULL DEFAULT 0,
    PRIMARY KEY (server_id, t)
);
