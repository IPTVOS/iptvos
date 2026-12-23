-- Usage statistics. stat_samples: one row per server every 5 minutes;
-- stat_channels: viewer minutes and peak per channel and day.
CREATE TABLE stat_samples (
    t       TIMESTAMPTZ NOT NULL,
    server  TEXT        NOT NULL, -- main | node-<id>
    name    TEXT        NOT NULL DEFAULT '',
    viewers INT         NOT NULL DEFAULT 0, -- peak live viewers in the 5 minutes (main)
    lines   INT         NOT NULL DEFAULT 0, -- peak distinct lines watching (main)
    vod     INT         NOT NULL DEFAULT 0, -- peak VOD files being delivered (load balancers)
    tx_kbps INT         NOT NULL DEFAULT 0, -- average outgoing bandwidth
    rx_kbps INT         NOT NULL DEFAULT 0,
    cpu     REAL        NOT NULL DEFAULT 0,
    PRIMARY KEY (t, server)
);

CREATE TABLE stat_channels (
    day            DATE   NOT NULL,
    stream_id      BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    viewer_minutes INT    NOT NULL DEFAULT 0,
    peak           INT    NOT NULL DEFAULT 0,
    PRIMARY KEY (day, stream_id)
);
CREATE INDEX stat_channels_stream ON stat_channels (stream_id);
