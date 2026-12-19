#!/usr/bin/env bash
# Claudy Universal Linux Installer (AMD64 & ARM64)
# Installs a single static Go binary + systemd service without Docker or Node.js.
set -euo pipefail

CLAUDY_USER="${CLAUDY_USER:-claudy}"
INSTALL_DIR="${INSTALL_DIR:-/opt/claudy}"
DATA_DIR="${DATA_DIR:-/var/lib/claudy}"
DB_PATH="${DB_PATH:-${DATA_DIR}/claudy.db}"
BACKUP_DIR="${BACKUP_DIR:-${DATA_DIR}/backups}"
SERVICE_NAME="${SERVICE_NAME:-claudy}"
BIN_NAME="${BIN_NAME:-claudy}"
HELPER_DIR="/usr/local/libexec"
HELPER_BIN="${HELPER_DIR}/claudy-updater-${SERVICE_NAME}"
SETUP_UPDATER_ONLY=0
BINARY_SRC=""

for arg in "$@"; do
  case "$arg" in
    --setup-updater) SETUP_UPDATER_ONLY=1 ;;
    *) BINARY_SRC="$arg" ;;
  esac
done

if [ "$(id -u)" -ne 0 ]; then
  echo "Please run as root (e.g. sudo bash install.sh [path-to-claudy-binary] | --setup-updater)"
  exit 1
fi

install_updater_units() {
  local state_file="${DATA_DIR}/update-state.json"
  local trigger_file="${DATA_DIR}/.update-trigger"
  local src_bin="${INSTALL_DIR}/${BIN_NAME}"

  if [ ! -f "$src_bin" ] || [ -L "$src_bin" ]; then
    echo "ERROR: ${src_bin} must be a regular binary file before enabling the updater"
    exit 1
  fi

  # Install a root-only-writable copy of the helper binary outside any web-user-writable directory.
  install -d -o root -g root -m 755 "$HELPER_DIR"
  install -o root -g root -m 755 "$src_bin" "$HELPER_BIN"

  cat > "/etc/systemd/system/${SERVICE_NAME}-update.path" <<PATHUNIT
[Unit]
Description=Watch for verified Claudy update trigger (${SERVICE_NAME})

[Path]
PathExists=${trigger_file}
Unit=${SERVICE_NAME}-update.service

[Install]
WantedBy=multi-user.target
PATHUNIT

  cat > "/etc/systemd/system/${SERVICE_NAME}-update.service" <<UPDUNIT
[Unit]
Description=Apply verified Claudy software update (${SERVICE_NAME})
After=network-online.target

[Service]
Type=oneshot
ExecStart=${HELPER_BIN} --apply-update ${state_file} --apply-service ${SERVICE_NAME} --apply-binary ${INSTALL_DIR}/${BIN_NAME} --apply-db ${DB_PATH} --apply-backup-dir ${BACKUP_DIR} --apply-helper ${HELPER_BIN}
TimeoutStartSec=120
PrivateTmp=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
UPDUNIT

  systemctl daemon-reload
  systemctl enable --now "${SERVICE_NAME}-update.path"
  echo "==> Installed root-isolated systemd update helper: ${HELPER_BIN}"
  echo "    Unit: ${SERVICE_NAME}-update.path -> ${SERVICE_NAME}-update.service"
  echo "    Ensure your .env includes:"
  echo "      UPDATE_SERVICE_NAME=${SERVICE_NAME}"
  echo "      UPDATE_TRIGGER_FILE=${trigger_file}"
}

if [ "$SETUP_UPDATER_ONLY" -eq 1 ]; then
  install_updater_units
  exit 0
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
# STORAGE_MODE=local (default; configurable in Settings -> Storage Mode)
DB_PATH=${DATA_DIR}/claudy.db
LOCAL_STORAGE_DIR=${DATA_DIR}/files
BACKUP_DIR=${DATA_DIR}/backups
LOCAL_STORAGE_LIMIT=30GB
MIN_FREE_DISK=5GB
RETENTION_DAYS=30
UPDATE_SERVICE_NAME=${SERVICE_NAME}
UPDATE_TRIGGER_FILE=${DATA_DIR}/.update-trigger
EOF
  chmod 600 "${DATA_DIR}/.env"
fi

# Keep INSTALL_DIR and binary root-owned (0755) so the unprivileged web user cannot overwrite it.
chown -R root:root "$INSTALL_DIR"
chmod 755 "$INSTALL_DIR" "${INSTALL_DIR}/${BIN_NAME}"
chown -R "${CLAUDY_USER}:${CLAUDY_USER}" "$DATA_DIR"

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
install_updater_units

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
