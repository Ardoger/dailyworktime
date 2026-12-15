-- +goose Up
-- River's tables are created by store.Migrate (rivermigrate) before these
-- migrations, as dwt_migrate, so the default privileges let dwt_app work the
-- queue. Like goose's table, River's migration history stays read-only for
-- the server. Skipped where the role does not exist (test databases).
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'dwt_app')
        AND to_regclass('river_migration') IS NOT NULL THEN
        REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON TABLE river_migration FROM dwt_app;
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
SELECT 1;
