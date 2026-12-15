-- +goose Up
-- Published schedules (PLAN 4). A week has numbered versions; a published
-- version never changes: it keeps a copy of the rules it was computed with
-- (rules_snapshot) and its own days and conflicts, so editing the rules or
-- the catalog later does not alter it. A draft is a recalculation with the
-- current rules that has not been published.

CREATE TABLE schedules (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    -- Monday of the week.
    week_start     date NOT NULL CHECK (extract(isodow FROM week_start) = 1),
    upload_id      bigint REFERENCES uploads (id) ON DELETE SET NULL,
    version        integer NOT NULL CHECK (version >= 1),
    status         text NOT NULL CHECK (status IN ('draft', 'published')),
    rules_snapshot jsonb NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    created_by     bigint REFERENCES admins (id) ON DELETE SET NULL,
    published_at   timestamptz,
    published_by   bigint REFERENCES admins (id) ON DELETE SET NULL,
    -- Employees whose days differ from the previous published version of the
    -- week (all of them in the first one): who the deliveries notify.
    changed_employee_ids bigint[] NOT NULL DEFAULT '{}',
    -- River job that created the version, so a retried job does not save it twice.
    job_id         bigint,
    CONSTRAINT schedules_published_at CHECK ((status = 'published') = (published_at IS NOT NULL))
);
CREATE UNIQUE INDEX schedules_week_version_key ON schedules (week_start, version);
CREATE UNIQUE INDEX schedules_job_key ON schedules (job_id) WHERE job_id IS NOT NULL;
CREATE INDEX schedules_upload_idx ON schedules (upload_id) WHERE upload_id IS NOT NULL;

CREATE TABLE schedule_days (
    schedule_id     bigint NOT NULL REFERENCES schedules (id) ON DELETE CASCADE,
    employee_id     bigint NOT NULL REFERENCES employees (id) ON DELETE RESTRICT,
    zone_id         bigint NOT NULL REFERENCES zones (id) ON DELETE RESTRICT,
    -- Row order in the image, to show people as the admin knows them.
    position        integer NOT NULL CHECK (position >= 0),
    date            date NOT NULL,
    kind            text NOT NULL CHECK (kind IN ('work', 'rest', 'status')),
    status_id       bigint REFERENCES statuses (id) ON DELETE SET NULL,
    status_code     text NOT NULL DEFAULT '' CHECK (char_length(status_code) <= 10),
    -- Minutes since midnight.
    entry_min       integer CHECK (entry_min BETWEEN -1440 AND 2880),
    lunch_start     integer CHECK (lunch_start BETWEEN 0 AND 2880),
    lunch_end       integer CHECK (lunch_end BETWEEN 0 AND 2880),
    lunch_tentative boolean NOT NULL DEFAULT false,
    mutator_id      bigint REFERENCES mutators (id) ON DELETE SET NULL,
    mutator_code    text NOT NULL DEFAULT '' CHECK (char_length(mutator_code) <= 32),
    note            text NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
    raw_text        text NOT NULL DEFAULT '' CHECK (char_length(raw_text) <= 200),
    PRIMARY KEY (schedule_id, employee_id, date)
);
CREATE INDEX schedule_days_employee_idx ON schedule_days (employee_id);
CREATE INDEX schedule_days_zone_idx ON schedule_days (zone_id);

CREATE TABLE conflicts (
    schedule_id  bigint NOT NULL REFERENCES schedules (id) ON DELETE CASCADE,
    position     integer NOT NULL CHECK (position >= 0),
    zone_id      bigint REFERENCES zones (id) ON DELETE SET NULL,
    zone_name    text NOT NULL CHECK (char_length(zone_name) <= 200),
    date         date NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('lunch_overlap', 'rest_limit')),
    employee_ids bigint[] NOT NULL DEFAULT '{}',
    possible     boolean NOT NULL DEFAULT false,
    detail       text NOT NULL DEFAULT '',
    PRIMARY KEY (schedule_id, position)
);

-- +goose Down
DROP TABLE conflicts;
DROP TABLE schedule_days;
DROP TABLE schedules;
