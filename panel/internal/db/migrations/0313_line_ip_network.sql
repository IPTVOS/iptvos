-- The network (ASN) of every address a line was used from, for "Networks
-- your lines came from" (Security). NULL: not looked up yet (rows from
-- before this column; the panel fills them in the background), 0: unknown.
ALTER TABLE line_ips ADD COLUMN asn BIGINT;
