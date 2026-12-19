# Upgrade, Backup & Rollback Guide

**English** · [Русский](ru/UPGRADE.md)

## In-App Software Updates (v2.2.2+)

From v2.6.6, `ADMIN_PASSWORD` and `ADMIN_PASSWORD_HASH` initialize the default administrator only when no password is stored. Use **Settings → Account** to change the password.

> **Rollback to v2.6.0 or v2.6.5:** These versions give the environment credential priority at startup. A stale `ADMIN_PASSWORD` or `ADMIN_PASSWORD_HASH` can overwrite the password stored in SQLite and invalidate existing sessions. Before starting the older binary, make sure the effective credential in the service environment matches the password in the database snapshot being restored.

Claudy can check for and apply signed releases from `github.com/lux0ra/claudy` in the **Software Update** section under **Settings → Updates**:

- **Modes**: `Manual`, `Notify` (default — checks every 24 hours), `Auto Patch` (stable patches/hotfixes), and `Auto All` (all stable releases).
- **Verification**: Downloads `checksums.txt` + `checksums.txt.sig` from official GitHub hosts only, verifies the Ed25519 signature against the compiled-in public key, streams the Linux AMD64/ARM64 binary to disk while verifying SHA-256, validates the ELF architecture, and checks `--version`.
- **Safe Apply & Rollback**: Enters maintenance mode (blocks new writes with `503` while draining active uploads), snapshots SQLite (`VACUUM INTO`), `.env`, `session.key`, S3 credentials, and the current binary, then triggers a root-only-writable `systemd.path` oneshot helper (`/usr/local/libexec/claudy-updater-<service>`) with pinned paths. The helper re-verifies the Ed25519 signature, SHA-256, ELF architecture, and SQLite backup integrity before swapping, verifies `/api/health`, `/api/ready`, and `/api/info` after restart (while mutating requests and background cleanup stay paused), and rolls back binary and DB (preserving ownership and permissions) on any failure. The web server never runs as root and cannot modify the helper or installed binary.

### Enabling the systemd update helper on existing servers

Fresh installs via `install.sh` enable the helper automatically. For existing installations (including custom service names or directories such as `macshot-go`):

```bash
SERVICE_NAME=macshot-go \
INSTALL_DIR=/home/ubuntu/macshot-go \
DATA_DIR=/home/ubuntu/macshot-go/data \
BIN_NAME=macshot-api \
sudo bash install.sh --setup-updater
```

Add `UPDATE_SERVICE_NAME=macshot-go` and `UPDATE_TRIGGER_FILE=/home/ubuntu/macshot-go/data/.update-trigger` to `.env`, then restart the service.

### Release signing in GitHub Actions

Generate an Ed25519 keypair once (`go run ./cmd/claudy-sign keygen`) and store only the private key in GitHub Actions Secret `CLAUDY_RELEASE_SIGNING_KEY`. Tagged builds derive and embed the public key automatically and attach `checksums.txt.sig`.

## Automated SQLite Backups

Claudy creates daily consistent SQLite snapshots using `VACUUM INTO` followed by `PRAGMA integrity_check` in `BACKUP_DIR` (default `/var/lib/claudy/backups` on `install.sh` setups, keeping the last 7 copies named `claudy-YYYYMMDD-HHMMSS.db`).

> [!WARNING]
> SQLite backups protect file metadata, short links, notes metadata, API tokens, and analytics. They do **not** back up media files stored on local disk or object storage.

Create a manual backup at any time via CLI:

```bash
DB_PATH=/var/lib/claudy/claudy.db /opt/claudy/claudy --backup /var/lib/claudy/backups/manual.db
```

## Safe Upgrade via `deploy.sh`

`deploy.sh` builds the frontend locally, runs frontend + Go race tests, cross-compiles the static binary, creates pre-upgrade backups of `.env`, the previous binary (`claudy.prev`), and SQLite (`--backup`), restarts systemd, and verifies the running service:

```bash
DEPLOY_USER=ubuntu \
DEPLOY_DIR=/opt/claudy \
DEPLOY_SERVICE=claudy \
DEPLOY_BIN=claudy \
DEPLOY_DB=/var/lib/claudy/claudy.db \
bash deploy.sh /path/to/ssh.key your.server.ip amd64
```

Verify the actual running version after any upgrade (do not rely on HTTP `200` from `/api/health` alone):

```bash
/opt/claudy/claudy --version
curl -fsS http://127.0.0.1:8081/api/ready
curl -fsS http://127.0.0.1:8081/api/info
```

## Rollback & Database Restore

### Option A: Built-In Updater Rollback

If an in-app update fails health, readiness, or version verification, the systemd helper automatically restores both the previous binary and SQLite snapshot. To roll back manually after a completed in-app update, restore from `/var/lib/claudy/backups/update-YYYYMMDD_HHMMSS/`:

```bash
BACKUP_DIR=/var/lib/claudy/backups/update-<TIMESTAMP>
sudo systemctl stop claudy
sudo cp "$BACKUP_DIR/db.sqlite" /var/lib/claudy/claudy.db
sudo rm -f /var/lib/claudy/claudy.db-wal /var/lib/claudy/claudy.db-shm
sudo chown claudy:claudy /var/lib/claudy/claudy.db
sudo install -m 755 -o root -g root "$BACKUP_DIR/binary.prev" /opt/claudy/claudy
sudo systemctl start claudy
```

### Option B: Manual / `deploy.sh` Rollback

Restore a scheduled snapshot (`claudy-YYYYMMDD-HHMMSS.db`) or manual `--backup` file together with `/opt/claudy/claudy.prev`:

```bash
sudo systemctl stop claudy
sudo cp /var/lib/claudy/backups/claudy-<TIMESTAMP>.db /var/lib/claudy/claudy.db
sudo rm -f /var/lib/claudy/claudy.db-wal /var/lib/claudy/claudy.db-shm
sudo chown claudy:claudy /var/lib/claudy/claudy.db
sudo mv -f /opt/claudy/claudy.prev /opt/claudy/claudy
sudo systemctl start claudy
```

<details>
<summary>Legacy Migration Notes (v2.1.x – v2.2.1)</summary>

### S3 keys and session recovery

Before upgrading older installs with S3 credentials stored in SQLite, save a consistent pre-upgrade snapshot with `--backup`, the binary, configuration, and media. On first start, stored S3 credentials move to a private `.claudy-s3-*.json` file (`0600`) beside the database (`SELECT value FROM app_settings WHERE key='s3_credentials_file'`). Back up that key file alongside each snapshot and restore it with service ownership and mode `0600`. Rotate `session.key` after restoring an older snapshot so revoked sessions cannot become valid again.

### Upgrading to v2.2.1 (Schema v5)

Schema v5 preserves v4 `pending_deletes` rows without a known destination (`SELECT storage_type, bucket, filename FROM pending_deletes WHERE destination = '';`). They remain hidden from import and are never automatically deleted. Local storage and backups require a filesystem supporting hard links.

### Rolling back to v2.1.0

Starting with **v2.1.1**, Setup-Wizard admin password hashes transparently upgrade to **Argon2id** (`$argon2id$...`) on login, and the session signing secret is stored in `SESSION_SECRET_FILE` (`/var/lib/claudy/session.key`, `0600`) outside SQLite backups. When rolling back a Setup-Wizard installation to v2.1.0, always restore the pre-upgrade SQLite backup together with `claudy.prev`.

</details>
