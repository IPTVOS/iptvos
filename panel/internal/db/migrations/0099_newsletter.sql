-- The panel's newsletter (admin/newsletter.go): only to its own customers
-- who agreed – at sign-up (checked by default, with a notice) or later in
-- their account –, never to an imported list. Every e-mail carries a
-- one-click unsubscribe link (news_token).
ALTER TABLE customers
    ADD COLUMN IF NOT EXISTS news_ok         BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS news_token      TEXT,
    ADD COLUMN IF NOT EXISTS news_changed_at TIMESTAMPTZ;
CREATE UNIQUE INDEX IF NOT EXISTS customers_news_token ON customers (news_token) WHERE news_token IS NOT NULL;

CREATE TABLE IF NOT EXISTS newsletters (
    id           BIGSERIAL PRIMARY KEY,
    subject      TEXT NOT NULL,
    body         TEXT NOT NULL,                  -- plain text, paragraphs; links become links
    lang         TEXT NOT NULL DEFAULT '',       -- only customers of this language ('' all)
    state        TEXT NOT NULL DEFAULT 'draft',  -- draft | sending | paused | sent
    pause_reason TEXT NOT NULL DEFAULT '',
    base_url     TEXT NOT NULL DEFAULT '',       -- the panel address for the unsubscribe links
    sent_count   INT NOT NULL DEFAULT 0,
    failed_count INT NOT NULL DEFAULT 0,
    created_by   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at   TIMESTAMPTZ,
    finished_at  TIMESTAMPTZ,
    next_try_at  TIMESTAMPTZ                     -- the day's cap was reached: on from then
);

CREATE TABLE IF NOT EXISTS newsletter_sends (
    newsletter_id BIGINT NOT NULL REFERENCES newsletters(id) ON DELETE CASCADE,
    customer_id   BIGINT NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    state         TEXT NOT NULL,                 -- sent | failed | refused
    error         TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (newsletter_id, customer_id)
);
