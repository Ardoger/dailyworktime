#!/usr/bin/env bash
# Requests the sensitive paths of SEGURIDAD criterion 18 against a base URL and fails if
# any of them answers something other than 404 or the SPA page (never the file itself).
#
#   check-exposed.sh BASE_URL [curl options...]     e.g. check-exposed.sh https://example.duckdns.org
#   check-exposed.sh http://127.0.0.1:8080
set -euo pipefail

if [ "$#" -lt 1 ]; then
  echo "usage: $0 BASE_URL [curl options...]" >&2
  exit 2
fi
base=${1%/}
shift

paths=(
  /.env /.env.local /.env.production
  /.git/config /.git/HEAD /.gitignore
  /backup.sql /dump.sql /db.sql /backup.zip
  /docker-compose.yml /Dockerfile /Caddyfile
  /go.mod /go.sum /package.json
  /main.js.map /index.js.map /polyfills.js.map
  /storage/ /uploads/ /backups/ /migrations/
  '/api/../.env' '/%2e%2e/.env' '/..%2f.env' '/static/../.env'
  /debug/pprof/ /metrics /riverui/ /admin/river/
)

failures=0
for path in "${paths[@]}"; do
  out=$(mktemp)
  code=$(curl -sS --path-as-is --max-time 15 -o "$out" -w '%{http_code}' "$@" "$base$path" || echo 000)
  # The SPA fallback (index.html) is fine; any other 200 or an error status is not.
  if [ "$code" = 404 ] || { [ "$code" = 200 ] && grep -q '<app-root' "$out"; }; then
    printf 'ok    %s (%s)\n' "$path" "$code"
  else
    printf 'FAIL  %s answered %s\n' "$path" "$code" >&2
    failures=$((failures + 1))
  fi
  rm -f "$out"
done

if [ "$failures" -gt 0 ]; then
  echo "$failures sensitive path(s) not answering 404 or the SPA" >&2
  exit 1
fi
echo "no sensitive path exposed on $base"
