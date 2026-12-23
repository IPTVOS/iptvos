-- The customers' streaming servers ("edges", brain/edge split): what they
-- report (heartbeat, outbox events) and the commands the panel sends them.
CREATE TABLE edges (
    id          TEXT PRIMARY KEY,            -- the edge's name (until enrollment: EDGE_ID)
    version     TEXT NOT NULL DEFAULT '',
    status      JSONB NOT NULL DEFAULT '{}', -- last heartbeat
    outbox_done BIGINT NOT NULL DEFAULT 0,   -- its events up to here are applied
    control_seen BIGINT NOT NULL DEFAULT 0,  -- commands up to here were handed out
    first_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE edge_commands (
    id         BIGSERIAL PRIMARY KEY,
    edge_id    TEXT,                          -- NULL = every edge
    kind       TEXT NOT NULL,
    args       JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL           -- not run after this (a kick an hour later is wrong)
);
CREATE INDEX edge_commands_created_idx ON edge_commands (created_at);

CREATE TABLE edge_command_results (
    command_id BIGINT NOT NULL REFERENCES edge_commands (id) ON DELETE CASCADE,
    edge_id    TEXT NOT NULL,
    ok         BOOLEAN NOT NULL,
    result     JSONB NOT NULL DEFAULT '{}',
    error      TEXT NOT NULL DEFAULT '',
    done_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (command_id, edge_id)
);
