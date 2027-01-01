-- The operator's own templates of categories and bouquets: names only, no
-- channels (store.CatalogTemplate; the ready ones are in the code).
CREATE TABLE catalog_templates (
    id         BIGSERIAL   PRIMARY KEY,
    name       TEXT        NOT NULL UNIQUE,
    content    JSONB       NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
