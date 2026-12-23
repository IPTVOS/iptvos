-- Change feed for the customers' streaming servers (brain/edge split, see
-- docs/architecture/edge-split.md): a trigger on every replicated table
-- notes which row changed and in which transaction; the feed (package feed)
-- serves the rows' current state in transaction order. The triggers
-- themselves are installed by the core on start (the list of tables lives
-- in package feed), this migration brings the log and the function.
CREATE TABLE change_log (
    id    BIGSERIAL PRIMARY KEY,
    txid  xid8 NOT NULL DEFAULT pg_current_xact_id(),
    tbl   TEXT NOT NULL,
    pk    JSONB NOT NULL,          -- the row's key columns
    at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX change_log_txid_idx ON change_log (txid, id);
CREATE INDEX change_log_at_idx ON change_log (at);

-- horizon: changes of transactions up to this one were deleted; a reader
-- behind it must start over from a snapshot.
CREATE TABLE feed_state (
    id      INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    horizon xid8 NOT NULL DEFAULT '0'
);
INSERT INTO feed_state DEFAULT VALUES;

-- feed_log(key columns …): AFTER trigger of a replicated table.
CREATE FUNCTION feed_log() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    r jsonb;
    o jsonb;
    k jsonb := '{}';
    ok jsonb := '{}';
    c text;
BEGIN
    IF TG_OP = 'DELETE' THEN
        r := to_jsonb(OLD);
    ELSE
        r := to_jsonb(NEW);
    END IF;
    FOREACH c IN ARRAY TG_ARGV LOOP
        k := k || jsonb_build_object(c, r -> c);
    END LOOP;
    INSERT INTO change_log (tbl, pk) VALUES (TG_TABLE_NAME, k);
    IF TG_OP = 'UPDATE' THEN -- a changed key: the row under the old key is gone
        o := to_jsonb(OLD);
        FOREACH c IN ARRAY TG_ARGV LOOP
            ok := ok || jsonb_build_object(c, o -> c);
        END LOOP;
        IF ok <> k THEN
            INSERT INTO change_log (tbl, pk) VALUES (TG_TABLE_NAME, ok);
        END IF;
    END IF;
    RETURN NULL;
END $$;
