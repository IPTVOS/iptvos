-- Packages in the shop: a badge ("Best value"), a tagline under the name,
-- a crossed-out compare price, and who may buy (first order only, renewals only).
ALTER TABLE packages
    ADD COLUMN badge         TEXT    NOT NULL DEFAULT '',
    ADD COLUMN tagline       TEXT    NOT NULL DEFAULT '',
    ADD COLUMN compare_cents INT     NOT NULL DEFAULT 0 CHECK (compare_cents >= 0),
    ADD COLUMN first_only    BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN renew_only    BOOLEAN NOT NULL DEFAULT false;
