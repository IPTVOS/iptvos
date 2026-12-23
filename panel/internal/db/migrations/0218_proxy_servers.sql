-- Proxy servers (#191, K-252): a server of the role "proxy" stands in front
-- of chosen stream servers, so viewers never get their addresses (against
-- false-positive blocks of a server's address; no rapid address rotation).
-- It is installed and enrolled like a load balancer and carries no channels.
-- Per stream server the operator lists its proxies in order, each for every
-- viewer or for some countries, and whether viewers may go to the server
-- directly when no proxy can take them.

ALTER TABLE engine_servers DROP CONSTRAINT engine_servers_role_check;
ALTER TABLE engine_servers ADD CONSTRAINT engine_servers_role_check CHECK (role IN ('main', 'lb', 'proxy'));
ALTER TABLE engine_servers ADD COLUMN proxy_direct BOOLEAN NOT NULL DEFAULT true;

CREATE TABLE engine_server_proxies (
    server_id  INT NOT NULL REFERENCES engine_servers (id) ON DELETE CASCADE,
    proxy_id   INT NOT NULL REFERENCES engine_servers (id) ON DELETE CASCADE,
    position   INT NOT NULL DEFAULT 0,
    countries  TEXT[] NOT NULL DEFAULT '{}', -- ISO codes; empty: every viewer
    PRIMARY KEY (server_id, proxy_id),
    CHECK (server_id <> proxy_id)
);
CREATE INDEX engine_server_proxies_proxy ON engine_server_proxies (proxy_id);
