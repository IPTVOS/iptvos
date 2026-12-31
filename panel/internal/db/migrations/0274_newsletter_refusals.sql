-- When everybody refuses a newsletter it pauses; how many refusals there were
-- when it was resumed (the next pause comes at twice as many).
ALTER TABLE newsletters ADD COLUMN IF NOT EXISTS refused_ok INT NOT NULL DEFAULT 0;
