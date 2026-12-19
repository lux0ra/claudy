# Security Policy

## Security Architecture

- **Authentication & Sessions**: Admin sessions use `HttpOnly`, `SameSite=Strict`, `Secure` (over HTTPS) HMAC-SHA256 cookies with 7-day expiry signed with an independent 32-byte cryptographically random secret (`SESSION_SECRET` env var or `0600` `SESSION_SECRET_FILE` stored outside SQLite and its backups). Admin passwords are hashed with `Argon2id` (`32 MiB`, `t=3`, `p=1`, 16-byte random salt, 32-byte key) with concurrency limiting (`MAX_CONCURRENT_HASHES=1`) and per-IP + global rate limiting; existing 64 MiB Argon2id hashes remain valid without downgrade, and legacy `scrypt` hashes or `.env` plaintext passwords transparently migrate on login.
- **CSRF Protection**: All mutating `/api/admin/*` and `/api/auth/logout` endpoints enforce `Origin` / `Sec-Fetch-Site` validation and a session-bound `X-CSRF-Token` double-submit header.
- **Setup Wizard Hardening**: Initial setup requires a one-time cryptographic `X-Setup-Token` printed to server logs on first start. Once setup completes, all mutating `POST /api/setup/*` endpoints are permanently locked (`403 Forbidden`), while `GET /api/setup/status` remains readable and returns `{"setup_needed": false}`.
- **Safe File Delivery**: Active formats (`.html`, `.htm`, `.svg`, `.js`, `.xml`) are served with `Content-Disposition: attachment`, `X-Content-Type-Options: nosniff`, and `Content-Security-Policy: sandbox`.
- **Markdown XSS Defense**: Raw HTML inside Markdown is stripped, generated HTML is sanitized with `DOMPurify`, dangerous URL schemes (`javascript:`, `data:`, `vbscript:`, `//`) are blocked, Mermaid uses `securityLevel: 'strict'` + `htmlLabels: false`, and KaTeX uses `trust: false`.
- **API Tokens & Secrets**: Scoped upload tokens are stored as SHA-256 hashes and shown once at creation. Secrets are never logged or returned via API.
- **Private Files & Share Links**: Private files and folders (with recursive parent-folder inheritance) return `404` on all direct, viewer, thumbnail, text, and legacy routes to unauthenticated callers and always use `Cache-Control: private, no-store`. Share link passwords use Argon2id under the same concurrency and rate limits, download limits are enforced atomically in SQLite, share routes send `Referrer-Policy: no-referrer`, and application request logs redact `/s/*` and `/api/shares/*` tokens. If you enable reverse-proxy access logs (e.g. Caddy `log`), redact or exclude `/s/*` and `/api/shares/*` paths. Note that switching a previously public file to private or revoking a share link immediately blocks all new origin requests, but cannot remotely recall copies already downloaded or held in downstream browser/CDN caches until their prior TTL expires.

## Reporting a Vulnerability

If you discover a security vulnerability, please report it privately to the repository maintainer instead of opening a public issue. Include reproduction steps and affected versions.
