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
| `GET` | `/api/files/{id}/archive` | Read-only ZIP contents listing (bounded, no server extraction) |
| `GET` | `/api/oembed?url=...` | oEmbed 1.0 JSON metadata for public files and unprotected shares |

### Direct, Viewer & Public Share Routes

- `GET /{id}` — Universal public viewer (image, video, audio, PDF, ZIP preview, syntax-highlighted code, GFM Markdown with Mermaid/KaTeX, or download card) with Open Graph and oEmbed tags.
- `GET /{id}.{ext}` — Direct raw file with `Accept-Ranges: bytes`, `ETag`, and `304 Not Modified`. Active formats (`.html`, `.svg`, `.js`, `.xml`) are served as sandboxed `attachment`.
- `GET /s/{key}` — Public share page for a file or shared folder (Gallery / Grid / List with Lightbox).
- **Public Share API**: `GET /api/shares/{key}`, `POST /api/shares/{key}/unlock`, `GET/HEAD /api/shares/{key}/download`, `GET/HEAD /api/shares/{key}/files/{fileID}`, `GET /api/shares/{key}/thumb[/{fileID}]`, `GET /api/shares/{key}/text[/{fileID}]`, `GET /api/shares/{key}/archive[/{fileID}]`, `GET /api/shares/{key}/zip` (streaming shared folder ZIP, skipping private items).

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

### WebDAV Network Drive (Opt-In)

When enabled in **Settings → Policies**, Claudy exposes a Class 2 WebDAV endpoint at `/dav/` supporting `OPTIONS`, `PROPFIND`, `PROPPATCH`, `GET`, `HEAD`, `PUT`, `DELETE`, `MKCOL`, `MOVE`, `LOCK`, and `UNLOCK` over virtual folders and files. Authenticate using HTTP Basic Auth with any username and a `webdav`-scoped API token as the password.

## Authentication & Admin Endpoints

Mutating admin/account endpoints require both the `HttpOnly` session cookie (`claudy_session`) and the session-bound `X-CSRF-Token` header.

- **Auth & Account**: `POST /api/auth/login`, `POST /api/auth/register`, `POST /api/auth/logout`, `GET /api/auth/me`, `POST /api/account/password`, `GET/PATCH /api/account/trash`
- **Passkeys (WebAuthn)**: `GET /api/auth/passkey/status`, `POST /api/auth/passkey/login/begin`, `POST /api/auth/passkey/login/finish`, `GET /api/account/passkeys`, `POST /api/account/passkeys/register/begin`, `POST /api/account/passkeys/register/finish`, `DELETE /api/account/passkeys/{id}`
- **Files & Uploads**: `GET /api/admin/files`, `PATCH/DELETE /api/admin/files/{id}` (including `visibility`), `POST /api/admin/files/{id}/restore`, `POST /api/admin/files/{id}/move`, `GET /api/admin/files/{id}/neighbors`, `POST /api/admin/files/bulk`, `POST /api/admin/files/zip` (`ids` or recursive `folder_id`), `POST /api/admin/upload`, `POST /api/admin/upload-url`
- **Folders, Tags & Notes**: `GET/POST /api/admin/folders`, `PATCH/DELETE /api/admin/folders/{id}`, `POST /api/admin/folders/{id}/restore`, `GET/POST/DELETE /api/admin/folders/{id}/shares[/{userId}]`, `GET /api/admin/shared-folders`, `GET/POST/PATCH/DELETE /api/admin/tags[/{id}]`, `POST /api/admin/notes`
- **Share Links**: `GET/POST /api/admin/shares`, `PATCH/DELETE /api/admin/shares/{id}`
- **Monitoring & Audit**: `GET /api/admin/stats`, `GET /api/admin/analytics?range=24h|7d|30d`, `GET /api/admin/analytics/users[/{id}]`, `GET /api/admin/audit-log`
- **Storage Rules & Maintenance**: `GET/PATCH /api/admin/storage`, `POST/GET /api/admin/storage/moves`, `POST /api/admin/storage/moves/{id}/{cancel|retry}`, `POST/GET /api/admin/storage/integrity`, `POST /api/admin/storage/integrity/{id}/cancel`, `POST /api/admin/storage/orphans/scan`, `DELETE /api/admin/storage/orphans`, `POST /api/admin/storage/{oci|s3}/{discover|test}`
- **Policies, Trash & Updates**: `GET/PATCH /api/admin/policies/upload` (blocked extensions, EXIF stripping, auto-optimization, WebDAV), `GET/PATCH /api/admin/trash/settings`, `POST /api/admin/trash/empty`, `GET /api/admin/update`, `PATCH /api/admin/update/settings`, `POST /api/admin/update/{check|install}`
- **Multi-user, Tokens & Backups**: `GET/PATCH /api/admin/multiuser`, `GET/POST/PATCH/DELETE /api/admin/users[/{id}]`, `GET/POST/DELETE /api/admin/invites[/{id}]`, `GET/POST/PATCH/DELETE /api/admin/tokens[/{id}]`, `GET/POST /api/admin/backups`, `POST /api/admin/auth/rehash`
