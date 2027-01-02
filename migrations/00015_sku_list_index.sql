-- +goose Up
-- The product list walks the captures from the newest to the oldest across
-- every SKU; sku_entries_sku_created_idx starts with sku and cannot give that
-- order, so each short page would read and sort the whole table.
CREATE INDEX sku_entries_created_idx ON sku_entries (created_at DESC, id DESC);

-- +goose Down
DROP INDEX sku_entries_created_idx;
