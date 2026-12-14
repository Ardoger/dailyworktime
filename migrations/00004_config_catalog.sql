-- +goose Up
-- Business-rule catalogs. The default rows are not inserted here: the Go code
-- seeds them from schedule.DefaultRules after the migrations (store.Migrate),
-- so the defaults live in one place.

CREATE TABLE zones (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 60),
    sort_order integer NOT NULL DEFAULT 0,
    -- null means the global rest_limit setting applies.
    rest_limit integer CHECK (rest_limit BETWEEN 0 AND 100),
    active     boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX zones_name_key ON zones (lower(name));

-- A person is identified by zone + normalized name: the same name may repeat
-- across zones. Employees with history are deactivated, never deleted.
CREATE TABLE employees (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    zone_id         bigint NOT NULL REFERENCES zones (id) ON DELETE RESTRICT,
    display_name    text NOT NULL CHECK (display_name = btrim(display_name) AND char_length(display_name) BETWEEN 1 AND 80),
    normalized_name text NOT NULL CHECK (normalized_name <> ''),
    aliases         text[] NOT NULL DEFAULT '{}',
    email           text NOT NULL DEFAULT '' CHECK (char_length(email) <= 254),
    email_opt_in    boolean NOT NULL DEFAULT false,
    active          boolean NOT NULL DEFAULT true,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT employees_opt_in_needs_email CHECK (NOT email_opt_in OR email <> '')
);
CREATE UNIQUE INDEX employees_zone_name_key ON employees (zone_id, normalized_name);

-- Entry times per day of the week (1 = Monday ... 7 = Sunday), in minutes
-- since midnight.
CREATE TABLE day_rules (
    day_of_week       smallint PRIMARY KEY CHECK (day_of_week BETWEEN 1 AND 7),
    entry_normal      smallint NOT NULL CHECK (entry_normal BETWEEN 0 AND 1439),
    entry_short_lunch smallint NOT NULL CHECK (entry_short_lunch BETWEEN 0 AND 1439)
);

CREATE TABLE mutators (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code             text NOT NULL CHECK (code ~ '^[a-z][a-z0-9_]{0,31}$'),
    name             text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 40),
    color_hex        text NOT NULL CHECK (color_hex ~ '^#[0-9A-F]{6}$'),
    entry_offset_min integer NOT NULL CHECK (entry_offset_min BETWEEN -720 AND 720),
    active           boolean NOT NULL DEFAULT true,
    sort_order       integer NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX mutators_code_key ON mutators (lower(code));

CREATE TABLE statuses (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code           text NOT NULL CHECK (char_length(code) BETWEEN 1 AND 10),
    name           text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 40),
    counts_as_rest boolean NOT NULL DEFAULT false,
    has_lunch      boolean NOT NULL DEFAULT false,
    active         boolean NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX statuses_code_key ON statuses (lower(code));

-- +goose Down
DROP TABLE statuses;
DROP TABLE mutators;
DROP TABLE day_rules;
DROP TABLE employees;
DROP TABLE zones;
