-- The start history of the 2.0 stream servers (#82): a channel's starts
-- (it played, or why not in the agent's words) per server, as the panel
-- follows them in the servers' reports and its own start / restart
-- controls. Like stream_start_attempts (1.x), whose server ids are 1.x
-- load balancers; a NULL server is a start no server could take.
CREATE TABLE engine_start_attempts (
    id        BIGSERIAL PRIMARY KEY,
    stream_id BIGINT NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    server_id INT REFERENCES engine_servers (id) ON DELETE CASCADE,
    at        TIMESTAMPTZ NOT NULL DEFAULT now(), -- the last of the same outcome in a row
    since     TIMESTAMPTZ NOT NULL DEFAULT now(), -- the first of them
    repeats   INT NOT NULL DEFAULT 1,
    ok        BOOLEAN NOT NULL DEFAULT false,
    reason    TEXT NOT NULL DEFAULT '',
    detail    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX engine_start_attempts_stream ON engine_start_attempts (stream_id, at DESC);
CREATE INDEX engine_start_attempts_at ON engine_start_attempts (at);
