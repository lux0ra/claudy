#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

KEY="${1:?Usage: bash deploy.sh /path/to/ssh.key <HOST> [amd64|arm64]}"
HOST="${2:?Usage: bash deploy.sh /path/to/ssh.key <HOST> [amd64|arm64]}"
ARCH="${3:-${ARCH:-amd64}}"

SSH_USER="${DEPLOY_USER:-ubuntu}"
REMOTE_DIR="${DEPLOY_DIR:-~/claudy}"
SERVICE_NAME="${DEPLOY_SERVICE:-claudy}"
BIN_NAME="${DEPLOY_BIN:-claudy}"
DB_FILE="${DEPLOY_DB:-}"

case "$ARCH" in
  amd64|arm64) ;;
  *) echo "Unsupported ARCH: $ARCH (use amd64 or arm64)"; exit 1 ;;
esac

command -v go >/dev/null || { echo "Install Go first"; exit 1; }
command -v npm >/dev/null || { echo "Install Node.js/npm locally to build the Svelte frontend"; exit 1; }

echo "==> Building Claudy Svelte 5 frontend locally..."
(
  cd web
  if [ -f package-lock.json ]; then
    npm ci --no-audit --no-fund
  else
    npm install --no-audit --no-fund
  fi
  npm test
  npm run check
  npm run build
)

echo "==> Running Go vet and race tests..."
go mod tidy
go vet ./...
go test -race ./...

VERSION="${DEPLOY_VERSION:-$(git describe --tags --exact-match 2>/dev/null | sed 's/^v//' || tr -d '[:space:]' < VERSION)}"
COMMIT="${DEPLOY_COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || echo dev)}"
LDFLAGS="-s -w -X macshot-go/internal/config.Version=${VERSION} -X macshot-go/internal/config.Commit=${COMMIT}"
if [ -n "${CLAUDY_RELEASE_PUBLIC_KEY:-}" ]; then
  LDFLAGS="${LDFLAGS} -X macshot-go/internal/updater.ReleasePublicKeyBase64=${CLAUDY_RELEASE_PUBLIC_KEY}"
fi

echo "==> Cross-compiling Claudy v${VERSION} (${COMMIT}) binary for linux/${ARCH} (CGO_ENABLED=0)..."
CGO_ENABLED=0 GOOS=linux GOARCH="$ARCH" go build -trimpath -ldflags="${LDFLAGS}" -o "$BIN_NAME" .

echo "==> Uploading binary to ${SSH_USER}@${HOST}:${REMOTE_DIR}..."
ssh -i "$KEY" "${SSH_USER}@${HOST}" "mkdir -p ${REMOTE_DIR}/data/files ${REMOTE_DIR}/data/backups ${REMOTE_DIR}/backups && chmod 700 ${REMOTE_DIR} ${REMOTE_DIR}/data ${REMOTE_DIR}/backups"
scp -i "$KEY" "$BIN_NAME" "${SSH_USER}@${HOST}:${REMOTE_DIR}/${BIN_NAME}.new"

echo "==> Creating backups, deploying, and verifying /api/health..."
ssh -i "$KEY" "${SSH_USER}@${HOST}" "REMOTE_DIR=${REMOTE_DIR} SERVICE_NAME=${SERVICE_NAME} BIN_NAME=${BIN_NAME} DB_FILE=${DB_FILE} bash -s" <<'REMOTE'
set -euo pipefail
cd "$REMOTE_DIR"
if [ -z "$DB_FILE" ]; then
  DB_FILE=./data/claudy.db
  if [ -f ./data/luxora.db ]; then DB_FILE=./data/luxora.db; fi
fi
umask 077
TS=$(date +%Y%m%d_%H%M%S)

if [ -f .env ]; then
  cp -a .env "backups/.env.${TS}.bak"
fi
if [ -f "$BIN_NAME" ]; then
  cp -f "$BIN_NAME" "${BIN_NAME}.prev"
  cp -a "$BIN_NAME" "backups/${BIN_NAME}.${TS}.bak"
  chmod 700 "${BIN_NAME}.prev"
fi

chmod 700 "${BIN_NAME}.new"
if [ -f "$DB_FILE" ]; then
  DB_PATH="$DB_FILE" "./${BIN_NAME}.new" --backup "backups/db.${TS}.db"
  if [ ! -s "backups/db.${TS}.db" ]; then
    echo "ERROR: Pre-deploy SQLite backup missing or empty; aborting update"
    exit 1
  fi
fi

mv -f "${BIN_NAME}.new" "$BIN_NAME"
HEALTH_OK=0
if sudo systemctl restart "$SERVICE_NAME"; then
  for i in $(seq 1 20); do
    if curl --max-time 3 -fsS http://127.0.0.1:8081/api/health >/dev/null 2>&1; then
      HEALTH_OK=1
      break
    fi
    sleep 1
  done
fi

if [ "$HEALTH_OK" -eq 1 ]; then
  echo "Health check passed!"
  exit 0
fi

echo "ERROR: Health check failed! Rolling back binary and SQLite database..."
sudo journalctl -u "$SERVICE_NAME" -n 30 --no-pager || true
sudo systemctl stop "$SERVICE_NAME" || { echo "Cannot safely restore a live database"; exit 1; }
if [ -f "backups/db.${TS}.db" ]; then
  staged=$(mktemp "${DB_FILE}.restore.XXXXXXXX")
  cp -p "backups/db.${TS}.db" "$staged"
  if [ -f "$DB_FILE" ]; then
    chmod --reference="$DB_FILE" "$staged" 2>/dev/null || chmod 600 "$staged"
    ln "$DB_FILE" "${staged}.failed"
  else
    chmod 600 "$staged"
  fi
  for suffix in -wal -shm; do
    if [ -f "${DB_FILE}${suffix}" ]; then
      mv "${DB_FILE}${suffix}" "${staged}.failed${suffix}"
    fi
  done
  mv -f "$staged" "$DB_FILE"
  echo "SQLite database restored from backups/db.${TS}.db"
fi
if [ -f "${BIN_NAME}.prev" ]; then
  mv -f "${BIN_NAME}.prev" "$BIN_NAME"
  sudo systemctl start "$SERVICE_NAME"
  echo "Rollback completed."
fi
exit 1
REMOTE
