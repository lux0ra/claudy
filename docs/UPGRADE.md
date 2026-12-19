# Upgrade, Backup & Rollback Guide

**English** · [Русский](ru/UPGRADE.md)

## In-App Software Updates (v2.2.2+)

Claudy can check for and apply signed releases from `github.com/lux0ra/claudy` directly in **Settings → Software Update**:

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

## S3 keys and session recovery

Before first start, save a consistent pre-upgrade snapshot with `--backup`, the binary, configuration and media. Allow disk space for a SQLite rebuild and WAL. The first start moves stored S3 credentials to a private `.claudy-s3-*.json` file beside the database, rebuilds SQLite and truncates its WAL. Restart after resolving disk or reader conflicts. Older backups and WAL copies may contain plaintext keys. Keep them encrypted and rotate the keys when the rollback window closes.

Back up the matching key file separately for each snapshot. Its name is returned by `SELECT value FROM app_settings WHERE key='s3_credentials_file'`. Retain previous files while referenced. Stop the service and set aside the old database together with its WAL and SHM before restoring. Restore the matching key file beside the database with service ownership and mode 0600. Environment credentials remain supported. For an older binary use the pre-upgrade snapshot. Rotate the session signing secret after restoring an older snapshot or binary to prevent revoked sessions becoming valid again.

Logout revokes the current cookie. **Logout everywhere** revokes all admin sessions and leaves API tokens intact. Resumable uploads allow 8 open sessions per owner and 64 in total.

Existing systemd installations need a unit update to pick up the installer hardening. Keep the existing service user, paths and environment file. On installations under `/home/ubuntu/macshot-go`, the service must retain access to that directory. Verify the unit, reload systemd and test both local storage and OCI after restart.

## Upgrading to 2.2.1

Back up SQLite, configuration and media before upgrading. Schema v5 preserves v4 removal requests without a known destination. They remain hidden from import and are never automatically executed. A suspended cloud entry blocks switching destinations. Review the rows below against the original storage configuration and backups. Never infer ownership from a matching filename alone.

Local storage and backups require a filesystem supporting hard links. S3 writes use conditional creation. A storage configuration change can return HTTP 409 while transfers are active. Retry after they finish.

```sql
SELECT storage_type, bucket, filename FROM pending_deletes WHERE destination = '';
```

## Automated SQLite Backups

Claudy creates daily consistent SQLite snapshots using `VACUUM INTO` followed by `PRAGMA integrity_check` in `BACKUP_DIR` (default `./data/backups`, keeping the last 7 copies).

> [!WARNING]
> SQLite backups protect file metadata, short links, notes metadata, API tokens, and analytics. They do **not** back up media files stored on local disk or Oracle Object Storage.

Create a manual backup at any time via CLI:

```bash
DB_PATH=/var/lib/claudy/claudy.db /opt/claudy/claudy --backup /var/lib/claudy/backups/manual.db
```

## Safe Upgrade via `deploy.sh`

`deploy.sh` builds the frontend locally, runs frontend + Go race tests, cross-compiles the static binary, creates pre-upgrade backups of `.env`, the previous binary (`claudy.prev`), and SQLite (`--backup`), restarts systemd, and verifies `/api/health`:

```bash
DEPLOY_USER=ubuntu \
DEPLOY_DIR=/var/lib/claudy \
DEPLOY_SERVICE=claudy \
DEPLOY_BIN=claudy \
DEPLOY_DB=./claudy.db \
bash deploy.sh /path/to/ssh.key your.server.ip amd64
```

If `/api/health` fails after restart, `deploy.sh` automatically stops the service, restores both the pre-upgrade SQLite backup and the previous binary, and starts the service again.

## Manual Rollback / Database Restore

> [!NOTE]
> Starting with **v2.1.1**, admin password hashes transparently upgrade to **Argon2id** (`$argon2id$...`) on login, and the session signing secret is stored separately in `SESSION_SECRET_FILE` (`./data/session.key`, `0600`) outside SQLite backups. If you roll back a Setup-Wizard installation to **v2.1.0** after logging in on v2.1.1, always restore the pre-upgrade SQLite backup together with `claudy.prev` so v2.1.0 receives its original `scrypt` hash. Installations using `.env` `ADMIN_PASSWORD` remain compatible automatically.

```bash
sudo systemctl stop claudy
cp /var/lib/claudy/backups/db.<TIMESTAMP>.db /var/lib/claudy/claudy.db
rm -f /var/lib/claudy/claudy.db-wal /var/lib/claudy/claudy.db-shm
mv -f /opt/claudy/claudy.prev /opt/claudy/claudy
sudo systemctl start claudy
```
