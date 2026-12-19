# API Quick Reference

**English** · [Русский](ru/API.md)

This is a concise reference of the primary Claudy HTTP endpoints. All backend API routes live under `/api/`; unknown `/api/*` paths always return `404` JSON (`{"error":"API endpoint not found"}`).

## Public Endpoints

| Method | Path | Description |
|---|---|---|
| `GET` / `HEAD` | `/api/health` | Liveness check (`{"status":"ok","app":"claudy"}`) |
| `GET` | `/api/ready` | Readiness check (`{"status":"ready","version":"...","commit":"..."}`; `503` if DB is unavailable) |
| `GET` | `/api/info` | Public capabilities (`version`, `api_version`, `license`, `source_url`, size limits, `features`) |
| `GET` | `/api/files/{id}` | Public metadata for a shared file or note |
| `GET` | `/api/files/{id}/thumb` | JPEG thumbnail (immutable cache) |
| `GET` | `/api/files/{id}/text` | UTF-8 text content for text, code, and Markdown files |

### Direct & Viewer Routes

- `GET /{id}` — Universal public viewer (image, video, audio, syntax-highlighted code, GFM Markdown with Mermaid/KaTeX, or download card) with Open Graph tags.
- `GET /{id}.{ext}` — Direct raw file with `Accept-Ranges: bytes`, `ETag`, and `304 Not Modified`. Active formats (`.html`, `.svg`, `.js`, `.xml`) are served as sandboxed `attachment`.

## Uploads

Authenticate with `X-Upload-Token: <token>` or `Authorization: Bearer <token>` (works with both `.env` `UPLOAD_TOKEN` and scoped API tokens).

### Standard Multipart Upload

```bash
curl -X POST https://files.example.com/api/upload \
  -H "X-Upload-Token: $TOKEN" \
  -F "file=@screenshot.png"
```

Response:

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

### Resumable Chunked Uploads

| Method | Path | Description |
|---|---|---|
| `POST` | `/api/uploads` | Start session (`{"filename","size","storage?","retention_days?","pinned?"}`) |
| `HEAD` | `/api/uploads/{id}` | Query current `Upload-Offset` and `Upload-Length` |
| `PATCH` | `/api/uploads/{id}` | Append chunk with `Upload-Offset` header (`409` on mismatch) |
| `POST` | `/api/uploads/{id}/complete` | Verify integrity, deduplicate via SHA-256, and commit |
| `DELETE` | `/api/uploads/{id}` | Cancel session and remove temporary buffer |

## Authentication & Admin Endpoints

Mutating admin endpoints require both the `HttpOnly` session cookie (`claudy_session`) and the session-bound `X-CSRF-Token` header.

- **Auth**: `POST /api/auth/login`, `POST /api/auth/logout`, `GET /api/auth/me`
- **Files**: `GET /api/admin/files`, `PATCH /api/admin/files/{id}` (including `visibility`), `DELETE /api/admin/files/{id}`, `POST /api/admin/files/{id}/move`, `POST /api/admin/files/bulk`, `POST /api/admin/files/zip`
- **Share Links**: `GET/POST /api/admin/shares`, `PATCH/DELETE /api/admin/shares/{id}`, public `GET /api/shares/{key}`, `POST /api/shares/{key}/unlock`, `GET /api/shares/{key}/download`
- **Notes**: `POST /api/admin/notes` (`title`, `content`, `language`, `retention_days`, `pinned`)
- **Monitoring**: `GET /api/admin/stats`, `GET /api/admin/analytics?range=24h|7d|30d`
- **Storage**: `GET /api/admin/storage`, `PATCH /api/admin/storage`, `POST /api/admin/storage/oci/discover`, `POST /api/admin/storage/oci/test`, `POST /api/admin/storage/s3/discover`, `POST /api/admin/storage/s3/test`
- **Tokens & Backups**: `GET/POST /api/admin/tokens`, `PATCH/DELETE /api/admin/tokens/{id}`, `GET/POST /api/admin/backups`
- **Password Rehash**: `POST /api/admin/auth/rehash` (re-hashes current admin password to active Argon2id defaults after re-verifying current password)
