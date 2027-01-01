-- Refusals over all lines (Monitor › Refusals): a count per hour and
-- (reason, line, address) instead of a row per request, so a flood of
-- refused requests cannot fill the table; the panel also caps the distinct
-- rows of an hour. user_id 0: no line (an unknown user name, an address
-- refused before any sign-in); ip '': the addresses over the cap of the hour.
-- Neither a user name that matched no line nor a password is kept.
CREATE TABLE refusals (
    hour    TIMESTAMPTZ NOT NULL,
    reason  TEXT        NOT NULL,
    user_id BIGINT      NOT NULL DEFAULT 0,
    ip      TEXT        NOT NULL DEFAULT '',
    asn     BIGINT      NOT NULL DEFAULT 0,
    country TEXT        NOT NULL DEFAULT '',
    hits    BIGINT      NOT NULL,
    last_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (hour, reason, user_id, ip)
);

-- A blocked user agent is a part of it (block_ua, as before) or the whole
-- of it (block_ua_exact).
ALTER TABLE net_rules DROP CONSTRAINT net_rules_kind_check;
ALTER TABLE net_rules ADD CONSTRAINT net_rules_kind_check
    CHECK (kind IN ('block_ip', 'block_asn', 'allow_ip', 'allow_asn', 'block_ua', 'block_ua_exact'));
