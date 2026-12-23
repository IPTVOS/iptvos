-- Revocations survive a panel restart (K-251 follow-up): a line revoked on
-- the stream servers is kept here for an hour (the engine's revokeKeep), so a
-- server whose control stream reconnects after a restart of the panel gets
-- it first of all (Hub.Hello), as it would without the restart.
CREATE TABLE engine_revocations (
    line_id    BIGINT PRIMARY KEY,
    revoked_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX engine_revocations_at ON engine_revocations (revoked_at);
