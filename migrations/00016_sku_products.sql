-- +goose Up
-- One row per SKU with what does not change from one capture to the next.
-- description is typed by hand and com_title is the product's title on
-- coppel.com, pasted by a person; the _norm columns are the same texts as the
-- search compares them (store.normalizeSearch). zone is defined only here, so
-- nothing else can write or compute it. The default privileges give dwt_app
-- DML, as on every other table.
CREATE TABLE sku_products (
    sku              text PRIMARY KEY CHECK (sku ~ '^[0-9]{1,32}$'),
    description      text NOT NULL DEFAULT '' CHECK (char_length(description) <= 200),
    com_title        text NOT NULL DEFAULT '' CHECK (char_length(com_title) <= 200),
    description_norm text NOT NULL DEFAULT '',
    com_title_norm   text NOT NULL DEFAULT '',
    zone             text NOT NULL GENERATED ALWAYS AS (
        CASE
            WHEN char_length(sku) > 7 AND left(sku, 1) = '9' THEN 'udi'
            WHEN char_length(sku) > 7 THEN 'ropa'
            ELSE left(sku, 1)
        END
    ) STORED,
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sku_products_zone_idx ON sku_products (zone);

INSERT INTO sku_products (sku) SELECT DISTINCT sku FROM sku_entries;

-- +goose Down
DROP TABLE sku_products;
