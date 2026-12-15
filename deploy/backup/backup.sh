#!/usr/bin/env bash
# Daily backup of dailyworktime: a compressed custom-format pg_dump of the database and
# a tar of the storage volume (uploaded originals), written with mode 600 into BACKUP_DIR
# and rotated after RETENTION_DAYS days. Run it on the host (cron or the systemd timer
# next to this file); it needs docker and the production stack up.
#
# No secret goes through the command line: pg_dump runs inside the postgres container as
# the postgres superuser over its local socket (no password), and the optional encryption
# uses only the PUBLIC age key.
#
# Environment (all optional):
#   COMPOSE_FILE     compose file of the stack (default: ../docker-compose.yml next to this script)
#   BACKUP_DIR       destination folder, ideally another disk or volume (default: /var/backups/dailyworktime)
#   RETENTION_DAYS   delete backups older than this many days (default: 14)
#   AGE_RECIPIENT    age public key (age1...) or path to a recipients file; if set, the files are
#                    encrypted (.age) and the plain ones are never written to disk
#   STORAGE_VOLUME   Docker volume with the uploads (default: dailyworktime_storage)
#   TOOL_IMAGE       image with tar used to read the volume (default: postgres:17)
set -euo pipefail
umask 077

script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
compose_file=${COMPOSE_FILE:-"$script_dir/../docker-compose.yml"}
backup_dir=${BACKUP_DIR:-/var/backups/dailyworktime}
retention_days=${RETENTION_DAYS:-14}
storage_volume=${STORAGE_VOLUME:-dailyworktime_storage}
tool_image=${TOOL_IMAGE:-postgres:17}
age_recipient=${AGE_RECIPIENT:-}

case "$retention_days" in
  '' | *[!0-9]*) echo "RETENTION_DAYS must be a whole number" >&2; exit 2 ;;
esac
if [ -n "$age_recipient" ] && ! command -v age >/dev/null 2>&1; then
  echo "AGE_RECIPIENT is set but age is not installed" >&2
  exit 2
fi

mkdir -p "$backup_dir"
chmod 700 "$backup_dir"
stamp=$(date -u +%Y%m%dT%H%M%SZ)
db_file="$backup_dir/db-$stamp.dump"
files_file="$backup_dir/storage-$stamp.tar.gz"

# write_out FILE: stdin -> FILE.part (encrypted when a key is configured), mode 600.
# The file only gets its final name in finalize, after the whole pipeline succeeded, so a
# failed pg_dump or tar never leaves something that looks like a good backup.
write_out() {
  local target=$1
  if [ -n "$age_recipient" ]; then
    local recipient_arg=(-r "$age_recipient")
    [ -f "$age_recipient" ] && recipient_arg=(-R "$age_recipient")
    age "${recipient_arg[@]}" -o "$target.age.part"
  else
    cat >"$target.part"
  fi
}

# finalize FILE: gives the finished .part its final name.
finalize() {
  local target=$1
  [ -n "$age_recipient" ] && target="$target.age"
  chmod 600 "$target.part"
  mv "$target.part" "$target"
}

cleanup() { rm -f "$backup_dir"/*.part "$backup_dir"/*.age.part; }
trap cleanup EXIT

docker compose -f "$compose_file" exec -T postgres \
  pg_dump -U postgres -d dailyworktime --format=custom --compress=9 | write_out "$db_file"
finalize "$db_file"

docker run --rm --network none --entrypoint tar -v "$storage_volume":/data:ro "$tool_image" \
  -C /data -czf - . | write_out "$files_file"
finalize "$files_file"

# Rotation: only this script's own file names, older than RETENTION_DAYS.
find "$backup_dir" -maxdepth 1 -type f \
  \( -name 'db-*.dump' -o -name 'db-*.dump.age' -o -name 'storage-*.tar.gz' -o -name 'storage-*.tar.gz.age' \) \
  -mtime +"$retention_days" -delete

echo "backup $stamp written to $backup_dir"
