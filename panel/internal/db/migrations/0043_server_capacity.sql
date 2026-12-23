-- Load balancing: viewers from these countries prefer the server (empty =
-- everyone), and the server's limits (0 = none). A full server only gets
-- viewers when every server of the channel is full.
ALTER TABLE nodes ADD COLUMN countries TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE nodes ADD COLUMN max_viewers INT NOT NULL DEFAULT 0 CHECK (max_viewers >= 0);
ALTER TABLE nodes ADD COLUMN max_mbps INT NOT NULL DEFAULT 0 CHECK (max_mbps >= 0);
