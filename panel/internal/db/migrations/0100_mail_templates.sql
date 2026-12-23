-- The owner's versions of the customer e-mails (internal/mailtpl): one per
-- e-mail and language; without one the panel's own texts are used.
CREATE TABLE IF NOT EXISTS mail_templates (
    key        TEXT NOT NULL,
    lang       TEXT NOT NULL,
    subject    TEXT NOT NULL,
    body       TEXT NOT NULL,
    button     TEXT NOT NULL DEFAULT '',
    updated_by TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (key, lang)
);
