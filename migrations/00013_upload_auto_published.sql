-- +goose Up
-- auto_published marks an upload whose last publication was queued by the
-- extraction itself (auto_publish setting), not by an admin from the review.
ALTER TABLE uploads ADD COLUMN auto_published boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE uploads DROP COLUMN auto_published;
