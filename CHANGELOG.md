# Changelog

All notable changes to Claudy are documented in this file.

## [2.1.2] — 2026-12-16

### Changed
- **Argon2id Memory Optimization**: Reduced default Argon2id memory parameter from `64 MiB` to `32 MiB` (`m=32768`, `t=3`, `p=1`, 16-byte random salt, 32-byte key) to match legacy `scrypt` peak RAM (~67.5 MiB on Oracle E2.1.Micro, 2× lower than 64 MiB and 21% faster than `scrypt`).
- **No Automatic Downgrade**: Existing stronger hashes (e.g. `64 MiB` Argon2id) remain fully compatible and are never automatically downgraded on login; legacy `scrypt` and weaker hashes continue to upgrade transparently.

### Added
- **Explicit Admin Password Rehash API**: Added `POST /api/admin/auth/rehash` (session + CSRF + same-origin + current password verification + rate limiting) so operators can explicitly re-hash their existing password to current Argon2id defaults without changing the password.

## [2.1.1] — 2026-12-16

### Security & Authentication
- **Argon2id Password Hashing**: Migrated admin password hashing to `golang.org/x/crypto/argon2` (`m=64 MiB`, `t=3`, `p=1`, 16-byte random salt, 32-byte key) in standard PHC format (`$argon2id$v=19$m=65536,t=3,p=1$...`).
- **Transparent Hash Migration**: Legacy `scrypt` hashes and plaintext `.env` `ADMIN_PASSWORD` values automatically upgrade to Argon2id on successful login without resetting passwords or breaking existing sessions.
- **RAM-Exhaustion Protection**: Added a concurrency limiter for password hashing (`MAX_CONCURRENT_HASHES=1` by default for low-RAM servers) and a global authentication rate limiter alongside per-IP rate limiting, returning HTTP `429` with `Retry-After` under load.
- **Independent Session Secret**: Removed password-derived session signing keys; Claudy now uses an independent 32-byte cryptographically random `SessionSecret` stored in a dedicated `0600` file (`SESSION_SECRET_FILE`, default `./data/session.key`) outside SQLite and its backups (explicit `SESSION_SECRET` env var still takes precedence).
- **Unchanged Fast Hashes**: Kept SHA-256 for high-entropy API tokens and file deduplication.

## [2.1.0] — 2026-12-16

### Added
- **Universal Storage Modes**: `local` (default for fresh installs, without initializing OCI SDK), `object` (Oracle Object Storage), and `hybrid` (Local SSD + OCI with per-type routing).
- **OCI Config & Auto-Discovery**: Support for OCI config files / API keys alongside Instance Principal, read-only compartment & bucket discovery, and non-destructive read/write probe testing.
- **Web Setup Wizard**: Multi-step initial setup protected by a one-time cryptographic `X-Setup-Token`, permanently locked after completion; full headless `.env` support preserved.
- **Storage Settings Panel**: Mode switcher with safety checks preventing disabling a backend that still contains files, plus per-type routing controls.
- **Public Capabilities API**: `GET /api/info` returning version, API version, upload limits, license, optional `source_url`, and feature flags.
- **Markdown Enhancements**: Lazy-loaded Mermaid diagrams (`securityLevel: 'strict'`) and KaTeX inline/block math (`trust: false`) with complexity caps and light/dark theme sync.
- **Self-Hosted Packaging**: Universal `install.sh`, parameterized `deploy.sh`, GitHub Actions CI/release workflow, official `AGPL-3.0-only` `LICENSE`, English and Russian documentation.

### Changed
- Unified entire dark UI, navbar, footer, overscroll, and favicon to a crisp `#0a0a0a` monochrome palette.
- Migrated SQLite schema safely to v3 (`app_settings` table) while preserving backward compatibility with existing hybrid production installations.

## [2.0.0] — 2026-12-16

### Added
- Rebranded to **Claudy** with monochrome SVG logo and clean short URLs (`/{id}` universal viewer, `/{id}.{ext}` direct file, 12-char Base62 IDs).
- Arbitrary file type support (images, video, audio, PDF, archives, code, text, binaries) with sandboxed `attachment` serving for active formats (`.html`, `.svg`, `.js`, `.xml`).
- Resumable chunked uploads (`/api/uploads/*`), SHA-256 deduplication (`blobs` table), streaming bulk ZIP downloads (`ZIP Store`), pinning, custom retention, and live SSD ↔ OCI file migration.
- Built-in Markdown (GFM) & code Pastebin/Gist with Split live editor, `Cmd/Ctrl + V` image paste, syntax highlighting, and DOMPurify XSS sanitization.
- Single-worker background thumbnail generator (≤25 MP image guard + optional FFmpeg video thumbnails).
- Batched traffic analytics, storage threshold alerts (70/85/95% + optional webhook), scoped SHA-256 API tokens, and daily verified SQLite `VACUUM INTO` backups.

### Removed
- Removed legacy `/upload`, `/health`, and `/admin` API aliases (legacy public media links `/screenshots/*`, `/videos/*`, `/raw/*`, `/v/*` preserved).

## [1.0.0] — 2026-12-15

### Added
- Initial Go + Svelte 5 + SQLite WAL + Oracle Object Storage release with streaming uploads, HTTP Range / ETag / 304, admin panel, and macOS OBS Lua integration.
