-- +goose Up
-- One row per uploaded schedule image. file_path is relative to STORAGE_DIR
-- and always a name the server generated; the client's file name is never
-- stored. sha256 is unique among the uploads that did not fail, so the same
-- image is not processed twice but a failed one can be uploaded again.
CREATE TABLE uploads (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    source       text NOT NULL CHECK (source IN ('web', 'telegram')),
    uploaded_by  bigint REFERENCES admins (id) ON DELETE SET NULL,
    uploaded_at  timestamptz NOT NULL,
    file_path    text NOT NULL CHECK (file_path ~ '^uploads/[0-9a-f]{32}\.(png|jpg|webp)$'),
    content_type text NOT NULL CHECK (content_type IN ('image/png', 'image/jpeg', 'image/webp')),
    size_bytes   bigint NOT NULL CHECK (size_bytes > 0),
    width        integer NOT NULL CHECK (width > 0),
    height       integer NOT NULL CHECK (height > 0),
    sha256       bytea NOT NULL CHECK (octet_length(sha256) = 32),
    -- Monday of the week the schedule belongs to (PLAN 2.6).
    week_start   date NOT NULL CHECK (extract(isodow FROM week_start) = 1),
    status       text NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'extracting', 'review', 'published', 'failed')),
    -- Generic message for the admin; the details go to the server log.
    error        text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uploads_sha256_key ON uploads (sha256) WHERE status <> 'failed';
CREATE INDEX uploads_uploaded_at_idx ON uploads (uploaded_at);

-- +goose Down
DROP TABLE uploads;
