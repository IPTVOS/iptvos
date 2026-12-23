-- The panel's own newsletter templates (admin/newsletter.go): a newsletter
-- saved to start the next ones from.
CREATE TABLE IF NOT EXISTS newsletter_templates (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT NOT NULL,
    subject    TEXT NOT NULL DEFAULT '',
    preheader  TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL,
    format     TEXT NOT NULL DEFAULT 'html',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
