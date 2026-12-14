-- +goose Up
-- Administrators sign in with email and an argon2id password (PHC string).
-- The email is stored normalized (trimmed, lower case) so it is unique
-- regardless of how it was typed.
CREATE TABLE admins (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email            text NOT NULL,
    password_hash    text NOT NULL,
    telegram_user_id bigint,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT admins_email_normalized CHECK (email <> '' AND email = lower(btrim(email))),
    CONSTRAINT admins_password_argon2id CHECK (password_hash LIKE '$argon2id$%')
);
CREATE UNIQUE INDEX admins_email_key ON admins (email);
CREATE UNIQUE INDEX admins_telegram_user_id_key ON admins (telegram_user_id) WHERE telegram_user_id IS NOT NULL;

-- Server-side sessions. id is the SHA-256 of the cookie token: the token
-- itself is never stored. expires_at is absolute; last_seen_at drives the
-- inactivity timeout.
CREATE TABLE sessions (
    id           bytea PRIMARY KEY CHECK (octet_length(id) = 32),
    subject      text NOT NULL CHECK (subject IN ('admin', 'employee')),
    subject_id   bigint NOT NULL,
    created_at   timestamptz NOT NULL,
    last_seen_at timestamptz NOT NULL,
    expires_at   timestamptz NOT NULL
);
CREATE INDEX sessions_subject_idx ON sessions (subject, subject_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

-- Admin actions (rules, publishing, Telegram links, admin management).
-- admin_id is null for actions run from the server CLI.
CREATE TABLE audit_log (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    admin_id   bigint REFERENCES admins (id) ON DELETE SET NULL,
    action     text NOT NULL CHECK (action <> ''),
    target     text NOT NULL DEFAULT '',
    detail     jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_log_created_at_idx ON audit_log (created_at);

-- +goose Down
DROP TABLE audit_log;
DROP TABLE sessions;
DROP TABLE admins;
