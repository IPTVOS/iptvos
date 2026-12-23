-- Restream packages get their own table: they are sold differently (price
-- per month, 1-6 months, no duration, no reseller credits, no trial) and must
-- never show up where line packages are chosen (reseller line creation,
-- shop, renewals). A line points to one kind of package only.

CREATE TABLE restream_packages (
    id              SERIAL PRIMARY KEY,
    name            TEXT    NOT NULL,
    max_connections INT     NOT NULL CHECK (max_connections > 0),   -- relayed channels at the same time
    price_cents     INT     NOT NULL CHECK (price_cents > 0),       -- per month
    enabled         BOOLEAN NOT NULL DEFAULT true,
    in_shop         BOOLEAN NOT NULL DEFAULT true,
    sort_order      INT     NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    old_id          INT     -- migration only
);

CREATE TABLE restream_package_bouquets (
    package_id INT NOT NULL REFERENCES restream_packages(id) ON DELETE CASCADE,
    bouquet_id INT NOT NULL REFERENCES bouquets(id) ON DELETE CASCADE,
    PRIMARY KEY (package_id, bouquet_id)
);

ALTER TABLE users  ADD COLUMN restream_package_id INT REFERENCES restream_packages(id) ON DELETE SET NULL;
ALTER TABLE orders ADD COLUMN restream_package_id INT REFERENCES restream_packages(id) ON DELETE SET NULL;

-- Packages marked as restream so far move over (with their bouquets, lines and orders).
INSERT INTO restream_packages (name, max_connections, price_cents, enabled, in_shop, sort_order, created_at, old_id)
SELECT name, GREATEST(max_connections, 1), GREATEST(price_cents, 1), enabled, in_shop, sort_order, created_at, id
  FROM packages WHERE restream;
INSERT INTO restream_package_bouquets (package_id, bouquet_id)
SELECT r.id, pb.bouquet_id FROM package_bouquets pb JOIN restream_packages r ON r.old_id = pb.package_id;
UPDATE users u SET restream_package_id = r.id, package_id = NULL FROM restream_packages r WHERE r.old_id = u.package_id;
UPDATE orders o SET restream_package_id = r.id, package_id = NULL FROM restream_packages r WHERE r.old_id = o.package_id;
DELETE FROM packages WHERE restream;
ALTER TABLE packages DROP COLUMN restream;
ALTER TABLE restream_packages DROP COLUMN old_id;

-- One kind of package per line and order.
ALTER TABLE users ADD CONSTRAINT users_restream_package CHECK (restream_package_id IS NULL OR kind = 'restream');
ALTER TABLE users ADD CONSTRAINT users_line_package CHECK (package_id IS NULL OR kind <> 'restream');
ALTER TABLE orders ADD CONSTRAINT orders_one_package CHECK (package_id IS NULL OR restream_package_id IS NULL);
