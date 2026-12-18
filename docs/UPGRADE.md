# Upgrade, Backup & Rollback Guide

**English** · [Русский](ru/UPGRADE.md)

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
