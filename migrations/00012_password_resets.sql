-- +goose Up
-- Admin password recovery links (SEGURIDAD 14). id is the SHA-256 of the
-- token sent by e-mail: the token itself is never stored. A link expires 30
-- minutes after it was asked for and works once (used_at); asking for a new
-- one deletes the earlier links of the admin.
CREATE TABLE password_resets (
    id         bytea PRIMARY KEY CHECK (octet_length(id) = 32),
    admin_id   bigint NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    CONSTRAINT password_resets_expiry CHECK (expires_at > created_at)
);
CREATE INDEX password_resets_admin_idx ON password_resets (admin_id);
CREATE INDEX password_resets_expires_at_idx ON password_resets (expires_at);

-- +goose Down
DROP TABLE password_resets;
