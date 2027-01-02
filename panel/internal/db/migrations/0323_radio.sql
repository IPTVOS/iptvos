-- A live channel that is a radio station: sound without a picture. Apps get
-- it as a radio stream, playlists mark it, and the web player shows its
-- logo where the picture would be.
ALTER TABLE streams ADD COLUMN radio BOOLEAN NOT NULL DEFAULT false;
