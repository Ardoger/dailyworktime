-- Runs once, when the data volume is created, as the superuser in the
-- application database. Two roles (least privilege):
--   dwt_migrate  owns the schema and runs the migrations (DDL).
--   dwt_app      the server: data only (SELECT/INSERT/UPDATE/DELETE and
--                sequences), no DDL, with a statement timeout.
-- Passwords come from the container environment (docker-compose.dev.yml).

\getenv migrate_password DWT_MIGRATE_PASSWORD
\getenv app_password DWT_APP_PASSWORD

CREATE ROLE dwt_migrate LOGIN PASSWORD :'migrate_password'
    NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
CREATE ROLE dwt_app LOGIN PASSWORD :'app_password'
    NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
ALTER ROLE dwt_app SET statement_timeout = '15s';

-- Nobody but the two roles connects; nobody creates schemas or temp tables
-- through PUBLIC.
REVOKE ALL ON DATABASE :"DBNAME" FROM PUBLIC;
GRANT CONNECT ON DATABASE :"DBNAME" TO dwt_migrate, dwt_app;

-- dwt_migrate owns public, so its migrations create the tables there.
ALTER SCHEMA public OWNER TO dwt_migrate;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO dwt_app;

-- Every table and sequence dwt_migrate creates is usable (not alterable) by
-- dwt_app.
ALTER DEFAULT PRIVILEGES FOR ROLE dwt_migrate IN SCHEMA public
    GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO dwt_app;
ALTER DEFAULT PRIVILEGES FOR ROLE dwt_migrate IN SCHEMA public
    GRANT USAGE, SELECT ON SEQUENCES TO dwt_app;
