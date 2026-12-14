-- +goose Up
-- The default privileges give dwt_app DML on every table dwt_migrate creates,
-- including goose's own bookkeeping table: the server must not rewrite the
-- migration history. Skipped where the role does not exist (test databases).
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'dwt_app') THEN
        REVOKE ALL ON TABLE goose_db_version FROM dwt_app;
        REVOKE ALL ON SEQUENCE goose_db_version_id_seq FROM dwt_app;
    END IF;
END
$$;
-- +goose StatementEnd

-- +goose Down
SELECT 1;
