-- +goose Up
-- What the extract job leaves for the review of an upload: the merged rows
-- and cells (grid + text read by Claude), the draft computed with the rules
-- and its conflicts. Text read from the image is untrusted: it is stored as
-- data (bounded, never interpreted) and the review shows it as plain text.
-- Warnings are readable Spanish messages for the review page.

ALTER TABLE uploads ADD COLUMN warnings text[] NOT NULL DEFAULT '{}';

CREATE TABLE upload_rows (
    upload_id   bigint NOT NULL REFERENCES uploads (id) ON DELETE CASCADE,
    -- Position below the header, from 0.
    row_index   integer NOT NULL CHECK (row_index >= 0),
    kind        text NOT NULL CHECK (kind IN ('zone', 'employee', 'empty')),
    raw_name    text NOT NULL DEFAULT '' CHECK (char_length(raw_name) <= 200),
    -- Catalog name of the row's zone, or the name as read when unknown.
    zone_name   text NOT NULL DEFAULT '' CHECK (char_length(zone_name) <= 200),
    zone_id     bigint REFERENCES zones (id) ON DELETE SET NULL,
    employee_id bigint REFERENCES employees (id) ON DELETE SET NULL,
    -- A proposed new zone or employee: the admin confirms it, nothing is
    -- created on its own.
    proposal    text NOT NULL DEFAULT '' CHECK (proposal IN ('', 'new_zone', 'new_employee')),
    warnings    text[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (upload_id, row_index)
);

CREATE TABLE upload_cells (
    upload_id          bigint NOT NULL,
    row_index          integer NOT NULL,
    day                smallint NOT NULL CHECK (day BETWEEN 1 AND 7),
    raw_text           text NOT NULL DEFAULT '' CHECK (char_length(raw_text) <= 200),
    color_hex          text NOT NULL DEFAULT '' CHECK (color_hex = '' OR color_hex ~ '^#[0-9A-F]{6}$'),
    mutator_id         bigint REFERENCES mutators (id) ON DELETE SET NULL,
    -- null when the grid did not cover the cell.
    confidence         double precision CHECK (confidence BETWEEN 0 AND 1),
    corrected_by_admin boolean NOT NULL DEFAULT false,
    -- Draft: '' when the cell cannot be read (parse_error says why).
    draft_kind         text NOT NULL DEFAULT '' CHECK (draft_kind IN ('', 'work', 'rest', 'status')),
    status_code        text NOT NULL DEFAULT '' CHECK (char_length(status_code) <= 10),
    -- Minutes since midnight.
    entry_min          integer CHECK (entry_min BETWEEN -1440 AND 2880),
    lunch_start        integer CHECK (lunch_start BETWEEN 0 AND 2880),
    lunch_end          integer CHECK (lunch_end BETWEEN 0 AND 2880),
    lunch_tentative    boolean NOT NULL DEFAULT false,
    note               text NOT NULL DEFAULT '' CHECK (char_length(note) <= 200),
    parse_error        text NOT NULL DEFAULT '' CHECK (char_length(parse_error) <= 500),
    warnings           text[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (upload_id, row_index, day),
    FOREIGN KEY (upload_id, row_index) REFERENCES upload_rows (upload_id, row_index) ON DELETE CASCADE
);
CREATE INDEX upload_cells_mutator_idx ON upload_cells (mutator_id) WHERE mutator_id IS NOT NULL;

CREATE TABLE upload_conflicts (
    upload_id bigint NOT NULL REFERENCES uploads (id) ON DELETE CASCADE,
    position  integer NOT NULL CHECK (position >= 0),
    zone_name text NOT NULL CHECK (char_length(zone_name) <= 200),
    zone_id   bigint REFERENCES zones (id) ON DELETE SET NULL,
    day       smallint NOT NULL CHECK (day BETWEEN 1 AND 7),
    kind      text NOT NULL CHECK (kind IN ('lunch_overlap', 'rest_limit')),
    employees text[] NOT NULL DEFAULT '{}',
    possible  boolean NOT NULL DEFAULT false,
    detail    text NOT NULL DEFAULT '',
    PRIMARY KEY (upload_id, position)
);

CREATE INDEX upload_rows_zone_idx ON upload_rows (zone_id) WHERE zone_id IS NOT NULL;
CREATE INDEX upload_rows_employee_idx ON upload_rows (employee_id) WHERE employee_id IS NOT NULL;
CREATE INDEX upload_conflicts_zone_idx ON upload_conflicts (zone_id) WHERE zone_id IS NOT NULL;

-- +goose Down
DROP TABLE upload_conflicts;
DROP TABLE upload_cells;
DROP TABLE upload_rows;
ALTER TABLE uploads DROP COLUMN warnings;
