-- XUI importer (beta): what was imported from an XUI.one backup.
-- xui_imports is one row per import run (not per dry run), with its report.
-- xui_import_map ties a record of the XUI panel (source) to the row it became
-- here: a run skips what an earlier run imported, and later steps (lines,
-- bouquets of lines, playback by XUI id) find their targets through it.
CREATE TABLE xui_imports (
    id          SERIAL PRIMARY KEY,
    source      TEXT NOT NULL,             -- the XUI panel (its main server), see xuiimport.Source
    file_name   TEXT NOT NULL DEFAULT '',
    sections    TEXT[] NOT NULL DEFAULT '{}',
    report      JSONB NOT NULL DEFAULT '{}',
    created_by  BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE xui_import_map (
    source     TEXT   NOT NULL,
    kind       TEXT   NOT NULL,             -- category, provider, epg, stream, bouquet …
    xui_id     BIGINT NOT NULL,
    local_id   BIGINT NOT NULL,
    import_id  INT    REFERENCES xui_imports (id) ON DELETE SET NULL,
    PRIMARY KEY (source, kind, xui_id)
);
CREATE INDEX xui_import_map_local ON xui_import_map (kind, local_id);
