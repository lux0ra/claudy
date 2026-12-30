# Краткий справочник API

[English](../API.md) · **Русский**

Это краткий справочник основных HTTP-маршрутов Claudy. Весь backend API находится под префиксом `/api/`; неизвестные маршруты `/api/*` всегда возвращают JSON `404` (`{"error":"API endpoint not found"}`).

## Публичные маршруты

| Метод | Путь | Описание |
|---|---|---|
| `GET` / `HEAD` | `/api/health` | Проверка работоспособности (`{"status":"ok","app":"claudy"}`) |
| `GET` | `/api/ready` | Проверка готовности (`{"status":"ready","version":"...","commit":"..."}`; `503`, если БД недоступна) |
| `GET` | `/api/info` | Возможности сервера (`version`, `api_version`, `license`, `source_url`, лимиты, `features`) |
| `GET` | `/api/files/{id}` | Публичные метаданные файла или заметки |
| `GET` | `/api/files/{id}/thumb` | JPEG-миниатюра (кешируется как `immutable`) |
| `GET` | `/api/files/{id}/text` | Исходный UTF-8 текст для текстовых, кодовых и Markdown-файлов |
| `GET` | `/api/files/{id}/archive` | Ограниченный read-only листинг содержимого ZIP без распаковки |
| `GET` | `/api/oembed?url=...` | Метаданные oEmbed 1.0 JSON для публичных файлов и открытых ссылок |

### Просмотр, прямая раздача и публичные ссылки

- `GET /{id}` — универсальная публичная страница (изображение, видео, аудио, PDF, просмотр ZIP, код с подсветкой, GFM Markdown с Mermaid/KaTeX или карточка скачивания) с Open Graph и oEmbed метатегами.
- `GET /{id}.{ext}` — прямой файл с `Accept-Ranges: bytes`, `ETag` и `304 Not Modified`. Потенциально опасные форматы (`.html`, `.svg`, `.js`, `.xml`) отдаются как `attachment` с `Content-Security-Policy: sandbox`.
- `GET /s/{key}` — публичная страница ссылки доступа к файлу или папке (режимы Галерея / Сетка / Список с Lightbox).
- **API публичных ссылок**: `GET /api/shares/{key}`, `POST /api/shares/{key}/unlock`, `GET/HEAD /api/shares/{key}/download`, `GET/HEAD /api/shares/{key}/files/{fileID}`, `GET /api/shares/{key}/thumb[/{fileID}]`, `GET /api/shares/{key}/text[/{fileID}]`, `GET /api/shares/{key}/archive[/{fileID}]`, `GET /api/shares/{key}/zip` (потоковый ZIP общей папки без приватных файлов).

## Загрузка файлов

Авторизация выполняется через заголовок `X-Upload-Token: <токен>` или `Authorization: Bearer <токен>` (поддерживаются как `UPLOAD_TOKEN` из `.env`, так и отдельные API-токены).

### Обычная multipart-загрузка

```bash
curl -X POST https://files.example.com/api/upload \
  -H "X-Upload-Token: $TOKEN" \
  -F "file=@screenshot.png"
```

Пример ответа:

```json
{
  "url": "https://files.example.com/K8xT2mQp4nWs.png",
  "raw_url": "https://files.example.com/K8xT2mQp4nWs.png",
  "view_url": "https://files.example.com/K8xT2mQp4nWs",
  "id": "K8xT2mQp4nWs",
  "filename": "K8xT2mQp4nWs.png",
  "size": 148291,
  "type": "image/png",
  "storage_type": "local"
}
```

### Возобновляемые загрузки по частям

| Метод | Путь | Описание |
|---|---|---|
| `POST` | `/api/uploads` | Создание сессии (`{"filename","size","storage?","retention_days?","pinned?"}`) |
| `HEAD` | `/api/uploads/{id}` | Запрос текущих `Upload-Offset` и `Upload-Length` |
| `PATCH` | `/api/uploads/{id}` | Дозапись чанка с заголовком `Upload-Offset` (`409` при несовпадении) |
| `POST` | `/api/uploads/{id}/complete` | Проверка целостности, SHA-256 дедупликация и атомарное завершение |
| `DELETE` | `/api/uploads/{id}` | Отмена сессии и удаление временного файла |

### Сетевой диск WebDAV (опционально)

После включения в **Настройки → Политики** Claudy открывает эндпоинт WebDAV Class 2 по пути `/dav/` с поддержкой `OPTIONS`, `PROPFIND`, `PROPPATCH`, `GET`, `HEAD`, `PUT`, `DELETE`, `MKCOL`, `MOVE`, `LOCK` и `UNLOCK` поверх виртуальных папок и файлов. Авторизация выполняется через HTTP Basic Auth: любое имя пользователя и API-токен с областью `webdav` в качестве пароля.

## Авторизация и административный API

Все изменяющие запросы аккаунта и админ-панели требуют `HttpOnly` cookie сессии (`claudy_session`) и привязанный к сессии заголовок `X-CSRF-Token`.

- **Авторизация и аккаунт**: `POST /api/auth/login`, `POST /api/auth/register`, `POST /api/auth/logout`, `GET /api/auth/me`, `POST /api/account/password`, `GET/PATCH /api/account/trash`
- **Passkeys (WebAuthn)**: `GET /api/auth/passkey/status`, `POST /api/auth/passkey/login/begin`, `POST /api/auth/passkey/login/finish`, `GET /api/account/passkeys`, `POST /api/account/passkeys/register/begin`, `POST /api/account/passkeys/register/finish`, `DELETE /api/account/passkeys/{id}`
- **Файлы и загрузки**: `GET /api/admin/files`, `PATCH/DELETE /api/admin/files/{id}` (включая `visibility`), `POST /api/admin/files/{id}/restore`, `POST /api/admin/files/{id}/move`, `GET /api/admin/files/{id}/neighbors`, `POST /api/admin/files/bulk`, `POST /api/admin/files/zip` (`ids` или рекурсивный `folder_id`), `POST /api/admin/upload`, `POST /api/admin/upload-url`
- **Папки, теги и заметки**: `GET/POST /api/admin/folders`, `PATCH/DELETE /api/admin/folders/{id}`, `POST /api/admin/folders/{id}/restore`, `GET/POST/DELETE /api/admin/folders/{id}/shares[/{userId}]`, `GET /api/admin/shared-folders`, `GET/POST/PATCH/DELETE /api/admin/tags[/{id}]`, `POST /api/admin/notes`
- **Ссылки доступа (Shares)**: `GET/POST /api/admin/shares`, `PATCH/DELETE /api/admin/shares/{id}`
- **Мониторинг и аудит**: `GET /api/admin/stats`, `GET /api/admin/analytics?range=24h|7d|30d`, `GET /api/admin/analytics/users[/{id}]`, `GET /api/admin/audit-log`
- **Правила хранилищ и обслуживание**: `GET/PATCH /api/admin/storage`, `POST/GET /api/admin/storage/moves`, `POST /api/admin/storage/moves/{id}/{cancel|retry}`, `POST/GET /api/admin/storage/integrity`, `POST /api/admin/storage/integrity/{id}/cancel`, `POST /api/admin/storage/orphans/scan`, `DELETE /api/admin/storage/orphans`, `POST /api/admin/storage/{oci|s3}/{discover|test}`
- **Политики, корзина и обновления**: `GET/PATCH /api/admin/policies/upload` (запрещённые расширения, удаление EXIF, автооптимизация, WebDAV), `GET/PATCH /api/admin/trash/settings`, `POST /api/admin/trash/empty`, `GET /api/admin/update`, `PATCH /api/admin/update/settings`, `POST /api/admin/update/{check|install}`
- **Пользователи, токены и бэкапы**: `GET/PATCH /api/admin/multiuser`, `GET/POST/PATCH/DELETE /api/admin/users[/{id}]`, `GET/POST/DELETE /api/admin/invites[/{id}]`, `GET/POST/PATCH/DELETE /api/admin/tokens[/{id}]`, `GET/POST /api/admin/backups`, `POST /api/admin/auth/rehash`
