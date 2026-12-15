#!/usr/bin/env bash
# Restores a backup made by backup.sh into an EMPTY database (it refuses to touch a database
# that already has tables) and, optionally, the storage archive into an empty volume.
# Use it to prove a backup restores: point RESTORE_DB at a scratch name first.
#
#   restore.sh DB_DUMP [STORAGE_TAR]
#
# The dump and tar can be the .age files; then AGE_IDENTITY_FILE (the private key file)
# is required. Nothing secret goes through arguments: pg_restore runs inside the postgres
# container as the postgres superuser over its local socket.
#
# Environment (all optional):
#   COMPOSE_FILE        compose file of the stack (default: ../docker-compose.yml next to this script)
#   RESTORE_DB          target database (default: dailyworktime); created if missing, with owner dwt_migrate
#   AGE_IDENTITY_FILE   age private key file, for .age backups
#   RESTORE_VOLUME      volume for the storage archive (default: none: only the database is restored)
#   TOOL_IMAGE          image with tar (default: postgres:17)
# The roles dwt_migrate and dwt_app must exist (they do in a stack started from this repo's compose).
set -euo pipefail
umask 077

if [ "$#" -lt 1 ] || [ "$#" -gt 2 ]; then
  echo "usage: $0 DB_DUMP [STORAGE_TAR]" >&2
  exit 2
fi
db_file=$1
files_file=${2:-}
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
compose_file=${COMPOSE_FILE:-"$script_dir/../docker-compose.yml"}
restore_db=${RESTORE_DB:-dailyworktime}
restore_volume=${RESTORE_VOLUME:-}
tool_image=${TOOL_IMAGE:-postgres:17}
identity_file=${AGE_IDENTITY_FILE:-}

case "$restore_db" in
  '' | *[!a-zA-Z0-9_]*) echo "RESTORE_DB may only contain letters, digits and _" >&2; exit 2 ;;
esac
[ -f "$db_file" ] || { echo "no such file: $db_file" >&2; exit 2; }
if [ -n "$files_file" ] && [ -z "$restore_volume" ]; then
  echo "a storage archive needs RESTORE_VOLUME (the target volume)" >&2
  exit 2
fi

# read_in FILE: FILE (decrypted when it ends in .age) -> stdout.
read_in() {
  case "$1" in
    *.age)
      [ -n "$identity_file" ] || { echo "$1 is encrypted: set AGE_IDENTITY_FILE" >&2; return 2; }
      age -d -i "$identity_file" "$1" ;;
    *) cat "$1" ;;
  esac
}

psql_pg() { docker compose -f "$compose_file" exec -T postgres psql -U postgres -v ON_ERROR_STOP=1 -qtA "$@"; }

exists=$(psql_pg -d postgres -c "SELECT 1 FROM pg_database WHERE datname = '$restore_db'")
if [ -z "$exists" ]; then
  psql_pg -d postgres -c "CREATE DATABASE $restore_db OWNER dwt_migrate"
  psql_pg -d postgres -c "REVOKE ALL ON DATABASE $restore_db FROM PUBLIC"
  psql_pg -d postgres -c "GRANT CONNECT ON DATABASE $restore_db TO dwt_migrate, dwt_app"
fi
tables=$(psql_pg -d "$restore_db" -c "SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog', 'information_schema')")
if [ "$tables" != "0" ]; then
  echo "database $restore_db is not empty ($tables tables): refusing to restore over it" >&2
  exit 1
fi

# Same layout as 01-roles.sql in the init script, for a database created here: dwt_migrate
# (NOINHERIT; the superuser can still SET ROLE to it) owns public, dwt_app gets the data
# grants on whatever dwt_migrate creates.
psql_pg -d "$restore_db" -c "ALTER SCHEMA public OWNER TO dwt_migrate; REVOKE ALL ON SCHEMA public FROM PUBLIC; GRANT USAGE ON SCHEMA public TO dwt_app; ALTER DEFAULT PRIVILEGES FOR ROLE dwt_migrate IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO dwt_app; ALTER DEFAULT PRIVILEGES FOR ROLE dwt_migrate IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO dwt_app"

read_in "$db_file" | docker compose -f "$compose_file" exec -T postgres \
  pg_restore -U postgres -d "$restore_db" --exit-on-error --role=dwt_migrate
# pg_dump only emits ACL differences from the owner-only default, so it never writes a REVOKE:
# the default privileges set above (or by 01-roles.sql in an existing database) give dwt_app DML
# on every restored table. Re-apply exactly the revokes of migrations 00002 and 00006, so dwt_app
# cannot write the migration history, as after migrate up.
psql_pg -d "$restore_db" -c "REVOKE ALL ON TABLE public.goose_db_version FROM dwt_app; REVOKE ALL ON SEQUENCE public.goose_db_version_id_seq FROM dwt_app; DO \$\$ BEGIN IF to_regclass('public.river_migration') IS NOT NULL THEN REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON TABLE public.river_migration FROM dwt_app; END IF; END \$\$"
echo "database restored into $restore_db: $(psql_pg -d "$restore_db" -c "SELECT count(*) FROM pg_tables WHERE schemaname = 'public'") tables"

if [ -n "$files_file" ]; then
  # The tar entries keep the owner they were saved with (uid 10001, the app's user).
  read_in "$files_file" | docker run --rm -i --network none --user 0:0 --entrypoint tar \
    -v "$restore_volume":/data "$tool_image" -C /data -xzpf -
  echo "storage restored into volume $restore_volume"
fi
