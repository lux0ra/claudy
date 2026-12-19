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

### Просмотр и прямая раздача

- `GET /{id}` — универсальная публичная страница (изображение, видео, аудио, код с подсветкой, GFM Markdown с Mermaid/KaTeX или карточка скачивания) с Open Graph метатегами.
- `GET /{id}.{ext}` — прямой файл с `Accept-Ranges: bytes`, `ETag` и `304 Not Modified`. Потенциально опасные форматы (`.html`, `.svg`, `.js`, `.xml`) отдаются как `attachment` с `Content-Security-Policy: sandbox`.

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

## Авторизация и административный API

Все изменяющие запросы требуют `HttpOnly` cookie сессии (`claudy_session`) и привязанный к сессии заголовок `X-CSRF-Token`.

- **Авторизация**: `POST /api/auth/login`, `POST /api/auth/logout`, `GET /api/auth/me`
- **Файлы**: `GET /api/admin/files`, `PATCH /api/admin/files/{id}` (включая `visibility`), `DELETE /api/admin/files/{id}`, `POST /api/admin/files/{id}/move`, `POST /api/admin/files/bulk`, `POST /api/admin/files/zip`
- **Ссылки доступа (Shares)**: `GET/POST /api/admin/shares`, `PATCH/DELETE /api/admin/shares/{id}`, публичные `GET /api/shares/{key}`, `POST /api/shares/{key}/unlock`, `GET /api/shares/{key}/download`
- **Заметки**: `POST /api/admin/notes` (`title`, `content`, `language`, `retention_days`, `pinned`)
- **Мониторинг**: `GET /api/admin/stats`, `GET /api/admin/analytics?range=24h|7d|30d`
- **Хранилище**: `GET /api/admin/storage`, `PATCH /api/admin/storage`, `POST /api/admin/storage/oci/discover`, `POST /api/admin/storage/oci/test`, `POST /api/admin/storage/s3/discover`, `POST /api/admin/storage/s3/test`
- **Токены и бэкапы**: `GET/POST /api/admin/tokens`, `PATCH/DELETE /api/admin/tokens/{id}`, `GET/POST /api/admin/backups`
- **Перехеширование пароля**: `POST /api/admin/auth/rehash` (явное перехеширование текущего пароля администратора в актуальные параметры Argon2id после подтверждения текущего пароля)
