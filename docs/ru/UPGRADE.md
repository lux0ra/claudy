# Обновление, резервное копирование и откат

[English](../UPGRADE.md) · **Русский**

## Обновление из веб-интерфейса (v2.2.2+)

С v2.6.6 Claudy использует `ADMIN_PASSWORD` и `ADMIN_PASSWORD_HASH` для первоначальной настройки администратора, когда пароль ещё не сохранён. Меняйте пароль в **Settings → Account**.

> **Откат на v2.6.0 или v2.6.5.** При запуске эти версии отдают приоритет паролю из окружения. Устаревший `ADMIN_PASSWORD` или `ADMIN_PASSWORD_HASH` может перезаписать пароль в SQLite и аннулировать действующие сессии. Перед запуском старого бинарника убедитесь, что пароль в окружении службы соответствует паролю в восстанавливаемом снимке базы.

Claudy умеет проверять и устанавливать подписанные релизы из `github.com/lux0ra/claudy` в разделе **Software Update** на вкладке **Settings → Updates**:

- **Режимы**: `Manual`, `Notify` (по умолчанию — проверка раз в 24 часа), `Auto Patch` (стабильные патчи и hotfix) и `Auto All` (все стабильные релизы).
- **Проверка безопасности**: скачивает `checksums.txt` и `checksums.txt.sig` только с официальных хостов GitHub, проверяет подпись Ed25519 встроенным публичным ключом, потоково сохраняет бинарник Linux AMD64/ARM64 с проверкой SHA-256, проверяет ELF-архитектуру и вывод `--version`.
- **Безопасная установка и откат**: переводит сервер в режим обслуживания (`503` на новые изменяющие запросы с ожиданием завершения текущих операций), создаёт снимок SQLite (`VACUUM INTO`), `.env`, `session.key`, ключей S3 и текущего бинарника, затем запускает изолированный `systemd.path` oneshot-помощник (`/usr/local/libexec/claudy-updater-<service>`, владелец `root:root`, права `0755`) с жёстко заданными путями. Помощник повторно проверяет подпись Ed25519, SHA-256, ELF и целостность бэкапа SQLite до замены, после рестарта проверяет `/api/health`, `/api/ready` и `/api/info` (при приостановленных изменяющих запросах и фоновой очистке) и автоматически откатывает бинарник и БД с сохранением владельца и прав при любом сбое. Веб-сервер не имеет root-прав и не может изменять помощник или установленный бинарник.

### Подключение systemd-помощника на существующем сервере

При новой установке `install.sh` настраивает помощник автоматически. Для существующих установок (включая сервис `macshot-go` в нестандартном каталоге):

```bash
SERVICE_NAME=macshot-go \
INSTALL_DIR=/home/ubuntu/macshot-go \
DATA_DIR=/home/ubuntu/macshot-go/data \
BIN_NAME=macshot-api \
sudo bash install.sh --setup-updater
```

Добавьте в `.env` строки `UPDATE_SERVICE_NAME=macshot-go` и `UPDATE_TRIGGER_FILE=/home/ubuntu/macshot-go/data/.update-trigger`, затем перезапустите сервис.

### Подпись релизов в GitHub Actions

Один раз сгенерируйте пару ключей Ed25519 (`go run ./cmd/claudy-sign keygen`) и сохраните приватный ключ только в секрете GitHub Actions `CLAUDY_RELEASE_SIGNING_KEY`. При сборке по тегу `v*` публичный ключ автоматически встраивается в бинарники, а рядом с артефактами публикуется `checksums.txt.sig`.

## Автоматические бэкапы SQLite

Claudy ежедневно создаёт консистентную резервную копию базы через `VACUUM INTO` с проверкой `PRAGMA integrity_check` в директории `BACKUP_DIR` (по умолчанию `/var/lib/claudy/backups` при установке через `install.sh`, хранятся последние 7 копий с именами `claudy-YYYYMMDD-HHMMSS.db`).

> [!WARNING]
> Бэкап SQLite сохраняет метаданные файлов, короткие ссылки, заметки, токены и аналитику, но **не** копирует сами медиафайлы на локальном диске или в объектном хранилище.

Ручное создание бэкапа через CLI:

```bash
DB_PATH=/var/lib/claudy/claudy.db /opt/claudy/claudy --backup /var/lib/claudy/backups/manual.db
```

## Безопасное обновление через `deploy.sh`

Скрипт `deploy.sh` локально собирает фронтенд, прогоняет тесты фронтенда и `go test -race`, кросс-компилирует бинарник, делает резервные копии `.env`, предыдущего бинарника (`claudy.prev`) и SQLite (`--backup`), перезапускает systemd и проверяет работу сервиса:

```bash
DEPLOY_USER=ubuntu \
DEPLOY_DIR=/opt/claudy \
DEPLOY_SERVICE=claudy \
DEPLOY_BIN=claudy \
DEPLOY_DB=/var/lib/claudy/claudy.db \
bash deploy.sh /path/to/ssh.key your.server.ip amd64
```

После любого обновления проверяйте фактическую версию запущенного бинарника (не ограничивайтесь HTTP `200` от `/api/health`):

```bash
/opt/claudy/claudy --version
curl -fsS http://127.0.0.1:8081/api/ready
curl -fsS http://127.0.0.1:8081/api/info
```

## Откат и восстановление базы

### Вариант А: откат встроенного updater

При сбое проверки health, readiness или версии systemd-помощник автоматически восстанавливает предыдущий бинарник и снимок SQLite. Для ручного отката после завершённого встроенного обновления используйте каталог `/var/lib/claudy/backups/update-YYYYMMDD_HHMMSS/`:

```bash
BACKUP_DIR=/var/lib/claudy/backups/update-<TIMESTAMP>
sudo systemctl stop claudy
sudo cp "$BACKUP_DIR/db.sqlite" /var/lib/claudy/claudy.db
sudo rm -f /var/lib/claudy/claudy.db-wal /var/lib/claudy/claudy.db-shm
sudo chown claudy:claudy /var/lib/claudy/claudy.db
sudo install -m 755 -o root -g root "$BACKUP_DIR/binary.prev" /opt/claudy/claudy
sudo systemctl start claudy
```

### Вариант Б: ручной откат / после `deploy.sh`

Восстановите регулярный снимок (`claudy-YYYYMMDD-HHMMSS.db`) или ручной файл `--backup` вместе с `/opt/claudy/claudy.prev`:

```bash
sudo systemctl stop claudy
sudo cp /var/lib/claudy/backups/claudy-<TIMESTAMP>.db /var/lib/claudy/claudy.db
sudo rm -f /var/lib/claudy/claudy.db-wal /var/lib/claudy/claudy.db-shm
sudo chown claudy:claudy /var/lib/claudy/claudy.db
sudo mv -f /opt/claudy/claudy.prev /opt/claudy/claudy
sudo systemctl start claudy
```

<details>
<summary>Заметки по старым миграциям (v2.1.x – v2.2.1)</summary>

### Ключи S3 и восстановление сессий

Перед обновлением старых установок с ключами S3 в SQLite сохраните снимок через `--backup`, бинарник, настройки и файлы. При первом запуске ключи S3 переносятся в приватный файл `.claudy-s3-*.json` (`0600`) рядом с базой (`SELECT value FROM app_settings WHERE key='s3_credentials_file'`). Сохраняйте этот файл вместе со снимком и восстанавливайте с владельцем сервиса и правами `0600`. После отката на старый снимок смените `session.key`, чтобы отозванные сессии не стали снова действительными.

### Обновление до v2.2.1 (схема v5)

Схема v5 сохраняет записи `pending_deletes` из v4 без известного места хранения (`SELECT storage_type, bucket, filename FROM pending_deletes WHERE destination = '';`). Они скрыты от импорта и не удаляются автоматически. Для локального хранилища и бэкапов требуется ФС с поддержкой жёстких ссылок.

### Откат на v2.1.0

Начиная с **v2.1.1**, хеши паролей администратора (Setup Wizard) автоматически обновляются до **Argon2id** (`$argon2id$...`) при входе, а ключ подписи сессий хранится в `SESSION_SECRET_FILE` (`/var/lib/claudy/session.key`, `0600`) вне бэкапов SQLite. При откате установки Setup Wizard на v2.1.0 обязательно восстанавливайте бэкап SQLite вместе с `claudy.prev`.

</details>
