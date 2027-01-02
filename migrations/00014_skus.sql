-- +goose Up
-- Every capture of a product (price and photo) is a new row: the newest one is
-- the current data and the rest its history. photo_path is relative to
-- STORAGE_DIR. saved_by is a copy of the author's name, so deleting the
-- employee keeps the entry and who saved it.
CREATE TABLE sku_entries (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sku         text NOT NULL CHECK (sku ~ '^[0-9]{1,32}$'),
    price       numeric(12,2) NOT NULL CHECK (price >= 0),
    photo_path  text NOT NULL,
    employee_id bigint REFERENCES employees (id) ON DELETE SET NULL,
    saved_by    text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sku_entries_sku_created_idx ON sku_entries (sku, created_at DESC, id DESC);

-- +goose Down
DROP TABLE sku_entries;
