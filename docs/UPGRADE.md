# Upgrade, Backup & Rollback Guide

**English** · [Русский](ru/UPGRADE.md)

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
