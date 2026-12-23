-- Catch-up: days a channel is recorded and kept (0 = no archive). An
-- archived channel runs permanently; MediaMTX records it.
ALTER TABLE streams ADD COLUMN archive_days INT NOT NULL DEFAULT 0 CHECK (archive_days BETWEEN 0 AND 30);
