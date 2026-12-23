-- The newsletter grows (admin/newsletter.go): an editor (HTML) next to
-- plain text, a preheader, audiences, a time to send, and statistics –
-- opened and clicked (tracked by the panel itself, also with an own mail
-- server) and, through IPTVOS mail, delivered / bounced / complained.
ALTER TABLE newsletters
    ADD COLUMN IF NOT EXISTS format       TEXT NOT NULL DEFAULT 'text',   -- text | html
    ADD COLUMN IF NOT EXISTS preheader    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS audience     TEXT NOT NULL DEFAULT 'all',    -- all | active | expired | trial | none
    ADD COLUMN IF NOT EXISTS scheduled_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS track        BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN IF NOT EXISTS unsubscribed INT NOT NULL DEFAULT 0;

ALTER TABLE newsletter_sends
    ADD COLUMN IF NOT EXISTS message_id TEXT NOT NULL DEFAULT '',          -- IPTVOS mail's id
    ADD COLUMN IF NOT EXISTS delivery   TEXT NOT NULL DEFAULT '',          -- delivered | bounced | complained (IPTVOS mail)
    ADD COLUMN IF NOT EXISTS opened_at  TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS clicked_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS newsletter_sends_message ON newsletter_sends (message_id) WHERE message_id <> '';
