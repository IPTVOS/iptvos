-- A check of a channel nobody watches found that it stopped working; the team
-- has not been told yet (package streamhealth, idle.go).
ALTER TABLE stream_health ADD COLUMN check_failed_at timestamptz;
