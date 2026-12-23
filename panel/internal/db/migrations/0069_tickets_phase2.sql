-- Support tickets, phase 2: SLA, automation rules, incidents, knowledge base, satisfaction.

-- SLA policies (the team's, for every ticket): the most specific enabled one
-- that matches a ticket sets its due times. Business hours are a setting.
CREATE TABLE ticket_sla (
    id                     SERIAL PRIMARY KEY,
    name                   TEXT    NOT NULL,
    kind                   TEXT    CHECK (kind IN ('customer', 'escalation')),          -- NULL = both
    priority               TEXT    CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
    category_id            INT     REFERENCES ticket_categories (id) ON DELETE CASCADE,
    first_response_minutes INT     NOT NULL CHECK (first_response_minutes BETWEEN 1 AND 100000),
    resolution_minutes     INT     NOT NULL CHECK (resolution_minutes BETWEEN 1 AND 500000),
    business_hours         BOOLEAN NOT NULL DEFAULT true,
    enabled                BOOLEAN NOT NULL DEFAULT true,
    sort                   INT     NOT NULL DEFAULT 0
);
INSERT INTO ticket_sla (name, priority, first_response_minutes, resolution_minutes, business_hours, sort) VALUES
    ('Urgent', 'urgent', 30, 240, false, 10),
    ('High', 'high', 120, 1440, false, 20),
    ('Normal', 'normal', 480, 2880, true, 30),
    ('Low', 'low', 1440, 7200, true, 40);

ALTER TABLE tickets
    ADD COLUMN sla_id              INT REFERENCES ticket_sla (id) ON DELETE SET NULL,
    ADD COLUMN first_response_due  TIMESTAMPTZ,
    ADD COLUMN resolution_due      TIMESTAMPTZ,
    ADD COLUMN sla_paused_at       TIMESTAMPTZ,                -- the resolution clock stops while waiting for the requester
    ADD COLUMN sla_first_breached  BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN sla_res_breached    BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN incident_id         BIGINT,
    ADD COLUMN rating              SMALLINT CHECK (rating BETWEEN 1 AND 5),
    ADD COLUMN rating_comment      TEXT NOT NULL DEFAULT '',
    ADD COLUMN rated_at            TIMESTAMPTZ;
CREATE INDEX tickets_sla_first ON tickets (first_response_due) WHERE first_response_at IS NULL AND NOT sla_first_breached;
CREATE INDEX tickets_sla_res ON tickets (resolution_due) WHERE NOT sla_res_breached AND status NOT IN ('resolved', 'closed');

-- Automation rules: "when … and … then …". The team's rules act on the
-- team's tickets, an account's on the tickets it handles.
CREATE TABLE ticket_rules (
    id            SERIAL PRIMARY KEY,
    account_id    BIGINT REFERENCES admins (id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    enabled       BOOLEAN NOT NULL DEFAULT true,
    trigger       TEXT    NOT NULL CHECK (trigger IN ('created', 'requester_reply', 'unanswered', 'pending', 'resolved')),
    after_minutes INT     NOT NULL DEFAULT 0 CHECK (after_minutes BETWEEN 0 AND 100000), -- unanswered / pending: how long
    conditions    JSONB   NOT NULL DEFAULT '{}',  -- {kind, category_id, priority, via, contains}
    actions       JSONB   NOT NULL DEFAULT '[]',  -- [{type, value}]
    sort          INT     NOT NULL DEFAULT 0,
    runs          INT     NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ticket_rules_account ON ticket_rules (account_id);
-- A time rule fires once per waiting period (marker = the ticket's last activity).
CREATE TABLE ticket_rule_runs (
    rule_id   INT    NOT NULL REFERENCES ticket_rules (id) ON DELETE CASCADE,
    ticket_id BIGINT NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    marker    TIMESTAMPTZ NOT NULL,
    at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (rule_id, ticket_id, marker)
);

-- Incidents: a known problem (a channel's source is down …). Customers see
-- it before they write; their tickets about it are linked and answered
-- together when it is over.
CREATE TABLE ticket_incidents (
    id            BIGSERIAL PRIMARY KEY,
    title         TEXT    NOT NULL,
    message       TEXT    NOT NULL DEFAULT '',   -- shown to customers
    resolution    TEXT    NOT NULL DEFAULT '',   -- sent to the linked tickets when resolved
    translations  JSONB   NOT NULL DEFAULT '{}', -- {"tr": {"title", "message", "resolution"}}
    stream_ids    BIGINT[] NOT NULL DEFAULT '{}', -- affected channels (empty = everyone)
    status        TEXT    NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved')),
    auto_resolve  BOOLEAN NOT NULL DEFAULT true,  -- resolve when every channel runs again
    notify        BOOLEAN NOT NULL DEFAULT true,  -- answer the linked tickets when resolved
    created_by    TEXT    NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at   TIMESTAMPTZ
);
ALTER TABLE tickets ADD CONSTRAINT tickets_incident_fk FOREIGN KEY (incident_id) REFERENCES ticket_incidents (id) ON DELETE SET NULL;
CREATE INDEX tickets_incident ON tickets (incident_id);

-- Knowledge base: articles and device guides for customers and resellers.
CREATE TABLE kb_articles (
    id           SERIAL PRIMARY KEY,
    kind         TEXT    NOT NULL DEFAULT 'article' CHECK (kind IN ('article', 'guide')),
    title        TEXT    NOT NULL,
    body         TEXT    NOT NULL,                -- light markdown; guides: {server} {username} {portal}
    translations JSONB   NOT NULL DEFAULT '{}',   -- {"tr": {"title", "body"}}
    category_id  INT     REFERENCES ticket_categories (id) ON DELETE SET NULL,
    audience     TEXT    NOT NULL DEFAULT 'all' CHECK (audience IN ('all', 'customer', 'reseller')),
    device       TEXT    NOT NULL DEFAULT '',
    published    BOOLEAN NOT NULL DEFAULT true,
    sort         INT     NOT NULL DEFAULT 0,
    views        INT     NOT NULL DEFAULT 0,
    helpful_yes  INT     NOT NULL DEFAULT 0,
    helpful_no   INT     NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO kb_articles (kind, title, body, category_id, device, sort) VALUES
('guide', 'IPTV Smarters / Smarters Player', E'1. Install **IPTV Smarters Pro** (or Smarters Player Lite) from your app store.\n2. Open it and choose **Login with Xtream Codes API**.\n3. Enter:\n   - Any name, e.g. *My TV*\n   - Username: `{username}`\n   - Password: your password\n   - URL: `{server}`\n4. Tap **Add user** and wait until channels, movies and series are loaded.\n\nTip: if channels do not load, check the URL – it must start with http:// or https://.', (SELECT id FROM ticket_categories WHERE name = 'Device & app setup'), 'smarters', 10),
('guide', 'TiviMate', E'1. Install **TiviMate** from the Google Play Store (Android TV, Fire TV).\n2. Choose **Add playlist** → **Xtream Codes**.\n3. Server address: `{server}`\n4. Username: `{username}`, password: your password.\n5. Confirm and finish – the TV guide (EPG) comes with it.\n\nTip: under Settings → Playlists you can update the playlist after changes.', (SELECT id FROM ticket_categories WHERE name = 'Device & app setup'), 'tivimate', 20),
('guide', 'MAG box / Formuler (portal)', E'1. On the box open **Settings** → **System settings** → **Servers** → **Portals**.\n2. Portal 1 name: any, portal 1 URL: `{portal}`\n3. Save and restart the box.\n\nThe box is recognised by its MAC address – it must be the one registered for your line.', (SELECT id FROM ticket_categories WHERE name = 'Device & app setup'), 'mag', 30),
('guide', 'Smart TV (Samsung / LG)', E'1. Install an IPTV player from the TV''s app store that supports **Xtream Codes** login (e.g. IPTV Smarters, IBO Player).\n2. Choose Xtream Codes / login with username and password.\n3. URL: `{server}`, username: `{username}`, password: your password.\n\nSome players use a device key on their website instead – follow the player''s instructions and use the same data.', (SELECT id FROM ticket_categories WHERE name = 'Device & app setup'), 'smarttv', 40),
('article', 'A channel buffers or freezes', E'Most of the time the connection between you and us is the cause. Please try in this order:\n\n1. Restart the app and the router.\n2. Use a cable instead of Wi-Fi if you can.\n3. Close other devices that stream at the same time – each line allows only a limited number of connections.\n4. Try another channel: if all channels buffer, it is the connection; if only one, tell us which one.\n\nIf it continues, open a request and name the channel and your device.', (SELECT id FROM ticket_categories WHERE name = 'Channel not working'), '', 50),
('article', 'The app says wrong login or expired', E'- **Wrong username or password**: check upper and lower case and copy the data from your access page.\n- **Expired**: your subscription ended – renew it in the customer area or ask your provider.\n- **Too many connections**: close the app on other devices and wait a minute.\n- **Blocked from this country / VPN**: switch off the VPN.', (SELECT id FROM ticket_categories WHERE name = 'Cannot log in'), '', 60);
