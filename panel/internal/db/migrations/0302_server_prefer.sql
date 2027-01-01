-- Which viewers a stream server prefers (streamlink/prefer.go): by country
-- (ISO codes) and by provider (network numbers, ASN, as GeoIP gives them).
-- '' takes everybody, 'prefer' takes the others only when no better server
-- can, 'only' takes nobody else.
ALTER TABLE engine_servers
    ADD COLUMN prefer_mode      TEXT     NOT NULL DEFAULT '' CHECK (prefer_mode IN ('', 'prefer', 'only')),
    ADD COLUMN prefer_countries TEXT[]   NOT NULL DEFAULT '{}',
    ADD COLUMN prefer_asns      BIGINT[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT engine_servers_prefer_check
        CHECK (prefer_mode = '' OR cardinality(prefer_countries) + cardinality(prefer_asns) > 0);
