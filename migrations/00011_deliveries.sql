-- +goose Up
-- Deliveries (PLAN 4, 5.4): the notice of one published version to one person
-- on one channel. One row per version, person and channel, so a retried job or
-- a second publish job never sends the same version twice. attempts counts the
-- tries (River retries a failed one); error is a short text without secrets;
-- content_hash is the hash of the PNG sent, to skip a page the person already
-- got.
CREATE TABLE deliveries (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    schedule_id  bigint NOT NULL REFERENCES schedules (id) ON DELETE CASCADE,
    employee_id  bigint NOT NULL REFERENCES employees (id) ON DELETE CASCADE,
    channel      text NOT NULL CHECK (channel IN ('telegram', 'email')),
    status       text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed', 'skipped')),
    attempts     integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    content_hash text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    sent_at      timestamptz,
    error        text NOT NULL DEFAULT '' CHECK (char_length(error) <= 300),
    CONSTRAINT deliveries_sent_at CHECK ((status = 'sent') = (sent_at IS NOT NULL))
);
CREATE UNIQUE INDEX deliveries_version_key ON deliveries (schedule_id, employee_id, channel);
CREATE INDEX deliveries_employee_idx ON deliveries (employee_id, channel, sent_at);

-- +goose Down
DROP TABLE deliveries;
