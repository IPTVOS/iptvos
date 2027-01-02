-- How a line is served: the stream server its viewers go to first, the output
-- formats its players may ask for, and what happens when all its connections
-- are in use. A package carries the defaults; a line follows them until it
-- gets a value of its own (users.package_rules, migration 0316).
--
-- prefer_server: a stream server (NULL: none; a removed server leaves none).
-- out_formats:   ts, hls, player (the web player); empty: all of them. A
--                set-top box plays on its portal whatever the list says.
-- conn_rule:     refuse (as before: the new connection is refused), newest
--                (the oldest connection ends), longest (the address that has
--                watched for the longest time ends), home (connections from
--                one home at a time, another one is refused), home_move
--                (… another one ends the first).
-- package_delivery (lines): which of the three the line has from its package
--                (server, formats, conn_rule), as package_rules says it for
--                the access rules. A column of its own with a default: every
--                line follows its package, and no row is rewritten for it.
ALTER TABLE packages
    ADD COLUMN prefer_server INT REFERENCES engine_servers (id) ON DELETE SET NULL,
    ADD COLUMN out_formats   TEXT[] NOT NULL DEFAULT '{}' CHECK (out_formats <@ ARRAY['ts', 'hls', 'player']),
    ADD COLUMN conn_rule     TEXT NOT NULL DEFAULT 'refuse' CHECK (conn_rule IN ('refuse', 'newest', 'longest', 'home', 'home_move'));

ALTER TABLE users
    ADD COLUMN prefer_server INT REFERENCES engine_servers (id) ON DELETE SET NULL,
    ADD COLUMN out_formats   TEXT[] NOT NULL DEFAULT '{}' CHECK (out_formats <@ ARRAY['ts', 'hls', 'player']),
    ADD COLUMN conn_rule     TEXT NOT NULL DEFAULT 'refuse' CHECK (conn_rule IN ('refuse', 'newest', 'longest', 'home', 'home_move'));

-- removing a server looks its lines up
CREATE INDEX users_prefer_server ON users (prefer_server) WHERE prefer_server IS NOT NULL;

ALTER TABLE users
    ADD COLUMN package_delivery TEXT[] NOT NULL DEFAULT '{server,formats,conn_rule}';

-- The text "Copy access" gives for a line (Settings › Playlist › Access
-- text): one per language. account_id NULL is the panel's, a reseller can
-- have its own. lang 'apps' is the panel's app links (the placeholder {apps}).
CREATE TABLE access_texts (
    account_id BIGINT REFERENCES admins (id) ON DELETE CASCADE,
    lang       TEXT NOT NULL,
    body       TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX access_texts_key ON access_texts (COALESCE(account_id, 0), lang);
