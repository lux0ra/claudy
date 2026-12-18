#!/usr/bin/env bash
# Claudy Universal Linux Installer (AMD64 & ARM64)
# Installs a single static Go binary + systemd service without Docker or Node.js.
set -euo pipefail

CLAUDY_USER="${CLAUDY_USER:-claudy}"
INSTALL_DIR="${INSTALL_DIR:-/opt/claudy}"
DATA_DIR="${DATA_DIR:-/var/lib/claudy}"
SERVICE_NAME="${SERVICE_NAME:-claudy}"
BINARY_SRC="${1:-}"

if [ "$(id -u)" -ne 0 ]; then
  echo "Please run as root (e.g. sudo bash install.sh [path-to-claudy-binary])"
  exit 1
fi

ARCH="$(uname -m)"
case "$ARCH" in
  x86_64|amd64) GOARCH="amd64" ;;
  aarch64|arm64) GOARCH="arm64" ;;
  *) echo "Unsupported architecture: $ARCH"; exit 1 ;;
esac

echo "==> Installing Claudy (${GOARCH}) into ${INSTALL_DIR}..."

if ! id -u "$CLAUDY_USER" >/dev/null 2>&1; then
  useradd --system --home-dir "$DATA_DIR" --shell /usr/sbin/nologin "$CLAUDY_USER"
fi

mkdir -p "$INSTALL_DIR" "$DATA_DIR/files" "$DATA_DIR/backups"
chmod 700 "$DATA_DIR"

if [ -n "$BINARY_SRC" ] && [ -f "$BINARY_SRC" ]; then
  install -m 755 "$BINARY_SRC" "${INSTALL_DIR}/claudy"
elif [ -f "./claudy" ]; then
  install -m 755 "./claudy" "${INSTALL_DIR}/claudy"
elif [ -f "./claudy-linux-${GOARCH}" ]; then
  install -m 755 "./claudy-linux-${GOARCH}" "${INSTALL_DIR}/claudy"
else
  echo "Binary not found. Build locally with:"
  echo "  CGO_ENABLED=0 GOOS=linux GOARCH=${GOARCH} go build -trimpath -ldflags='-s -w' -o claudy ."
  echo "Then run: sudo bash install.sh ./claudy"
  exit 1
fi

if [ ! -f "${DATA_DIR}/.env" ]; then
  cat > "${DATA_DIR}/.env" <<EOF
# Claudy Configuration
# Leave UPLOAD_TOKEN / ADMIN_PASSWORD / BASE_URL empty to use the web Setup Wizard,
# or fill them in for headless setup.
LISTEN_ADDR=127.0.0.1:8081
STORAGE_MODE=local
DB_PATH=${DATA_DIR}/claudy.db
LOCAL_STORAGE_DIR=${DATA_DIR}/files
BACKUP_DIR=${DATA_DIR}/backups
LOCAL_STORAGE_LIMIT=30GB
MIN_FREE_DISK=5GB
RETENTION_DAYS=30
EOF
  chmod 600 "${DATA_DIR}/.env"
fi

chown -R "${CLAUDY_USER}:${CLAUDY_USER}" "$INSTALL_DIR" "$DATA_DIR"

cat > "/etc/systemd/system/${SERVICE_NAME}.service" <<UNIT
[Unit]
Description=Claudy Self-Hosted File Host
Wants=network-online.target
After=network-online.target

[Service]
User=${CLAUDY_USER}
Group=${CLAUDY_USER}
WorkingDirectory=${DATA_DIR}
EnvironmentFile=${DATA_DIR}/.env
ExecStart=${INSTALL_DIR}/claudy
Restart=on-failure
RestartSec=5
TimeoutStopSec=25
NoNewPrivileges=true
PrivateTmp=true
UMask=0077
ProtectSystem=full
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
PrivateDevices=true
RestrictSUIDSGID=true
RestrictRealtime=true
LockPersonality=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
CapabilityBoundingSet=
AmbientCapabilities=
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
UNIT

systemctl daemon-reload
systemctl enable "$SERVICE_NAME"
systemctl restart "$SERVICE_NAME"

echo "==> Waiting for health check..."
for i in $(seq 1 15); do
  if curl -fsS http://127.0.0.1:8081/api/health >/dev/null 2>&1; then
    echo "==> Claudy is running!"
    echo "    Check startup logs for your one-time Setup Token:"
    echo "    sudo journalctl -u ${SERVICE_NAME} -n 20 --no-pager"
    exit 0
  fi
  sleep 1
done

echo "Health check failed. Check logs with: sudo journalctl -u ${SERVICE_NAME} -n 40 --no-pager"
exit 1
