-- Guide: suggestions of the matcher, decisions by hand, titles in several
-- languages and a placeholder programme for channels without a guide.

-- What the matcher is not sure of: one guide channel per channel, with the
-- rule that found it (epg/match.go). Written anew by every run.
CREATE TABLE epg_suggestions (
    stream_id  BIGINT PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    channel_id TEXT NOT NULL,
    why        TEXT NOT NULL,
    score      INT  NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- What a person decided for a channel name (name_key: its country and name
-- as the matcher compares them, so it outlasts a playlist imported again):
-- refused = this guide channel is never proposed for it again, otherwise it
-- is the guide of channels of this name. name: as it was written then.
CREATE TABLE epg_aliases (
    name_key   TEXT NOT NULL,
    channel_id TEXT NOT NULL,
    refused    BOOLEAN NOT NULL,
    name       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (name_key, channel_id)
);
CREATE UNIQUE INDEX epg_aliases_chosen_idx ON epg_aliases (name_key) WHERE NOT refused;

-- A programme's texts in the languages the operator keeps (settings
-- epg_languages), only of programmes a guide gives in several languages.
-- epg_programmes keeps the first title, as before.
CREATE TABLE epg_programme_texts (
    source_id   INT  NOT NULL REFERENCES epg_sources (id) ON DELETE CASCADE,
    channel_id  TEXT NOT NULL,
    start       TIMESTAMPTZ NOT NULL,
    lang        TEXT NOT NULL,
    title       TEXT NOT NULL,
    sub_title   TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (source_id, channel_id, start, lang)
);

-- The guide language of a channel ('' = its category's) and of a live
-- category ('' = the first title of the guide, as before).
ALTER TABLE streams ADD COLUMN epg_language TEXT NOT NULL DEFAULT '';
ALTER TABLE categories
    ADD COLUMN epg_language  TEXT NOT NULL DEFAULT '',
    -- A placeholder programme for the category's channels without a guide:
    -- blocks of this many hours (0 = none), titled epg_fill_text ('' = the
    -- channel's name; {channel} stands for it). Made when a guide is sent,
    -- never stored.
    ADD COLUMN epg_fill      SMALLINT NOT NULL DEFAULT 0 CHECK (epg_fill BETWEEN 0 AND 6),
    ADD COLUMN epg_fill_text TEXT NOT NULL DEFAULT '';
