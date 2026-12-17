# Обновление, резервное копирование и откат

[English](../UPGRADE.md) · **Русский**

## Обновление до 2.2.1

До обновления сохраните SQLite, конфигурацию и файлы. Схема v5 сохраняет заявки на удаление из v4 без известного места хранения. Автоматическое удаление и повторный импорт этих объектов заблокированы. При наличии таких облачных записей смена хранилища блокируется. Сверьте строки из запроса ниже с исходной конфигурацией и резервными копиями. Совпадения имени файла недостаточно для подтверждения принадлежности объекта.

Для локального хранилища и резервных копий нужна поддержка жёстких ссылок. При записи в S3 применяется условное создание. Если смена конфигурации вернула HTTP 409 во время передачи файлов, повторите её после завершения операций.

```sql
SELECT storage_type, bucket, filename FROM pending_deletes WHERE destination = '';
```

## Автоматические бэкапы SQLite

Claudy ежедневно создаёт консистентную резервную копию базы через `VACUUM INTO` с последующей проверкой `PRAGMA integrity_check` в директории `BACKUP_DIR` (по умолчанию `./data/backups`, хранятся последние 7 копий).

> [!WARNING]
> Бэкап SQLite сохраняет метаданные файлов, короткие ссылки, заметки, токены и аналитику, но **не** копирует сами медиафайлы на локальном диске или в Oracle Object Storage.

Ручное создание бэкапа через CLI:

```bash
DB_PATH=/var/lib/claudy/claudy.db /opt/claudy/claudy --backup /var/lib/claudy/backups/manual.db
```

## Безопасное обновление через `deploy.sh`

Скрипт `deploy.sh` локально собирает фронтенд, прогоняет тесты фронтенда и `go test -race`, кросс-компилирует бинарник, делает резервные копии `.env`, предыдущего бинарника (`claudy.prev`) и SQLite (`--backup`), перезапускает systemd и проверяет `/api/health`:

```bash
DEPLOY_USER=ubuntu \
DEPLOY_DIR=/var/lib/claudy \
DEPLOY_SERVICE=claudy \
DEPLOY_BIN=claudy \
DEPLOY_DB=./claudy.db \
bash deploy.sh /path/to/ssh.key your.server.ip amd64
```

При неудачной проверке `/api/health` скрипт автоматически останавливает сервис, восстанавливает резервную копию SQLite и предыдущий бинарник, после чего снова запускает сервис.

## Ручной откат и восстановление базы

> [!NOTE]
> Начиная с **v2.1.1**, хеши паролей администратора автоматически мигрируют на **Argon2id** (`$argon2id$...`) при успешном входе, а ключ подписи сессий хранится отдельно в `SESSION_SECRET_FILE` (`./data/session.key`, права `0600`) вне SQLite и её бэкапов. При откате установки Setup Wizard на **v2.1.0** после входа в v2.1.1 обязательно восстанавливайте резервную копию SQLite вместе с `claudy.prev`, чтобы v2.1.0 получила исходный `scrypt`-хеш. Установки с `ADMIN_PASSWORD` в `.env` совместимы при откате автоматически.

```bash
sudo systemctl stop claudy
cp /var/lib/claudy/backups/db.<TIMESTAMP>.db /var/lib/claudy/claudy.db
rm -f /var/lib/claudy/claudy.db-wal /var/lib/claudy/claudy.db-shm
mv -f /opt/claudy/claudy.prev /opt/claudy/claudy
sudo systemctl start claudy
```
