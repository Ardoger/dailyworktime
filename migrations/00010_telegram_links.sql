-- +goose Up
-- Telegram links (PLAN 9): a Telegram user asks to be one employee and an
-- admin approves or rejects it. A request is pending until it expires
-- (expires_at, 7 days after requested_at); one Telegram user has at most one
-- active (pending or approved) link and one employee at most one approved.
-- chat_id is where the bot writes to that user.
CREATE TABLE telegram_links (
    id               bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    employee_id      bigint NOT NULL REFERENCES employees (id) ON DELETE CASCADE,
    telegram_user_id bigint NOT NULL CHECK (telegram_user_id > 0),
    chat_id          bigint NOT NULL,
    status           text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'rejected', 'revoked', 'expired')),
    requested_at     timestamptz NOT NULL,
    expires_at       timestamptz NOT NULL,
    decided_at       timestamptz,
    -- Admin who approved or rejected it; null for the user's own revocation.
    decided_by       bigint REFERENCES admins (id) ON DELETE SET NULL,
    CONSTRAINT telegram_links_expiry CHECK (expires_at > requested_at)
);
CREATE UNIQUE INDEX telegram_links_user_active_key ON telegram_links (telegram_user_id)
    WHERE status IN ('pending', 'approved');
CREATE UNIQUE INDEX telegram_links_employee_approved_key ON telegram_links (employee_id)
    WHERE status = 'approved';
CREATE INDEX telegram_links_employee_idx ON telegram_links (employee_id);

-- admins.telegram_user_id exists since 00003; a Telegram user id is positive.
ALTER TABLE admins ADD CONSTRAINT admins_telegram_user_id_positive
    CHECK (telegram_user_id IS NULL OR telegram_user_id > 0);

-- +goose Down
ALTER TABLE admins DROP CONSTRAINT admins_telegram_user_id_positive;
DROP TABLE telegram_links;
