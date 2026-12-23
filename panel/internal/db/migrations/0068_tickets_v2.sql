-- Support tickets, second version.
--
-- Two kinds of tickets:
--   customer    a customer writes to the account that owns the line (sub-reseller,
--               reseller or super reseller; lines of the team go to the team)
--   escalation  an account asks the tier above, one step at a time: sub-reseller →
--               reseller → super reseller → the operator's team. Only a super
--               reseller reaches the team; the team answers only it.
-- requester = who asks (customer, or the account in account_id), handler = who
-- answers (handler_id; NULL = the operator's team).

CREATE TABLE ticket_categories (
    id               SERIAL PRIMARY KEY,
    name             TEXT    NOT NULL,
    translations     JSONB   NOT NULL DEFAULT '{}', -- {"tr": {"name": …, "description": …}}
    description      TEXT    NOT NULL DEFAULT '',
    audience         TEXT    NOT NULL DEFAULT 'all' CHECK (audience IN ('all', 'customer', 'reseller')),
    default_priority TEXT    NOT NULL DEFAULT 'normal' CHECK (default_priority IN ('low', 'normal', 'high', 'urgent')),
    needs_line       BOOLEAN NOT NULL DEFAULT false,
    needs_channel    BOOLEAN NOT NULL DEFAULT false,
    needs_device     BOOLEAN NOT NULL DEFAULT false,
    enabled          BOOLEAN NOT NULL DEFAULT true,
    sort             INT     NOT NULL DEFAULT 0,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO ticket_categories (name, description, audience, default_priority, needs_line, needs_channel, needs_device, sort) VALUES
    ('Channel not working', 'A channel does not start, freezes or shows an error.', 'all', 'high', true, true, true, 10),
    ('Cannot log in', 'The app says wrong login, expired or blocked.', 'all', 'high', true, false, true, 20),
    ('Renewal & payment', 'Extend the subscription, payments, invoices.', 'all', 'normal', true, false, false, 30),
    ('TV guide (EPG)', 'Programme guide missing or wrong.', 'all', 'low', true, true, false, 40),
    ('Movies & series', 'Titles missing, wishes, playback of films and series.', 'all', 'normal', true, false, false, 50),
    ('Device & app setup', 'Help setting up a TV, box or app.', 'all', 'normal', true, false, true, 60),
    ('Credits & billing', 'Credits, prices and invoices between accounts.', 'reseller', 'normal', false, false, false, 70),
    ('Other', '', 'all', 'normal', false, false, false, 100);

ALTER TABLE tickets ALTER COLUMN account_id DROP NOT NULL;
ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_status_check;
UPDATE tickets SET status = 'pending' WHERE status = 'answered';
ALTER TABLE tickets
    ADD COLUMN kind              TEXT NOT NULL DEFAULT 'escalation' CHECK (kind IN ('customer', 'escalation')),
    ADD COLUMN handler_id        BIGINT REFERENCES admins (id) ON DELETE CASCADE,
    ADD COLUMN customer_id       BIGINT REFERENCES customers (id) ON DELETE SET NULL,
    ADD COLUMN requester_name    TEXT NOT NULL DEFAULT '',
    ADD COLUMN requester_email   TEXT NOT NULL DEFAULT '',
    ADD COLUMN source_id         BIGINT REFERENCES tickets (id) ON DELETE SET NULL,
    ADD COLUMN share_source      BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN category_id       INT REFERENCES ticket_categories (id) ON DELETE SET NULL,
    ADD COLUMN priority          TEXT NOT NULL DEFAULT 'normal' CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
    ADD COLUMN assignee_id       BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    ADD COLUMN stream_id         BIGINT REFERENCES streams (id) ON DELETE SET NULL,
    ADD COLUMN device            TEXT NOT NULL DEFAULT '',
    ADD COLUMN tags              TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN lang              TEXT NOT NULL DEFAULT '',
    ADD COLUMN context           JSONB NOT NULL DEFAULT '{}', -- the line's state when the ticket was opened
    ADD COLUMN via               TEXT NOT NULL DEFAULT 'web' CHECK (via IN ('web', 'email', 'api')),
    ADD COLUMN reply_token       TEXT NOT NULL DEFAULT '',     -- e-mail replies: [#id-token] in the subject
    ADD COLUMN last_message_at   TIMESTAMPTZ,
    ADD COLUMN last_side         TEXT NOT NULL DEFAULT 'requester',
    ADD COLUMN first_response_at TIMESTAMPTZ,
    ADD COLUMN resolved_at       TIMESTAMPTZ,
    ADD COLUMN closed_at         TIMESTAMPTZ,
    ADD COLUMN requester_seen_at TIMESTAMPTZ,
    ADD COLUMN handler_seen_at   TIMESTAMPTZ;
ALTER TABLE tickets ADD CONSTRAINT tickets_status_check CHECK (status IN ('open', 'pending', 'waiting', 'resolved', 'closed'));
ALTER TABLE tickets ADD CONSTRAINT tickets_requester_check CHECK (kind = 'customer' OR account_id IS NOT NULL);
UPDATE tickets t SET last_message_at = t.updated_at, reply_token = substr(md5(random()::text || t.id), 1, 10),
    last_side = COALESCE((SELECT CASE WHEN m.staff THEN 'handler' ELSE 'requester' END FROM ticket_messages m WHERE m.ticket_id = t.id ORDER BY m.id DESC LIMIT 1), 'requester'),
    closed_at = CASE WHEN t.status = 'closed' THEN t.updated_at END,
    first_response_at = (SELECT min(m.created_at) FROM ticket_messages m WHERE m.ticket_id = t.id AND m.staff);
CREATE INDEX tickets_handler ON tickets (handler_id, status, last_message_at DESC);
CREATE INDEX tickets_customer ON tickets (customer_id, last_message_at DESC);
CREATE INDEX tickets_line ON tickets (line_id);
CREATE INDEX tickets_source ON tickets (source_id);

ALTER TABLE ticket_messages
    ADD COLUMN kind        TEXT NOT NULL DEFAULT 'reply' CHECK (kind IN ('reply', 'note', 'system')),
    ADD COLUMN side        TEXT NOT NULL DEFAULT 'requester' CHECK (side IN ('requester', 'handler', 'system')),
    ADD COLUMN customer_id BIGINT REFERENCES customers (id) ON DELETE SET NULL,
    ADD COLUMN via         TEXT NOT NULL DEFAULT 'web' CHECK (via IN ('web', 'email', 'api')),
    ADD COLUMN email_id    TEXT NOT NULL DEFAULT '', -- Message-ID of an e-mail (threading, no double import)
    ADD COLUMN masked      BOOLEAN NOT NULL DEFAULT false; -- credentials were removed from the text
UPDATE ticket_messages SET side = CASE WHEN staff THEN 'handler' ELSE 'requester' END;
CREATE UNIQUE INDEX ticket_messages_email ON ticket_messages (email_id) WHERE email_id <> '';

-- Files of a message (screenshots, logs). In the database: the hot standby
-- has them too, and they go with the ticket.
CREATE TABLE ticket_attachments (
    id         BIGSERIAL PRIMARY KEY,
    ticket_id  BIGINT NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    message_id BIGINT NOT NULL REFERENCES ticket_messages (id) ON DELETE CASCADE,
    name       TEXT   NOT NULL,
    mime       TEXT   NOT NULL,
    size       INT    NOT NULL,
    data       BYTEA  NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ticket_attachments_message ON ticket_attachments (message_id);

-- Everything that happened to a ticket, append-only (status, priority,
-- assignment, escalation, actions on the line, e-mails). The base for
-- automations and, later, an assistant.
CREATE TABLE ticket_events (
    id         BIGSERIAL PRIMARY KEY,
    ticket_id  BIGINT NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_id   BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    actor_name TEXT   NOT NULL DEFAULT '',
    type       TEXT   NOT NULL,
    data       JSONB  NOT NULL DEFAULT '{}'
);
CREATE INDEX ticket_events_ticket ON ticket_events (ticket_id, id);

-- Saved replies with placeholders: the team's (account_id NULL) and each account's own.
CREATE TABLE ticket_replies (
    id          SERIAL PRIMARY KEY,
    account_id  BIGINT REFERENCES admins (id) ON DELETE CASCADE,
    title       TEXT NOT NULL,
    body        TEXT NOT NULL,
    category_id INT REFERENCES ticket_categories (id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ticket_replies_account ON ticket_replies (account_id);
