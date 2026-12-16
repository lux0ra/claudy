# Upgrade, Backup & Rollback Guide

**English** · [Русский](ru/UPGRADE.md)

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

```bash
sudo systemctl stop claudy
cp /var/lib/claudy/backups/db.<TIMESTAMP>.db /var/lib/claudy/claudy.db
rm -f /var/lib/claudy/claudy.db-wal /var/lib/claudy/claudy.db-shm
mv -f /opt/claudy/claudy.prev /opt/claudy/claudy
sudo systemctl start claudy
```
