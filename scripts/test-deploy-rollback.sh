#!/usr/bin/env bash
# Run only the remote payload in a temporary directory, without SSH or systemd.
set -euo pipefail
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
sed '1,/<<.REMOTE.$/d; /^REMOTE$/,$d' "$(dirname "$0")/../deploy.sh" > "$root/payload"
grep -q 'systemctl restart' "$root/payload"
export SERVICE_NAME=fixture BIN_NAME=claudy DB_FILE=fixture.db
sudo() {
  case "$1 $2" in
    "systemctl restart") echo changed > "$DB_FILE"; echo stale > "$DB_FILE-wal"; return 1 ;;
    "systemctl stop") return "$stop_status" ;;
    "systemctl start") touch started ;;
    *) return 1 ;;
  esac
}
curl() { return 1; }
export -f sudo curl
for stop_status in 0 1; do
  export stop_status REMOTE_DIR="$root/$stop_status"
  mkdir -p "$REMOTE_DIR/backups"
  cd "$REMOTE_DIR"
  echo old > claudy
  mkdir data
  DB_FILE=fixture.db
  if [[ $stop_status == 0 ]]; then DB_FILE=./data/luxora.db; fi
  echo before > "$DB_FILE"
  printf '%s\n' '#!/bin/sh' 'cp "$DB_PATH" "$2"' > claudy.new
  if [[ $stop_status == 0 ]]; then
    if DB_FILE="" bash "$root/payload"; then exit 1; fi
  elif bash "$root/payload"; then exit 1; fi
  if [[ $stop_status == 0 ]]; then
    [[ -e started && $(cat claudy) == old && $(cat "$DB_FILE") == before && ! -e "$DB_FILE-wal" ]]
  else
    [[ ! -e started && $(cat "$DB_FILE") == changed && -e "$DB_FILE-wal" ]]
  fi
done
