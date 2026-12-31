-- A newsletter's recipient who did not get it (state 'failed') is tried once
-- more, after the others; 'refused' and 'unclear' (sent, the mail server's
-- answer was lost) are not tried again.
ALTER TABLE newsletter_sends
    ADD COLUMN IF NOT EXISTS tries  INT NOT NULL DEFAULT 1,   -- attempts that count (not those the mail server was down for)
    ADD COLUMN IF NOT EXISTS try_at TIMESTAMPTZ;              -- not before then
