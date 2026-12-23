-- Request headers of a channel's main source. Some playlists give a user
-- agent or referer per channel (#EXTVLCOPT, "|User-Agent=…"); without them
-- those sources refuse the connection. "" = the provider's user agent / none.

ALTER TABLE streams
    ADD COLUMN source_user_agent TEXT NOT NULL DEFAULT '',
    ADD COLUMN source_referer    TEXT NOT NULL DEFAULT '';
