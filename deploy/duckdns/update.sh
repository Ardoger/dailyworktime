#!/usr/bin/env bash
# Updates the DuckDNS record of the server (the IP is detected by DuckDNS when empty).
# The token is read from a file with mode 600 and never appears in arguments, in the
# repository or in the output: curl gets the request from stdin (-K -).
#
#   DUCKDNS_DOMAIN=example DUCKDNS_TOKEN_FILE=/etc/dailyworktime/duckdns.token update.sh
#
# DUCKDNS_DOMAIN is the sub-domain only (without .duckdns.org). Cron example (every 5 min):
#   */5 * * * * DUCKDNS_DOMAIN=example /opt/dailyworktime/deploy/duckdns/update.sh >/dev/null 2>&1
set -euo pipefail
umask 077

domain=${DUCKDNS_DOMAIN:-}
token_file=${DUCKDNS_TOKEN_FILE:-/etc/dailyworktime/duckdns.token}

case "$domain" in
  '' | *[!a-z0-9-]*) echo "set DUCKDNS_DOMAIN to the sub-domain (lowercase letters, digits, -)" >&2; exit 2 ;;
esac
[ -f "$token_file" ] || { echo "token file not found: $token_file" >&2; exit 2; }
mode=$(stat -c '%a' "$token_file")
if [ "$mode" != 600 ] && [ "$mode" != 400 ]; then
  echo "token file must have mode 600 (it has $mode): chmod 600 $token_file" >&2
  exit 2
fi
token=$(tr -d '[:space:]' <"$token_file")
[ -n "$token" ] || { echo "token file is empty" >&2; exit 2; }

result=$(printf 'url = "https://www.duckdns.org/update?domains=%s&token=%s&ip="\n' "$domain" "$token" |
  curl -sS --max-time 20 --proto '=https' --tlsv1.2 -K -)
if [ "$result" != OK ]; then
  echo "DuckDNS update failed: $result" >&2
  exit 1
fi
echo "DuckDNS $domain updated"
